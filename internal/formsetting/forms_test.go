package formsetting

import (
	"strings"
	"testing"
)

// The registry holds together: unique keys, defaults allowed, core fields required, every relation to a real field
// that is not core (a core field is never hidden, so a relation to it guards nothing) and no field needing itself.
func TestFormsRegistry(t *testing.T) {
	forms := map[string]bool{}
	for _, f := range Forms {
		if forms[f.Key] {
			t.Errorf("form %s twice", f.Key)
		}
		forms[f.Key] = true
		keys := map[string]bool{}
		for _, x := range f.Fields {
			if keys[x.Key] {
				t.Errorf("%s: field %s twice", f.Key, x.Key)
			}
			keys[x.Key] = true
			if !allowed(x, x.Mode) {
				t.Errorf("%s: %s default %s not allowed", f.Key, x.Key, x.Mode)
			}
			if x.Locked && x.Mode != Required {
				t.Errorf("%s: core %s must be required", f.Key, x.Key)
			}
			if x.Label == "" || x.Group == "" {
				t.Errorf("%s: %s needs a label and a group", f.Key, x.Key)
			}
			for _, n := range x.Needs {
				nf, nk := ref(f.Key, n)
				_, y, ok := fieldOf(nf, nk)
				switch {
				case !ok:
					t.Errorf("%s: %s needs unknown %s", f.Key, x.Key, n)
				case y.Locked:
					t.Errorf("%s: %s needs core %s (always shown)", f.Key, x.Key, n)
				case nf == f.Key && nk == x.Key:
					t.Errorf("%s: %s needs itself", f.Key, x.Key)
				}
			}
		}
	}
}

func TestBroken(t *testing.T) {
	st := settings{}
	for _, f := range Forms {
		for _, x := range f.Fields {
			st[f.Key+":"+x.Key] = x.Mode
		}
	}
	if p := broken(st, "ff.invoice"); len(p) != 0 {
		t.Fatalf("defaults broken: %v", p)
	}
	st["ff.marketing:lines.ppnCode"] = Hidden
	if p := broken(st, "ff.marketing"); len(p) == 0 || p[0].Field != "fields.lines.ppnCode" {
		t.Errorf("hiding PPN while the invoice's faktur shows: %v", p)
	}
	if p := broken(st, "ff.invoice"); len(p) != 2 {
		t.Errorf("the faktur and the PPN columns show while PPN is hidden: %v", p)
	}
	st["ff.invoice:taxInvoiceNo"] = Hidden
	st["ff.invoice:lines.ppn"] = Hidden
	st["ff.jobsheet:receivables.tax"] = Hidden
	if p := broken(st, "ff.marketing"); len(p) != 0 {
		t.Errorf("both hidden: %v", p)
	}
}

// Hiding a source the Job Sheet shows is refused until the Job Sheet hides it too.
func TestBrokenJobSheet(t *testing.T) {
	st := settings{}
	for _, f := range Forms {
		for _, x := range f.Fields {
			st[f.Key+":"+x.Key] = x.Mode
		}
	}
	st["ff.operation:parties"] = Hidden
	if p := broken(st, "ff.operation"); len(p) != 1 || p[0].Field != "fields.parties" {
		t.Errorf("Party / Meas still on the Job Sheet: %v", p)
	}
	st["ff.jobsheet:parties"] = Hidden
	if p := broken(st, "ff.operation"); len(p) != 0 {
		t.Errorf("both hidden: %v", p)
	}
}

// Pricing: charge, vendor and qty are core; hiding the price needs its columns hidden here and on the Job Sheet.
func TestBrokenPricing(t *testing.T) {
	st := settings{}
	for _, f := range Forms {
		for _, x := range f.Fields {
			st[f.Key+":"+x.Key] = x.Mode
		}
	}
	for _, k := range []string{"lines.chargeCode", "lines.vendorCode", "lines.qty"} {
		for _, f := range Forms {
			for _, x := range f.Fields {
				if f.Key == "ff.pricing" && x.Key == k && !x.Locked {
					t.Errorf("%s must be locked", k)
				}
			}
		}
	}
	st["ff.pricing:lines.unitPrice"] = Hidden
	if p := broken(st, "ff.pricing"); len(p) != 1 || p[0].Field != "fields.lines.unitPrice" {
		t.Errorf("price hidden while the amount column and the Job Sheet price show: %v", p)
	}
	st["ff.pricing:lines.amount"], st["ff.pricing:lines.amountIdr"] = Hidden, Hidden
	if p := broken(st, "ff.pricing"); len(p) != 1 || !strings.Contains(p[0].Message, "Job Sheet") {
		t.Errorf("the Job Sheet price still shows: %v", p)
	}
	st["ff.jobsheet:payables.price"] = Hidden
	if p := broken(st, "ff.pricing"); len(p) != 0 {
		t.Errorf("all hidden: %v", p)
	}
	st["ff.pricing:lines.currencyCode"] = Hidden
	if p := broken(st, "ff.pricing"); len(p) != 1 || p[0].Field != "fields.lines.currencyCode" {
		t.Errorf("currency hidden while the rate shows: %v", p)
	}
}
