//go:build e2e

// Serah Arsip masters: Sumber Arsip (/pm/masters/archive-sources), Peta Klasifikasi Sumber
// (/pm/masters/archive-source-maps), what e-Arsip reads (/pm/archive-sources/{key}) and the Excel import of the maps.
package e2e

import (
	"strings"
	"testing"
)

const (
	saBase = "/pm/masters/archive-sources"
	smBase = "/pm/masters/archive-source-maps"
)

func TestArchiveSources(t *testing.T) {
	jra := schedule(t, map[string]any{"name": uniq("Sumber "), "activeYears": 2, "inactiveYears": 8, "finalAction": "destroy"})
	top := class(t, map[string]any{"name": "Penjualan", "classCode": uniq("PJ"), "retentionCode": jra.str("code")})
	levels := must(t, call(t, "GET", tkBase, nil), 200).List
	key := strings.ToLower(uniq("ff"))

	var src resp
	t.Run("AS01 a source with its link back; its key is unique and never manual", func(t *testing.T) {
		src = must(t, call(t, "POST", saBase, map[string]any{"name": "Freight Forwarding", "sourceKey": strings.ToUpper(key), "linkPattern": "/ff/invoices/{ref}"}), 201)
		if !genCodeOf("MSA").MatchString(src.str("code")) || src.str("sourceKey") != key {
			t.Fatalf("source %s", trunc(src.Raw))
		}
		if r := call(t, "POST", saBase, map[string]any{"name": "Lagi", "sourceKey": key}); !want(t, r, 422) || !strings.Contains(r.problem("sourceKey"), "sudah") {
			t.Errorf("duplicate key %s", trunc(r.Raw))
		}
		if r := call(t, "POST", saBase, map[string]any{"name": "Manual", "sourceKey": "manual"}); !want(t, r, 422) || r.problem("sourceKey") == "" {
			t.Errorf("manual %s", trunc(r.Raw))
		}
		if r := call(t, "POST", saBase, map[string]any{"name": "Tanpa ref", "sourceKey": "x-noref", "linkPattern": "/ff/invoices"}); !want(t, r, 422) || r.problem("linkPattern") == "" {
			t.Errorf("link without {ref} %s", trunc(r.Raw))
		}
	})

	t.Run("AS02 maps per document type; one map per source and type; e-Arsip reads them with the levels", func(t *testing.T) {
		m := must(t, call(t, "POST", smBase, map[string]any{"name": "Invoice Penjualan", "sourceCode": src.str("code"), "docType": "Invoice",
			"classCode": top.str("code"), "securityLevelCode": levels[1]["code"]}), 201)
		if !genCodeOf("MPA").MatchString(m.str("code")) || m.str("docType") != "invoice" || m.Obj["autoDeclare"] != true || m.str("classClassCode") != top.str("classCode") {
			t.Fatalf("map %s", trunc(m.Raw))
		}
		must(t, call(t, "POST", smBase, map[string]any{"name": "Nota Kredit", "sourceCode": src.str("code"), "docType": "credit_note", "classCode": top.str("code"), "autoDeclare": false}), 201)
		if r := call(t, "POST", smBase, map[string]any{"name": "Dobel", "sourceCode": src.str("code"), "docType": "invoice", "classCode": top.str("code")}); !want(t, r, 422) || !strings.Contains(r.problem("docType"), "sudah") {
			t.Errorf("duplicate type %s", trunc(r.Raw))
		}
		if r := call(t, "POST", smBase, map[string]any{"name": "X", "sourceCode": "MSA999", "docType": "x", "classCode": "MKA9999"}); !want(t, r, 422) || r.problem("sourceCode") == "" || r.problem("classCode") == "" {
			t.Errorf("unknown refs %s", trunc(r.Raw))
		}
		reg := must(t, call(t, "GET", "/pm/archive-sources/"+key, nil), 200)
		maps := reg.Obj["maps"].([]any)
		if reg.str("name") != "Freight Forwarding" || reg.str("linkPattern") != "/ff/invoices/{ref}" || len(maps) != 2 || len(reg.Obj["levels"].([]any)) != 4 {
			t.Fatalf("registered %s", trunc(reg.Raw))
		}
		inv := maps[1].(map[string]any)
		if inv["docType"] != "invoice" || inv["classCode"] != top.str("code") || inv["security"].(map[string]any)["rank"] != 2.0 {
			t.Fatalf("invoice rule %v", inv)
		}
		if r := call(t, "DELETE", saBase+"/"+src.str("code"), nil); r.Status == 204 {
			t.Errorf("a source still mapped was deleted")
		}
	})

	t.Run("AS03 an inactive source is unknown to e-Arsip", func(t *testing.T) {
		must(t, call(t, "PUT", saBase+"/"+src.str("code"), map[string]any{"active": false, "version": src.Obj["version"]}), 200)
		if r := call(t, "GET", "/pm/archive-sources/"+key, nil); r.Status != 404 {
			t.Errorf("inactive source answered %d", r.Status)
		}
	})

	t.Run("AS04 Excel import of maps by source key and classification code", func(t *testing.T) {
		s2 := must(t, call(t, "POST", saBase, map[string]any{"name": "Persuratan", "sourceKey": key + "-mail"}), 201)
		head := []any{"Kode", "Nama Jenis Dokumen *", "Sumber Arsip *", "Jenis Dokumen Sumber *", "Kode Klasifikasi *", "Tingkat Kerahasiaan", "Langsung Ditetapkan"}
		bad := upload(t, smBase, true, head, []any{"", "Surat Keluar", key + "-mail", "surat_keluar", top.str("classCode")}, []any{"", "Salah", key + "-mail", "x", "ZZ.99"})
		if bad.Obj["committed"] != false || rowProblems(bad, 1) == "" {
			t.Fatalf("bad file %s", trunc(bad.Raw))
		}
		good := upload(t, smBase, true, head, []any{"", "Surat Keluar", key + "-mail", "surat_keluar", top.str("classCode"), "", "Tidak"})
		if good.Obj["committed"] != true || good.Obj["added"] != 1.0 {
			t.Fatalf("good file %s", trunc(good.Raw))
		}
		_ = s2
	})
}
