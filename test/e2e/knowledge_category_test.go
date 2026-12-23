//go:build e2e

// e-Knowledge master: Kategori Pengetahuan (/pm/masters/knowledge-categories, global) and its read for every signed-in user.
package e2e

import (
	"strconv"
	"testing"
	"time"
)

const kcBase = "/pm/masters/knowledge-categories"

func TestKnowledgeCategories(t *testing.T) {
	// The table is global and outlives a run: a fresh name each time.
	name := "Kategori Uji " + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Run("KC01 seeded categories in order, read by every signed-in user", func(t *testing.T) {
		list := must(t, call(t, "GET", "/pm/knowledge-categories", nil), 200).List
		seen := map[string]bool{}
		last := -1
		for _, x := range list {
			seen[x["name"].(string)] = true
			n := int(x["sortOrder"].(float64))
			if n < last {
				t.Errorf("not in order at %v", x)
			}
			last = n
		}
		for _, want := range []string{"Pertanyaan Umum (FAQ)", "Panduan Pengguna", "SOP"} {
			if !seen[want] {
				t.Errorf("seeded %q missing", want)
			}
		}
	})
	var code string
	t.Run("KC02 a category: generated global code, module key lower-cased, listed in the read", func(t *testing.T) {
		x := must(t, call(t, "POST", kcBase, map[string]any{"name": name, "moduleKey": "Freight-Forwarding", "sortOrder": 15}), 201)
		if !genCodeOf("MKG").MatchString(x.str("code")) || x.str("moduleKey") != "freight-forwarding" || x.Obj["sortOrder"] != float64(15) {
			t.Fatalf("category %s", trunc(x.Raw))
		}
		code = x.str("code")
		found := false
		for _, c := range must(t, call(t, "GET", "/pm/knowledge-categories", nil), 200).List {
			if c["code"] == code && c["moduleKey"] == "freight-forwarding" {
				found = true
			}
		}
		if !found {
			t.Errorf("not in the read")
		}
	})
	t.Run("KC03 rules: name once, module key format, order 0–999; inactive leaves the read; never deleted", func(t *testing.T) {
		x := call(t, "POST", kcBase, map[string]any{"name": name, "moduleKey": "bukan modul!", "sortOrder": 1000})
		if !want(t, x, 422) || x.problem("name") == "" || x.problem("moduleKey") == "" || x.problem("sortOrder") == "" {
			t.Errorf("rules %s", trunc(x.Raw))
		}
		if x = call(t, "POST", kcBase, map[string]any{"name": name + " B", "sortOrder": -1}); !want(t, x, 422) || x.problem("sortOrder") == "" {
			t.Errorf("negative order %s", trunc(x.Raw))
		}
		if code == "" {
			t.Skip("no category")
		}
		cur := must(t, call(t, "GET", kcBase+"/"+code, nil), 200)
		must(t, call(t, "PUT", kcBase+"/"+code, map[string]any{"active": false, "version": cur.Obj["version"]}), 200)
		for _, c := range must(t, call(t, "GET", "/pm/knowledge-categories", nil), 200).List {
			if c["code"] == code {
				t.Errorf("inactive category still read")
			}
		}
		if x = call(t, "DELETE", kcBase+"/"+code, nil); !want(t, x, 409) {
			t.Errorf("global delete %s", trunc(x.Raw))
		}
	})
}
