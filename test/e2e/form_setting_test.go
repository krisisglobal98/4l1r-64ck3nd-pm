//go:build e2e

// Pengaturan Form (/pm/form-settings): which fields of a module's form show, are required or hidden, per tenant;
// core fields locked. Positive, negative, stress.
package e2e

import (
	"strings"
	"sync/atomic"
	"testing"
)

const fsBase = "/pm/form-settings"

func modeOf(fields []any, key string) string {
	for _, f := range fields {
		m := f.(map[string]any)
		if m["key"] == key {
			return m["mode"].(string)
		}
	}
	return ""
}

func TestFormSetting(t *testing.T) {
	t.Run("FS01 the Operation form with its defaults; a tenant's choices are kept and read back", func(t *testing.T) {
		if l := must(t, call(t, "GET", fsBase, nil), 200).List; len(l) == 0 || l[0]["key"] != "ff.operation" {
			t.Fatalf("forms %v", l)
		}
		f := must(t, call(t, "GET", fsBase+"/ff.operation", nil), 200)
		fields := f.Obj["fields"].([]any)
		if modeOf(fields, "vessel") != "show" || modeOf(fields, "originPortCode") != "required" || len(fields) < 25 {
			t.Fatalf("defaults %s", trunc(f.Raw))
		}
		x := must(t, call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"vessel": "required", "incotermCode": "hidden", "voyage": "show"}}), 200)
		got := x.Obj["fields"].([]any)
		if modeOf(got, "vessel") != "required" || modeOf(got, "incotermCode") != "hidden" || modeOf(got, "voyage") != "show" {
			t.Errorf("saved %s", trunc(x.Raw))
		}
		if g := must(t, call(t, "GET", fsBase+"/ff.operation", nil), 200).Obj["fields"].([]any); modeOf(g, "incotermCode") != "hidden" {
			t.Errorf("read back")
		}
		// Back to the default: the field returns to show.
		must(t, call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"incotermCode": "show"}}), 200)
		if g := must(t, call(t, "GET", fsBase+"/ff.operation", nil), 200).Obj["fields"].([]any); modeOf(g, "incotermCode") != "show" || modeOf(g, "vessel") != "required" {
			t.Errorf("default again")
		}
	})

	t.Run("FS01b the Pricing form: line cost fields locked, unit / PPh / notes settable; forms do not share settings", func(t *testing.T) {
		if l := must(t, call(t, "GET", fsBase, nil), 200).List; len(l) < 2 || l[1]["key"] != "ff.pricing" {
			t.Fatalf("forms %v", l)
		}
		x := must(t, call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.pphCode": "required", "remarks": "hidden"}}), 200)
		got := x.Obj["fields"].([]any)
		if modeOf(got, "lines.pphCode") != "required" || modeOf(got, "remarks") != "hidden" || modeOf(got, "lines.unitPrice") != "required" {
			t.Errorf("pricing %s", trunc(x.Raw))
		}
		if y := call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.vendorCode": "hidden"}}); !want(t, y, 422) {
			t.Errorf("a locked line field %s", trunc(y.Raw))
		}
		if g := must(t, call(t, "GET", fsBase+"/ff.operation", nil), 200).Obj["fields"].([]any); modeOf(g, "instruction") != "show" {
			t.Errorf("the Operation form keeps its own")
		}
	})

	t.Run("FS02 a core field cannot be hidden or optional; unknown fields, modes and forms are refused", func(t *testing.T) {
		for field, mode := range map[string]string{"originPortCode": "hidden", "customers": "show", "jobDate": "hidden"} {
			if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{field: mode}}); !want(t, x, 422) || x.problem("fields."+field) == "" {
				t.Errorf("%s %s: %s", field, mode, trunc(x.Raw))
			}
		}
		if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"vessel": "maybe", "nope": "show"}}); !want(t, x, 422) || x.problem("fields.vessel") == "" || x.problem("fields.nope") == "" {
			t.Errorf("bad mode / field %s", trunc(x.Raw))
		}
		if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": "x"}); !want(t, x, 422) {
			t.Errorf("no fields %s", trunc(x.Raw))
		}
		if x := call(t, "GET", fsBase+"/ff.unknown", nil); x.Status != 404 {
			t.Errorf("unknown form %d", x.Status)
		}
	})

	t.Run("FS04 relations stay whole: a field that needs another (also in another form) keeps it from being hidden", func(t *testing.T) {
		// Same form: Voyage needs Vessel.
		if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"vessel": "hidden"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.vessel"), "Voyage") {
			t.Errorf("hide Vessel while Voyage shows %s", trunc(x.Raw))
		}
		must(t, call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"vessel": "hidden", "voyage": "hidden"}}), 200)
		must(t, call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"vessel": "show", "voyage": "show"}}), 200)
		// Same form: the faktur number needs the PPN columns.
		if x := call(t, "PUT", fsBase+"/ff.invoice", map[string]any{"fields": map[string]any{"lines.ppn": "hidden"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.lines.ppn"), "No. faktur pajak") {
			t.Errorf("hide the PPN columns while the faktur shows %s", trunc(x.Raw))
		}
		// Across forms: hiding Pricing's unit price needs the Job Sheet's price columns hidden first.
		must(t, call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.amount": "hidden", "lines.amountIdr": "hidden"}}), 200)
		if x := call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.unitPrice": "hidden"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.lines.unitPrice"), "Job Sheet") {
			t.Errorf("hide the price while the Job Sheet shows it %s", trunc(x.Raw))
		}
		must(t, call(t, "PUT", fsBase+"/ff.jobsheet", map[string]any{"fields": map[string]any{"payables.price": "hidden"}}), 200)
		must(t, call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.unitPrice": "hidden"}}), 200)
		if x := call(t, "PUT", fsBase+"/ff.jobsheet", map[string]any{"fields": map[string]any{"payables.price": "show"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.payables.price"), "Pricing") {
			t.Errorf("show the Job Sheet price while Pricing hides it %s", trunc(x.Raw))
		}
		g := must(t, call(t, "GET", fsBase+"/ff.pricing", nil), 200)
		var price map[string]any
		for _, f := range g.Obj["fields"].([]any) {
			if m := f.(map[string]any); m["key"] == "lines.unitPrice" {
				price = m
			}
		}
		if by, _ := price["neededBy"].([]any); len(by) != 2 || by[1].(map[string]any)["form"] != "ff.jobsheet" || by[1].(map[string]any)["mode"] != "hidden" || price["default"] != "required" {
			t.Errorf("neededBy %v", price)
		}
		// The marketing's PPN is core: always shown and required.
		if x := call(t, "PUT", fsBase+"/ff.marketing", map[string]any{"fields": map[string]any{"lines.ppnCode": "hidden"}}); !want(t, x, 422) {
			t.Errorf("hide the core PPN %s", trunc(x.Raw))
		}
		must(t, call(t, "PUT", fsBase+"/ff.pricing", map[string]any{"fields": map[string]any{"lines.unitPrice": "required", "lines.amount": "show", "lines.amountIdr": "show"}}), 200)
		must(t, call(t, "PUT", fsBase+"/ff.jobsheet", map[string]any{"fields": map[string]any{"payables.price": "show"}}), 200)
		// The Job Sheet shows Operation's Party / Meas: hiding it there is refused until the Job Sheet hides it.
		if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"parties": "hidden"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.parties"), "Job Sheet") {
			t.Errorf("hide Party / Meas while the Job Sheet shows it %s", trunc(x.Raw))
		}
		// A section only shows or hides.
		if x := call(t, "PUT", fsBase+"/ff.marketing", map[string]any{"fields": map[string]any{"reimbursements": "required"}}); !want(t, x, 422) || !strings.Contains(x.problem("fields.reimbursements"), "Tampil atau Sembunyi") {
			t.Errorf("a show/hide only field %s", trunc(x.Raw))
		}
		if l := must(t, call(t, "GET", fsBase, nil), 200).List; len(l) != 10 {
			t.Errorf("forms %d", len(l))
		}
	})

	t.Run("FS03 forty saves at once of one field keep one row; reads during them succeed", func(t *testing.T) {
		var bad atomic.Int32
		parallel(40, 10, func(i int) {
			m := []string{"show", "required", "hidden"}[i%3]
			if x := call(t, "PUT", fsBase+"/ff.operation", map[string]any{"fields": map[string]any{"stuffingNote": m}}); x.Status != 200 {
				bad.Add(1)
			}
			if x := call(t, "GET", fsBase+"/ff.operation", nil); x.Status != 200 {
				bad.Add(1)
			}
		})
		if bad.Load() != 0 {
			t.Errorf("%d failures", bad.Load())
		}
		var n int
		if err := db.QueryRow(t.Context(), `SELECT count(*) FROM pm.form_setting WHERE form_key = 'ff.operation' AND field_key = 'stuffingNote'`).Scan(&n); err != nil || n > 1 {
			t.Errorf("rows %d %v", n, err)
		}
	})
}
