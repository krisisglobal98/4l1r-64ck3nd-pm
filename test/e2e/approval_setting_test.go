//go:build e2e

// Pengaturan Persetujuan: per tenant, how each document is finalized (final, draft, approval — the default; tiered
// not available yet). Positive, negative and stress.
package e2e

import (
	"sync/atomic"
	"testing"
)

const asBase = "/pm/approval-settings"

func TestApprovalSetting(t *testing.T) {
	defer func() {
		for _, d := range []string{"ff.pricing", "ff.invoice"} {
			call(t, "PUT", asBase+"/"+d, map[string]any{"mode": "approval"})
		}
	}()
	t.Run("AS01 every document defaults to simple approval; a mode set is read back; back to the default removes it", func(t *testing.T) {
		l := must(t, call(t, "GET", asBase, nil), 200)
		docs, _ := l.Obj["docs"].([]any)
		modes, _ := l.Obj["modes"].([]any)
		if len(docs) != 14 || len(modes) != 4 { // 8 Freight Forwarding, 4 Employee Management, 2 Phone Extension
			t.Fatalf("list %s", trunc(l.Raw))
		}
		for _, x := range docs {
			if d := x.(map[string]any); d["mode"] != "approval" {
				t.Errorf("default %v", x)
			}
		}
		if x := must(t, call(t, "PUT", asBase+"/ff.pricing", map[string]any{"mode": "final"}), 200); x.str("mode") != "final" {
			t.Errorf("set %s", trunc(x.Raw))
		}
		if x := must(t, call(t, "GET", asBase+"/ff.pricing", nil), 200); x.str("mode") != "final" || x.str("name") != "Pricing" {
			t.Errorf("read %s", trunc(x.Raw))
		}
		must(t, call(t, "PUT", asBase+"/ff.pricing", map[string]any{"mode": "approval"}), 200)
		if x := must(t, call(t, "GET", asBase+"/ff.pricing", nil), 200); x.str("mode") != "approval" {
			t.Errorf("back %s", trunc(x.Raw))
		}
	})

	t.Run("AS02 refused: unknown document or mode, tiered not available yet", func(t *testing.T) {
		if x := call(t, "GET", asBase+"/ff.nothing", nil); x.Status != 404 {
			t.Errorf("unknown doc %d", x.Status)
		}
		if x := call(t, "PUT", asBase+"/ff.invoice", map[string]any{"mode": "sesukanya"}); !want(t, x, 422) || x.problem("mode") == "" {
			t.Errorf("unknown mode %s", trunc(x.Raw))
		}
		if x := call(t, "PUT", asBase+"/ff.invoice", map[string]any{"mode": "tiered"}); !want(t, x, 422) || x.problem("mode") == "" {
			t.Errorf("tiered %s", trunc(x.Raw))
		}
	})

	t.Run("AS03 twenty saves at once: one row, the last mode", func(t *testing.T) {
		var fails atomic.Int64
		parallel(20, 10, func(i int) {
			m := []string{"final", "draft"}[i%2]
			if x := call(t, "PUT", asBase+"/ff.invoice", map[string]any{"mode": m}); x.Status != 200 {
				fails.Add(1)
			}
		})
		if x := must(t, call(t, "GET", asBase+"/ff.invoice", nil), 200); fails.Load() != 0 || (x.str("mode") != "final" && x.str("mode") != "draft") {
			t.Errorf("fails %d, mode %s", fails.Load(), x.str("mode"))
		}
	})
}
