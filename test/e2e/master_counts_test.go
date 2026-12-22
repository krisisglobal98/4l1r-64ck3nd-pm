//go:build e2e

// What a master page needs without reading every list: the number of records of every master the role reads
// (GET /pm/master-counts), what still uses a record (GET /pm/masters/<id>/<code>/usage, the delete's own check), and
// the printed form of a company account number, and a list with only the keys a lookup needs (?fields=). Positive, negative.
package e2e

import (
	"fmt"
	"testing"
	"time"
)

func TestMasterCountsAndUsage(t *testing.T) {
	sfx := fmt.Sprint(time.Now().UnixNano() % 100000)
	bank := must(t, call(t, "POST", bkBase, map[string]any{"name": "Bank Hitung " + sfx}), 201).str("code")
	idr := byKey(must(t, call(t, "GET", curBase, nil), 200).List, "isoCode", "IDR")["code"].(string)

	counts := must(t, call(t, "GET", "/pm/master-counts", nil), 200)
	if n, ok := counts.Obj[bkBase].(float64); !ok || n < 1 {
		t.Fatalf("banks counted: %s", trunc(counts.Raw))
	}
	before := counts.Obj[bkBase].(float64)

	if u := must(t, call(t, "GET", bkBase+"/"+bank+"/usage", nil), 200); fmt.Sprint(u.Obj["usedBy"]) != "[]" {
		t.Errorf("unused bank: %s", trunc(u.Raw))
	}
	acct := map[string]any{"name": "Rekening Hitung " + sfx, "bankCode": bank, "accountNumber": "2443023" + sfx, "accountName": "PT Uji", "currencyCode": idr, "printNumber": "244 3023 " + sfx}
	a := must(t, call(t, "POST", cbaBase, acct), 201)
	if a.Obj["printNumber"] != "244 3023 "+sfx {
		t.Errorf("print number: %s", trunc(a.Raw))
	}
	u := must(t, call(t, "GET", bkBase+"/"+bank+"/usage", nil), 200)
	if fmt.Sprint(u.Obj["usedBy"]) == "[]" {
		t.Errorf("used bank: %s", trunc(u.Raw))
	}
	if d := call(t, "DELETE", bkBase+"/"+bank, nil); !want(t, d, 409) {
		t.Errorf("delete of a used bank: %s", trunc(d.Raw))
	}
	if n := must(t, call(t, "GET", "/pm/master-counts", nil), 200).Obj[bkBase].(float64); n != before {
		t.Errorf("banks %v, before %v", n, before)
	}

	slim := must(t, call(t, "GET", bkBase+"?fields=code,name,nosuchkey", nil), 200)
	if len(slim.List) == 0 {
		t.Fatalf("slim list empty: %s", trunc(slim.Raw))
	}
	for _, row := range slim.List {
		if len(row) != 2 || row["code"] == nil || row["name"] == nil {
			t.Fatalf("slim row %v", row)
		}
	}
	if x := call(t, "GET", bkBase+"/TIDAK-ADA-"+sfx+"/usage", nil); !want(t, x, 404) {
		t.Errorf("usage of nothing: %s", trunc(x.Raw))
	}
	bad := map[string]any{"name": "Rekening Salah " + sfx, "bankCode": bank, "accountNumber": "9988" + sfx, "accountName": "PT Uji", "currencyCode": idr, "printNumber": "9988 0000"}
	if x := call(t, "POST", cbaBase, bad); !want(t, x, 422) || x.problem("printNumber") == "" {
		t.Errorf("print number of another account: %s", trunc(x.Raw))
	}
}

// Every master is counted by one query over its table, as long as its records are the rows of that table: so the count
// of each must be the length of its own list (the old way to count). A master that differs belongs in
// master.listCounted.
func TestMasterCountsMatchLists(t *testing.T) {
	counts := must(t, call(t, "GET", "/pm/master-counts", nil), 200)
	if len(counts.Obj) < 40 {
		t.Fatalf("only %d masters counted: %s", len(counts.Obj), trunc(counts.Raw))
	}
	compared := 0
	for base, n := range counts.Obj {
		r := call(t, "GET", base, nil)
		if r.Status != 200 || len(r.List) == 0 && r.Obj != nil {
			continue // a master answered as a page (an object) is not compared
		}
		compared++
		if got := float64(len(r.List)); got != n.(float64) {
			t.Errorf("%s: counted %v, its list has %v", base, n, got)
		}
	}
	if compared < 40 {
		t.Fatalf("only %d masters compared", compared)
	}
}
