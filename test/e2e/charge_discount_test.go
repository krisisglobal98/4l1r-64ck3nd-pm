//go:build e2e

// Kode Biaya, Potongan / voucher: a charge a vendor gives back, bought at a negative price; only a charge paid to a
// vendor may be one. Positive, negative.
package e2e

import (
	"fmt"
	"testing"
	"time"
)

func TestChargeDiscount(t *testing.T) {
	sfx := fmt.Sprint(time.Now().UnixNano() % 100000)
	r := must(t, call(t, "POST", chBase, map[string]any{"name": "Voucher Uji " + sfx, "group": "other", "receivable": false, "payable": true, "basis": "shipment", "discount": true}), 201)
	if r.Obj["discount"] != true {
		t.Errorf("not a discount: %s", trunc(r.Raw))
	}
	g := must(t, call(t, "GET", chBase+"/"+r.str("code"), nil), 200)
	if g.Obj["discount"] != true {
		t.Errorf("read back: %s", trunc(g.Raw))
	}
	u := must(t, call(t, "PUT", chBase+"/"+r.str("code"), map[string]any{"discount": false}), 200)
	if u.Obj["discount"] != false {
		t.Errorf("unset: %s", trunc(u.Raw))
	}
	bad := call(t, "POST", chBase, map[string]any{"name": "Potongan Jual " + sfx, "group": "other", "receivable": true, "payable": false, "basis": "shipment", "discount": true})
	if !want(t, bad, 422) || bad.problem("discount") == "" {
		t.Errorf("discount on a charge not paid to a vendor: %s", trunc(bad.Raw))
	}
}
