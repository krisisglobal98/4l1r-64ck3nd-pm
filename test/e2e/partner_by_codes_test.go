//go:build e2e

// A page that names its partners by code (?page=1&in=a,b) reads those partners only, and answers exactly what the
// whole-list path answers for the same codes. Positive, negative.
package e2e

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestPartnersByCodes(t *testing.T) {
	r := newPartnerRefs(t)
	a := must(t, call(t, "POST", bpBase, r.customer(nil)), 201).str("code")
	b := must(t, call(t, "POST", bpBase, r.customer(map[string]any{"name": "PT Mitra Dua"})), 201).str("code")
	gone := must(t, call(t, "POST", bpBase, r.customer(map[string]any{"name": "PT Mitra Hapus"})), 201).str("code")
	must(t, call(t, "DELETE", bpBase+"/"+gone, nil), 204)

	pick := func(raw []byte) map[string]string {
		var out struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("answer: %v", err)
		}
		m := map[string]string{}
		for _, it := range out.Items {
			j, _ := json.Marshal(it)
			m[fmt.Sprint(it["code"])] = string(j)
		}
		if out.Total != len(m) {
			t.Errorf("total %d for %d items", out.Total, len(m))
		}
		return m
	}
	codes := a + "," + b + "," + gone + ",MMB-NONE"
	fast := pick(must(t, call(t, "GET", bpBase+"?page=1&size=0&key=code&in="+codes, nil), 200).Raw)
	// facets make the page read the whole master: the same codes, worked out the long way.
	slow := pick(must(t, call(t, "GET", bpBase+"?page=1&size=0&key=code&facets=roles&in="+codes, nil), 200).Raw)

	t.Run("PC01 the named partners only, a deleted or unknown code left out", func(t *testing.T) {
		if len(fast) != 2 || fast[a] == "" || fast[b] == "" {
			t.Errorf("fast path: %v", len(fast))
		}
	})
	t.Run("PC02 same records, with their lists, as the whole-list path", func(t *testing.T) {
		if len(slow) != 2 || fast[a] != slow[a] || fast[b] != slow[b] {
			t.Errorf("fast and slow differ:\n%s\n%s", fast[a], slow[a])
		}
	})
	t.Run("PC03 a filter still applies inside the named partners", func(t *testing.T) {
		got := pick(must(t, call(t, "GET", bpBase+"?page=1&size=0&key=code&in="+a+","+b+"&q=Dua&qf=name", nil), 200).Raw)
		if len(got) != 1 || got[b] == "" {
			t.Errorf("search: %v", got)
		}
	})
}
