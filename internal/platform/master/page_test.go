package master

import (
	"net/url"
	"testing"
)

func pageRecords() []map[string]any {
	return []map[string]any{
		{"code": "MMB10", "name": "PT Kuralon", "roles": []any{"shipper"}, "addresses": []any{map[string]any{"address": "Bandung", "primary": false}, map[string]any{"address": "Jakarta Barat", "primary": true}}, "countryCode": "MNG001", "rate": 16012.5, "active": true, "date": "2026-01-02"},
		{"code": "MMB2", "name": "Dufil Prima", "roles": []any{"consignee", "shipper"}, "countryCode": "MNG068", "rate": 15000.0, "active": false, "date": "2026-02-01"},
		{"code": "MMB1", "name": "ABC President", "roles": []any{}, "countryCode": nil, "rate": 17000.0, "active": true, "date": "2026-03-01"},
	}
}

func codes(a pageAnswer) []string {
	out := []string{}
	for _, r := range a.Items {
		out = append(out, r["code"].(string))
	}
	return out
}

func TestPaged(t *testing.T) {
	cases := []struct {
		q    string
		want []string
		tot  int
	}{
		{"page=1&size=25", []string{"MMB1", "MMB2", "MMB10"}, 3}, // natural order of the code
		{"page=2&size=2", []string{"MMB10"}, 3},
		{"page=1&size=25&q=dufil&qf=code,name", []string{"MMB2"}, 1},
		{"page=1&size=25&q=indo&qf=code,name&qv.countryCode=MNG001", []string{"MMB10"}, 1}, // a label the browser matched
		{"page=1&size=25&f.roles=shipper&fk.roles=select", []string{"MMB2", "MMB10"}, 2},
		{"page=1&size=25&f.roles=&fk.roles=select", []string{"MMB1"}, 1}, // (Kosong)
		{"page=1&size=25&f.countryCode=&fk.countryCode=select", []string{"MMB1"}, 1},
		{"page=1&size=25&f.active=false&fk.active=switch", []string{"MMB2"}, 1},
		{"page=1&size=25&f.rate=15500&t.rate=&fk.rate=number", []string{"MMB1", "MMB10"}, 2},
		{"page=1&size=25&f.date=&t.date=2026-02-01&fk.date=date", []string{"MMB2", "MMB10"}, 2},
		{"page=1&size=25&f.name=pre&fk.name=text", []string{"MMB1"}, 1},
		{"page=1&size=25&in=MMB2,MMB10", []string{"MMB2", "MMB10"}, 2},
		{"page=1&size=25&sort=rate&dir=desc", []string{"MMB1", "MMB10", "MMB2"}, 3},
		{"page=1&size=25&sort=countryCode&sl=" + url.QueryEscape(`{"labels":{"MNG001":"Indonesia","MNG068":"Irak"}}`), []string{"MMB1", "MMB10", "MMB2"}, 3},           // by label; "–" (empty) before letters, as the browser
		{"page=1&size=25&sort=roles&dir=desc&sl=" + url.QueryEscape(`{"labels":{"shipper":"Shipper","consignee":"Consignee"}}`), []string{"MMB10", "MMB2", "MMB1"}, 3}, // "Shipper" > "Consignee, Shipper" > "–"
		{"page=1&size=0", []string{"MMB1", "MMB2", "MMB10"}, 3},
		// A lookup: every word somewhere (q0, q1), roles any of, the primary address, Data lama last, replaced out.
		{"page=1&size=10&q0=pt&q1=jakarta&qf=code,name,main:addresses.address", []string{"MMB10"}, 1},
		{"page=1&size=10&q0=bandung&qf=code,name,main:addresses.address", []string{}, 0}, // not the primary address
		{"page=1&size=10&q0=dufil&q1=consig&qf=code,name&qv1.roles=consignee", []string{"MMB2"}, 1},
		{"page=1&size=10&f.roles=consignee,shipper&fk.roles=anyof", []string{"MMB2", "MMB10"}, 2},
		{"page=1&size=10&last=MMB1", []string{"MMB2", "MMB10", "MMB1"}, 3},
		{"page=1&size=10&not=MMB2", []string{"MMB1", "MMB10"}, 2},
	}
	for _, c := range cases {
		q, _ := url.ParseQuery(c.q)
		a := paged(pageRecords(), q)
		if got := codes(a); a.Total != c.tot || len(got) != len(c.want) || (len(got) > 0 && got[0] != c.want[0]) || (len(got) > 1 && got[len(got)-1] != c.want[len(c.want)-1]) {
			t.Errorf("%s: got %v (total %d), want %v (total %d)", c.q, got, a.Total, c.want, c.tot)
		}
	}
	// Punctuation as the browser's ICU orders it (localeCompare 'id', numeric).
	adm := []map[string]any{{"code": "MKB2", "name": "ADM (FREIGHT CHARGES - COLLECT)"}, {"code": "MKB1", "name": "ADM - IMPORT"}, {"code": "MKB3", "name": "ADM 10"}, {"code": "MKB4", "name": "ADM 9"}}
	q0, _ := url.ParseQuery("page=1&size=25&sort=name")
	if got := codes(paged(adm, q0)); len(got) != 4 || got[0] != "MKB1" || got[1] != "MKB2" || got[2] != "MKB4" || got[3] != "MKB3" {
		t.Errorf("collation %v", got)
	}
	q, _ := url.ParseQuery("page=1&size=1&facets=roles,active&fk.active=switch&fields=code,name")
	a := paged(pageRecords(), q)
	if a.Facets["roles"]["shipper"] != 2 || a.Facets["roles"][""] != 1 || a.Facets["active"]["true"] != 2 || a.Facets["active"]["false"] != 1 {
		t.Errorf("facets %v", a.Facets)
	}
	if a.All != 3 {
		t.Errorf("all %d", a.All)
	}
	if len(a.Items) != 1 || len(a.Items[0]) != 2 {
		t.Errorf("fields %v", a.Items)
	}
}
