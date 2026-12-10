//go:build e2e

// Data lama: a master record kept as an old system wrote it, marked pending / accepted / replaced with the record new
// data should use, by the form (PUT {base}/{code}/legacy) or the Excel import (the Data Lama columns of every
// template). Positive, negative.
package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLegacyMark(t *testing.T) {
	sfx := fmt.Sprint(time.Now().UnixNano() % 100000)
	newUom := func(name string) string {
		r := call(t, "POST", uomBase, map[string]any{"name": name, "dimension": "count", "factor": 1})
		must(t, r, 201)
		return r.str("code")
	}
	good := newUom("Kilogram Baku " + sfx)
	old := newUom("KGS lama " + sfx)

	t.Run("LM01 mark pending with a replacement, then list it", func(t *testing.T) {
		r := call(t, "PUT", uomBase+"/"+old+"/legacy", map[string]any{"status": "pending", "replacementCode": good, "source": "MRPOS", "sourceRef": "UnitParty ID 16", "note": "Ditulis KGS di MRPOS"})
		must(t, r, 200)
		if r.str("status") != "pending" || r.str("replacementCode") != good || r.str("sourceRef") != "UnitParty ID 16" || r.Obj["version"] != 1.0 {
			t.Errorf("%s", trunc(r.Raw))
		}
		l := call(t, "GET", uomBase+"/legacy-marks", nil)
		must(t, l, 200)
		if !strings.Contains(string(l.Raw), `"code":"`+old+`"`) || strings.Contains(string(l.Raw), `"code":"`+good+`"`) {
			t.Errorf("list %s", trunc(l.Raw))
		}
		one := must(t, call(t, "GET", uomBase+"/"+old, nil), 200)
		if !strings.Contains(string(one.Raw), `"legacy":{`) || !strings.Contains(string(one.Raw), `"replacementCode":"`+good+`"`) {
			t.Errorf("record without its mark: %s", trunc(one.Raw))
		}
		if plain := must(t, call(t, "GET", uomBase+"/"+good, nil), 200); strings.Contains(string(plain.Raw), `"legacy"`) {
			t.Errorf("unmarked record has a mark: %s", trunc(plain.Raw))
		}
	})

	t.Run("LM02 refused: replaced without a replacement, itself, unknown, stale version", func(t *testing.T) {
		for _, c := range []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"status": "replaced"}, "replacementCode"},
			{map[string]any{"status": "pending", "replacementCode": old}, "replacementCode"},
			{map[string]any{"status": "pending", "replacementCode": "TIDAKADA"}, "replacementCode"},
			{map[string]any{"status": "hapus"}, "status"},
		} {
			r := call(t, "PUT", uomBase+"/"+old+"/legacy", c.body)
			if !want(t, r, 422) || r.problem(c.field) == "" {
				t.Errorf("%v: %s", c.body, trunc(r.Raw))
			}
		}
		must(t, call(t, "PUT", uomBase+"/"+old+"/legacy", map[string]any{"status": "pending", "replacementCode": good, "version": 9}), 409)
		must(t, call(t, "PUT", uomBase+"/TIDAKADA/legacy", map[string]any{"status": "pending"}), 404)
	})

	t.Run("LM03 a replacement that is itself replaced, and replacing a record others point to", func(t *testing.T) {
		third := newUom("KGM lama " + sfx)
		must(t, call(t, "PUT", uomBase+"/"+third+"/legacy", map[string]any{"status": "replaced", "replacementCode": good}), 200)
		r := call(t, "PUT", uomBase+"/"+old+"/legacy", map[string]any{"status": "pending", "replacementCode": third})
		if !want(t, r, 422) || !strings.Contains(r.problem("replacementCode"), "sudah diganti") {
			t.Errorf("chain: %s", trunc(r.Raw))
		}
		must(t, call(t, "PUT", uomBase+"/"+good+"/legacy", map[string]any{"status": "pending"}), 200)
		r = call(t, "PUT", uomBase+"/"+good+"/legacy", map[string]any{"status": "replaced", "replacementCode": third})
		if !want(t, r, 422) {
			t.Errorf("replaced pointing to replaced: %s", trunc(r.Raw))
		}
		must(t, call(t, "PUT", uomBase+"/"+good+"/legacy", map[string]any{"status": "accepted"}), 200)
	})

	t.Run("LM04 replaced then accepted keeps one mark with a new version", func(t *testing.T) {
		r := call(t, "PUT", uomBase+"/"+old+"/legacy", map[string]any{"status": "replaced", "replacementCode": good, "version": 1})
		must(t, r, 200)
		r = call(t, "PUT", uomBase+"/"+old+"/legacy", map[string]any{"status": "accepted", "version": 2})
		if !want(t, r, 200) || r.str("status") != "accepted" || r.Obj["version"] != 3.0 {
			t.Errorf("%s", trunc(r.Raw))
		}
	})

	t.Run("LM05 Excel: the Data Lama columns mark new and existing records", func(t *testing.T) {
		h := []any{"Kode", "Nama Satuan", "Kode UN/ECE", "Besaran", "Faktor ke Satuan Dasar", "Data Lama", "Pengganti Disarankan", "Sumber Data Lama", "Referensi Data Lama", "Catatan Data Lama"}
		x := upload(t, uomBase, true, h,
			[]any{"", "M3 lama " + sfx, "", "Jumlah", 1, "Belum diputuskan", good, "MRPOS", "UnitParty ID 5", "Ditulis M³"},
			[]any{"", "Biasa " + sfx, "", "Jumlah", 1},
		)
		if x.Obj["committed"] != true || x.Obj["added"] != 2.0 {
			t.Fatalf("%s %s", counts(x), trunc(x.Raw))
		}
		l := call(t, "GET", uomBase+"/legacy-marks", nil)
		if !strings.Contains(string(l.Raw), `"code":"`+rowCode(x, 0)+`"`) || strings.Contains(string(l.Raw), `"code":"`+rowCode(x, 1)+`"`) || !strings.Contains(string(l.Raw), "UnitParty ID 5") {
			t.Errorf("marks %s", trunc(l.Raw))
		}
		y := upload(t, uomBase, false, h, []any{"", "Salah " + sfx, "", "Jumlah", 1, "Diganti", "", "MRPOS"})
		if !strings.Contains(rowProblems(y, 0), "Pengganti Disarankan") {
			t.Errorf("replaced without replacement: %s", rowProblems(y, 0))
		}
		z := upload(t, uomBase, false, h, []any{"", "Status Aneh " + sfx, "", "Jumlah", 1, "Dihapus"})
		if !strings.Contains(rowProblems(z, 0), "Data Lama") {
			t.Errorf("unknown status: %s", rowProblems(z, 0))
		}
	})
}
