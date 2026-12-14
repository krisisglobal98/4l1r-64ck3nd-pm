//go:build e2e

// Accounting foundation (Accounting & Finance Phase 0): Template COA and applying it, Bagan Akun rules, Badan Hukum,
// Tempat Kegiatan Usaha, Dimensi and Nilai Dimensi, Penentuan Akun, default accounts of Jenis Pajak and Rekening Bank.
// Positive, negative and stress.
package e2e

import (
	"fmt"
	"sync"
	"testing"
)

const (
	tplBase  = "/pm/masters/coa-templates"
	tplaBase = "/pm/masters/coa-template-accounts"
	leBase   = "/pm/masters/legal-entities"
	trBase   = "/pm/masters/tax-registrations"
	dimBase  = "/pm/masters/dimensions"
	dvBase   = "/pm/masters/dimension-values"
	adBase   = "/pm/masters/account-determinations"
)

var acctSeq struct {
	sync.Mutex
	n int
}

// acctNo is an account number no other test of this file uses.
func acctNo(prefix string) string {
	acctSeq.Lock()
	defer acctSeq.Unlock()
	acctSeq.n++
	return fmt.Sprintf("%s-%04d", prefix, acctSeq.n)
}

func newAccount(t testing.TB, typ string, extra map[string]any) resp {
	t.Helper()
	body := map[string]any{"name": "Akun " + typ + " " + acctNo("N"), "accountNo": acctNo("9"), "accountType": typ}
	for k, v := range extra {
		body[k] = v
	}
	return must(t, call(t, "POST", accBase, body), 201)
}

// npwpOf is a 16-digit NPWP made of the abbreviation's letters (each entity its own).
func npwpOf(abbr string) string {
	n := 0
	for _, r := range abbr {
		n = n*37 + int(r)
	}
	return fmt.Sprintf("01%014d", n)
}

func newEntity(t testing.TB, abbr string) (resp, branch) {
	t.Helper()
	b := newBranch(t)
	cur := must(t, call(t, "GET", curBase, nil), 200).List
	r := must(t, call(t, "POST", leBase, map[string]any{"name": "PT " + abbr, "unitCode": b.c, "abbreviation": abbr, "npwp": npwpOf(abbr),
		"currencyCode": byKey(cur, "isoCode", "IDR")["code"], "bookStartDate": "2027-01-01"}), 201)
	return r, b
}

func TestAccountingFoundationPositive(t *testing.T) {
	t.Run("AF01 every company has the core dimensions Cost Center, Profit Center and Proyek", func(t *testing.T) {
		dims := must(t, call(t, "GET", dimBase, nil), 200).List
		for alias, source := range map[string]string{"CC": "org_unit", "PC": "list", "PRJ": "list"} {
			d := byKey(dims, "alias", alias)
			if d == nil || d["kind"] != "core" || d["valueSource"] != source || !genCodeOf("MDM").MatchString(d["code"].(string)) {
				t.Errorf("%s: %v", alias, d)
			}
		}
	})

	t.Run("AF02 a legal entity on a company unit: NPWP digits, code, abbreviation, standard, start of books", func(t *testing.T) {
		r, b := newEntity(t, "GXA")
		if !genCodeOf("MBH").MatchString(r.str("code")) || r.str("npwp") != npwpOf("GXA") || r.str("unitCode") != b.c || r.str("currencyIso") != "IDR" ||
			r.str("reportingStandard") != "sak_ep" || r.Obj["fiscalYearStartMonth"] != 1.0 || r.str("bookStartDate") != "2027-01-01" {
			t.Errorf("got %s", r.Raw)
		}
		u := call(t, "PUT", leBase+"/"+r.str("code"), map[string]any{"reportingStandard": "sak_indonesia", "fiscalYearStartMonth": 4})
		if want(t, u, 200) && (u.str("reportingStandard") != "sak_indonesia" || u.Obj["fiscalYearStartMonth"] != 4.0) {
			t.Errorf("update %s", u.Raw)
		}
	})

	t.Run("AF03 tax registrations: the head office takes NPWP+000000, branches their NITKU", func(t *testing.T) {
		e, _ := newEntity(t, "GXB")
		head := must(t, call(t, "POST", trBase, map[string]any{"name": "Kantor Pusat", "legalEntityCode": e.str("code"), "kind": "pusat"}), 201)
		if head.str("nitku") != npwpOf("GXB")+"000000" || !genCodeOf("MKU").MatchString(head.str("code")) || head.Obj["pkp"] != true || head.Obj["ppnCentralized"] != true {
			t.Errorf("head %s", head.Raw)
		}
		br := must(t, call(t, "POST", trBase, map[string]any{"name": "Cabang Medan", "legalEntityCode": e.str("code"), "kind": "cabang",
			"nitku": npwpOf("GXB") + " 000001", "city": "Medan", "ppnCentralized": false}), 201)
		if br.str("nitku") != npwpOf("GXB")+"000001" || br.str("legalEntityCode") != e.str("code") || br.Obj["ppnCentralized"] != false {
			t.Errorf("branch %s", br.Raw)
		}
	})

	t.Run("AF04 a dimension hierarchy Estate > Afdeling > Blok with attributes", func(t *testing.T) {
		est := must(t, call(t, "POST", dimBase, map[string]any{"name": "Estate", "alias": "ESTATE"}), 201)
		afd := must(t, call(t, "POST", dimBase, map[string]any{"name": "Afdeling", "alias": "AFDELING", "parentCode": est.str("code")}), 201)
		if afd.str("parentAlias") != "ESTATE" || est.str("kind") != "custom" || est.str("valueSource") != "list" {
			t.Errorf("afdeling %s", afd.Raw)
		}
		blk := must(t, call(t, "POST", dimBase, map[string]any{"name": "Blok", "alias": "BLOK", "parentCode": afd.str("code")}), 201)
		e1 := must(t, call(t, "POST", dvBase, map[string]any{"name": "Sungai Bening", "dimensionCode": est.str("code")}), 201)
		a3 := must(t, call(t, "POST", dvBase, map[string]any{"name": "Afdeling III", "dimensionCode": afd.str("code"), "parentCode": e1.str("code")}), 201)
		c12 := must(t, call(t, "POST", dvBase, map[string]any{"name": "Blok C-12", "dimensionCode": blk.str("code"), "parentCode": a3.str("code"),
			"attributeText": "Status=TBM; luas_ha = 24.5"}), 201)
		at, _ := c12.Obj["attributes"].(map[string]any)
		if !genCodeOf("MND").MatchString(c12.str("code")) || c12.str("dimensionAlias") != "BLOK" || c12.str("parentName") != "Afdeling III" ||
			at["status"] != "TBM" || at["luas_ha"] != "24.5" || c12.str("attributeText") != "luas_ha=24.5; status=TBM" {
			t.Errorf("block %s", c12.Raw)
		}
	})

	t.Run("AF05 a group template applied: accounts linked or added, fixed by the group, own details only where allowed", func(t *testing.T) {
		// its own company: once a company follows a template, its own new accounts must sit under allowed headers
		h := as("00000000-0000-7000-8000-0000000000c5")
		c := func(method, path string, body any) resp { t.Helper(); return call(t, method, path, body, h...) }
		tpl := must(t, call(t, "POST", tplBase, map[string]any{"name": "COA Grup Uji", "businessType": "Freight Forwarding"}), 201)
		add := func(no, name, typ string, extra map[string]any) {
			t.Helper()
			body := map[string]any{"templateCode": tpl.str("code"), "accountNo": no, "name": name, "accountType": typ}
			for k, v := range extra {
				body[k] = v
			}
			must(t, call(t, "POST", tplaBase, body), 201)
		}
		add("T1-1000", "Aset Lancar Kas", "cash_bank", map[string]any{"header": true, "allowDetail": true})
		add("T1-1100", "Kas Kecil", "cash_bank", map[string]any{"parentAccountNo": "T1-1000", "cashFlowCategory": "operating"})
		add("T1-1300", "Piutang Usaha", "receivable", map[string]any{"controlKind": "receivable"})
		add("T4-1000", "Pendapatan", "revenue", map[string]any{"header": true})
		add("T4-1100", "Pendapatan Freight", "revenue", map[string]any{"parentAccountNo": "T4-1000"})
		// one company account already has a template number: it is linked, not duplicated
		pre := must(t, c("POST", accBase, map[string]any{"accountNo": "T1-1300", "name": "Piutang lama", "accountType": "receivable"}), 201)
		res := must(t, c("POST", "/pm/coa-templates/"+tpl.str("code")+"/apply", nil), 200)
		if res.Obj["added"] != 4.0 || res.Obj["linked"] != 1.0 || res.str("template") != "COA Grup Uji" {
			t.Fatalf("apply %s", res.Raw)
		}
		got := must(t, c("GET", accBase+"/"+pre.str("code"), nil), 200)
		if got.str("name") != "Piutang Usaha" || got.str("controlKind") != "receivable" || got.str("templateAccountId") == "" {
			t.Errorf("linked %s", got.Raw)
		}
		accs := must(t, c("GET", accBase, nil), 200).List
		kas := byKey(accs, "accountNo", "T1-1100")
		hdr := byKey(accs, "accountNo", "T1-1000")
		if kas == nil || kas["parentCode"] != hdr["code"] || kas["cashFlowCategory"] != "operating" || hdr["allowDetail"] != true {
			t.Fatalf("kas %v hdr %v", kas, hdr)
		}
		// status may change; the group's fields may not
		if u := c("PUT", accBase+"/"+kas["code"].(string), map[string]any{"active": false, "description": "tidak dipakai"}); !want(t, u, 200) || u.Obj["active"] != false {
			t.Errorf("status %s", u.Raw)
		}
		if u := c("PUT", accBase+"/"+kas["code"].(string), map[string]any{"name": "Kas Besar"}); u.Status != 422 || u.problem("name") == "" {
			t.Errorf("rename %d %s", u.Status, u.Raw)
		}
		// own detail under an allowed header, not elsewhere, never a header; template accounts are not deleted
		if r := c("POST", accBase, map[string]any{"name": "Kas Estate", "accountNo": acctNo("T1"), "accountType": "cash_bank", "parentCode": hdr["code"]}); !want(t, r, 201) {
			t.Error("own detail refused")
		}
		rev := byKey(accs, "accountNo", "T4-1000")
		if r := c("POST", accBase, map[string]any{"name": "Pendapatan Lain", "accountNo": acctNo("T4"), "accountType": "revenue", "parentCode": rev["code"]}); r.Status != 422 || r.problem("parentCode") == "" {
			t.Errorf("not allowed parent %d %s", r.Status, r.Raw)
		}
		if r := c("POST", accBase, map[string]any{"name": "Header Sendiri", "accountNo": acctNo("T9"), "accountType": "expense", "header": true}); r.Status != 422 || r.problem("header") == "" {
			t.Errorf("own header %d %s", r.Status, r.Raw)
		}
		if r := c("DELETE", accBase+"/"+kas["code"].(string), nil); r.Status != 409 {
			t.Errorf("delete template account %d %s", r.Status, r.Raw)
		}
		// a second template is refused: one company follows one group chart
		tpl2 := must(t, call(t, "POST", tplBase, map[string]any{"name": "COA Lain"}), 201)
		must(t, call(t, "POST", tplaBase, map[string]any{"templateCode": tpl2.str("code"), "accountNo": "X1", "name": "Kas", "accountType": "cash_bank"}), 201)
		if r := c("POST", "/pm/coa-templates/"+tpl2.str("code")+"/apply", nil); r.Status != 409 {
			t.Errorf("second template %d %s", r.Status, r.Raw)
		}
	})

	t.Run("AF06 dimension rules of an account", func(t *testing.T) {
		dims := must(t, call(t, "GET", dimBase, nil), 200).List
		cc, prj := byKey(dims, "alias", "CC")["code"], byKey(dims, "alias", "PRJ")["code"]
		r := newAccount(t, "expense", map[string]any{"dimensions": []map[string]any{{"dimensionCode": cc, "rule": "required"}, {"dimensionCode": prj, "rule": "forbidden"}}})
		ds, _ := r.Obj["dimensions"].([]any)
		if len(ds) != 2 || ds[0].(map[string]any)["dimensionAlias"] != "CC" || ds[0].(map[string]any)["rule"] != "required" {
			t.Errorf("rules %s", r.Raw)
		}
		u := call(t, "PUT", accBase+"/"+r.str("code"), map[string]any{"dimensions": []map[string]any{}})
		if want(t, u, 200) && len(u.Obj["dimensions"].([]any)) != 0 {
			t.Errorf("cleared %s", u.Raw)
		}
	})

	t.Run("AF07 default accounts of a tax type and a bank account", func(t *testing.T) {
		out := newAccount(t, "other_current_liability", nil)
		in := newAccount(t, "other_current_asset", nil)
		ppn := must(t, call(t, "POST", taxBase, map[string]any{"name": "PPN akun", "category": "PPN", "ratePct": 12, "basePct": 91.6667,
			"outputVatAccountCode": out.str("code"), "inputVatAccountCode": in.str("code")}), 201)
		if ppn.str("outputVatAccountCode") != out.str("code") || ppn.str("inputVatAccountCode") != in.str("code") {
			t.Errorf("ppn %s", ppn.Raw)
		}
		bankAcc := newAccount(t, "cash_bank", nil)
		cur := must(t, call(t, "GET", curBase, nil), 200).List
		bank := must(t, call(t, "POST", bkBase, map[string]any{"name": "Bank Akun Uji"}), 201)
		cba := must(t, call(t, "POST", "/pm/masters/company-bank-accounts", map[string]any{"name": "BRI Operasional", "bankCode": bank.str("code"), "currencyCode": byKey(cur, "isoCode", "IDR")["code"],
			"accountNumber": "0123-01-000001-30-1", "accountName": "PT Uji", "glAccountCode": bankAcc.str("code")}), 201)
		if cba.str("glAccountCode") != bankAcc.str("code") || cba.str("glAccountNo") != bankAcc.str("accountNo") {
			t.Errorf("bank %s", cba.Raw)
		}
	})

	t.Run("AF08 account determination rules", func(t *testing.T) {
		recv := newAccount(t, "receivable", nil)
		r := must(t, call(t, "POST", adBase, map[string]any{"name": "Piutang FF", "accountRole": "RECEIVABLE", "sourceModule": "FF", "accountCode": recv.str("code")}), 201)
		if !genCodeOf("MPK").MatchString(r.str("code")) || r.str("sourceModule") != "ff" || r.str("accountNo") != recv.str("accountNo") {
			t.Errorf("rule %s", r.Raw)
		}
		cur := must(t, call(t, "GET", curBase, nil), 200).List
		usd := must(t, call(t, "POST", adBase, map[string]any{"name": "Piutang FF USD", "accountRole": "RECEIVABLE", "sourceModule": "ff",
			"currencyCode": byKey(cur, "isoCode", "USD")["code"], "accountCode": recv.str("code")}), 201)
		if usd.str("currencyIso") != "USD" {
			t.Errorf("usd %s", usd.Raw)
		}
		// a bill line that is no cost (the vendor's PPN billed as a charge) may go to an other current asset
		vat := newAccount(t, "other_current_asset", nil)
		must(t, call(t, "POST", adBase, map[string]any{"name": "PPN vendor", "accountRole": "COST", "chargeGroup": "input_vat", "accountCode": vat.str("code")}), 201)
	})

	t.Run("AF09 books opened by Accounting fix the start date, currency and fiscal year", func(t *testing.T) {
		e, _ := newEntity(t, "GXO")
		r := must(t, call(t, "POST", "/pm/legal-entities/"+e.str("code")+"/books-open", nil), 200)
		if r.str("status") != "books_open" {
			t.Fatalf("open %s", r.Raw)
		}
		must(t, call(t, "POST", "/pm/legal-entities/"+e.str("code")+"/books-open", nil), 200) // again: nothing changes
		if u := call(t, "PUT", leBase+"/"+e.str("code"), map[string]any{"bookStartDate": "2027-02-01", "fiscalYearStartMonth": 7}); u.Status != 422 ||
			u.problem("bookStartDate") == "" || u.problem("fiscalYearStartMonth") == "" {
			t.Errorf("change after open %d %s", u.Status, u.Raw)
		}
		if u := call(t, "PUT", leBase+"/"+e.str("code"), map[string]any{"reportingStandard": "sak_indonesia"}); !want(t, u, 200) {
			t.Error("standard may still change")
		}
		if d := call(t, "DELETE", leBase+"/"+e.str("code"), nil); d.Status != 409 {
			t.Errorf("delete open books %d %s", d.Status, d.Raw)
		}
		if x := call(t, "POST", "/pm/legal-entities/"+e.str("code")+"/books-open", nil, "X-Act-Grants", "pm.legalEntity=read"); x.Status != 403 {
			t.Errorf("without update %d", x.Status)
		}
	})
}

func TestAccountingFoundationNegative(t *testing.T) {
	t.Run("AFN01 a legal entity needs a company-level unit, once, with a unique abbreviation", func(t *testing.T) {
		e, b := newEntity(t, "GXN")
		cur := must(t, call(t, "GET", curBase, nil), 200).List
		idr := byKey(cur, "isoCode", "IDR")["code"]
		cases := []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": "PT Kebun", "unitCode": b.u, "abbreviation": "KBN", "currencyCode": idr}, "unitCode"},
			{map[string]any{"name": "PT Lagi", "unitCode": b.c, "abbreviation": "LGI", "currencyCode": idr}, "unitCode"},
			{map[string]any{"name": "PT Dua", "unitCode": newBranch(t).c, "abbreviation": "GXN", "currencyCode": idr}, "abbreviation"},
			{map[string]any{"name": "PT Tiga", "unitCode": newBranch(t).c, "abbreviation": "gx n", "currencyCode": idr}, "abbreviation"},
			{map[string]any{"name": "PT Empat", "unitCode": newBranch(t).c, "abbreviation": "EMP", "currencyCode": idr, "npwp": "12345"}, "npwp"},
			{map[string]any{"name": "PT Kembar", "unitCode": newBranch(t).c, "abbreviation": "KMB", "currencyCode": idr, "npwp": npwpOf("GXN")}, "npwp"},
			{map[string]any{"name": "PT Lima", "unitCode": newBranch(t).c, "abbreviation": "LMA", "currencyCode": idr, "fiscalYearStartMonth": 13}, "fiscalYearStartMonth"},
			{map[string]any{"name": "PT Enam", "unitCode": newBranch(t).c, "abbreviation": "ENM", "currencyCode": idr, "reportingStandard": "ifrs"}, "reportingStandard"},
		}
		for _, c := range cases {
			if r := call(t, "POST", leBase, c.body); r.Status != 422 || r.problem(c.field) == "" {
				t.Errorf("%v: %d %s", c.body, r.Status, r.Raw)
			}
		}
		_ = e
	})

	t.Run("AFN02 tax registrations: one head office, NITKU under the entity's NPWP, unique", func(t *testing.T) {
		e, _ := newEntity(t, "GXR")
		must(t, call(t, "POST", trBase, map[string]any{"name": "Pusat", "legalEntityCode": e.str("code"), "kind": "pusat"}), 201)
		cases := []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": "Pusat 2", "legalEntityCode": e.str("code"), "kind": "pusat"}, "kind"},
			{map[string]any{"name": "Cabang X", "legalEntityCode": e.str("code"), "kind": "cabang", "nitku": "9999999999999999000001"}, "nitku"},
			{map[string]any{"name": "Cabang Y", "legalEntityCode": e.str("code"), "kind": "cabang", "nitku": npwpOf("GXR") + "000000"}, "nitku"},
			{map[string]any{"name": "Cabang Z", "legalEntityCode": e.str("code"), "kind": "cabang", "nitku": "123"}, "nitku"},
			{map[string]any{"name": "Cabang W", "legalEntityCode": e.str("code"), "kind": "gudang"}, "kind"},
		}
		for _, c := range cases {
			if r := call(t, "POST", trBase, c.body); r.Status != 422 || r.problem(c.field) == "" {
				t.Errorf("%v: %d %s", c.body, r.Status, r.Raw)
			}
		}
	})

	t.Run("AFN03 dimensions: no loops, core ones fixed, values follow the hierarchy", func(t *testing.T) {
		dims := must(t, call(t, "GET", dimBase, nil), 200).List
		cc := byKey(dims, "alias", "CC")
		if r := call(t, "PUT", dimBase+"/"+cc["code"].(string), map[string]any{"alias": "BIAYA"}); r.Status != 422 || r.problem("alias") == "" {
			t.Errorf("core alias %d %s", r.Status, r.Raw)
		}
		if r := call(t, "DELETE", dimBase+"/"+cc["code"].(string), nil); r.Status != 409 {
			t.Errorf("core delete %d %s", r.Status, r.Raw)
		}
		a := must(t, call(t, "POST", dimBase, map[string]any{"name": "Wilayah Jual", "alias": "WIL"}), 201)
		b := must(t, call(t, "POST", dimBase, map[string]any{"name": "Area Jual", "alias": "AREA", "parentCode": a.str("code")}), 201)
		if r := call(t, "PUT", dimBase+"/"+a.str("code"), map[string]any{"parentCode": b.str("code")}); r.Status != 422 || r.problem("parentCode") == "" {
			t.Errorf("loop %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", dimBase, map[string]any{"name": "Dobel", "alias": "WIL"}); r.Status != 422 || r.problem("alias") == "" {
			t.Errorf("dup alias %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", dvBase, map[string]any{"name": "Unit X", "dimensionCode": cc["code"]}); r.Status != 422 || r.problem("dimensionCode") == "" {
			t.Errorf("org-unit values %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", dvBase, map[string]any{"name": "Area tanpa induk", "dimensionCode": b.str("code")}); r.Status != 422 || r.problem("parentCode") == "" {
			t.Errorf("missing parent %d %s", r.Status, r.Raw)
		}
		w := must(t, call(t, "POST", dvBase, map[string]any{"name": "Sumatera", "dimensionCode": a.str("code")}), 201)
		if r := call(t, "POST", dvBase, map[string]any{"name": "Sumatera", "dimensionCode": a.str("code")}); r.Status != 422 || r.problem("name") == "" {
			t.Errorf("dup value %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", dvBase, map[string]any{"name": "Medan", "dimensionCode": b.str("code"), "parentCode": w.str("code"), "attributeText": "bad attr"}); r.Status != 422 || r.problem("attributeText") == "" {
			t.Errorf("bad attributes %d %s", r.Status, r.Raw)
		}
	})

	t.Run("AFN04 account types guard the default accounts and the determination rules", func(t *testing.T) {
		exp := newAccount(t, "expense", nil)
		if r := call(t, "POST", taxBase, map[string]any{"name": "PPN salah", "category": "PPN", "ratePct": 12, "outputVatAccountCode": exp.str("code")}); r.Status != 422 || r.problem("outputVatAccountCode") == "" {
			t.Errorf("ppn account type %d %s", r.Status, r.Raw)
		}
		liab := newAccount(t, "other_current_liability", nil)
		if r := call(t, "POST", taxBase, map[string]any{"name": "PPN pph", "category": "PPN", "ratePct": 12, "whtPayableAccountCode": liab.str("code")}); r.Status != 422 || r.problem("whtPayableAccountCode") == "" {
			t.Errorf("pph account on ppn %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", adBase, map[string]any{"name": "Salah", "accountRole": "RECEIVABLE", "accountCode": exp.str("code")}); r.Status != 422 || r.problem("accountCode") == "" {
			t.Errorf("rule type %d %s", r.Status, r.Raw)
		}
		recv := newAccount(t, "receivable", nil)
		must(t, call(t, "POST", adBase, map[string]any{"name": "Satu", "accountRole": "RECEIVABLE", "docType": "invoice", "accountCode": recv.str("code")}), 201)
		if r := call(t, "POST", adBase, map[string]any{"name": "Dua", "accountRole": "RECEIVABLE", "docType": "invoice", "accountCode": recv.str("code")}); r.Status != 422 || r.problem("accountRole") == "" {
			t.Errorf("same conditions %d %s", r.Status, r.Raw)
		}
		hdr := newAccount(t, "receivable", map[string]any{"header": true})
		if r := call(t, "POST", adBase, map[string]any{"name": "Header", "accountRole": "RECEIVABLE", "sourceModule": "x", "accountCode": hdr.str("code")}); r.Status != 422 || r.problem("accountCode") == "" {
			t.Errorf("header account %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", accBase, map[string]any{"name": "Header kontrol", "accountNo": acctNo("H"), "accountType": "receivable", "header": true, "controlKind": "receivable"}); r.Status != 422 || r.problem("controlKind") == "" {
			t.Errorf("header control %d %s", r.Status, r.Raw)
		}
	})

	t.Run("AFN05 templates are global: only the platform administrator changes them", func(t *testing.T) {
		hdr := []string{"X-Act-Grants", "pm.coaTemplate=read,create,update,delete"}
		if r := call(t, "POST", tplBase, map[string]any{"name": "Bukan admin platform"}, hdr...); r.Status != 403 {
			t.Errorf("non-platform write %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", "/pm/coa-templates/MTC99/apply", nil, "X-Act-Grants", "pm.account=read"); r.Status != 403 {
			t.Errorf("apply without create %d %s", r.Status, r.Raw)
		}
		if r := call(t, "POST", "/pm/coa-templates/MTC99/apply", nil); r.Status != 404 {
			t.Errorf("unknown template %d %s", r.Status, r.Raw)
		}
	})
}

func TestAccountingFoundationStress(t *testing.T) {
	t.Run("AFS01 200 block values in parallel get distinct codes", func(t *testing.T) {
		d := must(t, call(t, "POST", dimBase, map[string]any{"name": "Blok Stres", "alias": "BLOK_S"}), 201)
		var mu sync.Mutex
		codes := map[string]bool{}
		parallel(200, 20, func(i int) {
			r := call(t, "POST", dvBase, map[string]any{"name": fmt.Sprintf("Blok %03d", i), "dimensionCode": d.str("code"), "attributeText": "status=TM"})
			if r.Status != 201 {
				t.Errorf("value %d: %d %s", i, r.Status, r.Raw)
				return
			}
			mu.Lock()
			codes[r.str("code")] = true
			mu.Unlock()
		})
		if len(codes) != 200 {
			t.Errorf("%d distinct codes", len(codes))
		}
	})

	t.Run("AFS02 the same rule saved 20 times at once is stored once", func(t *testing.T) {
		recv := newAccount(t, "receivable", nil)
		var mu sync.Mutex
		ok := 0
		parallel(20, 20, func(i int) {
			r := call(t, "POST", adBase, map[string]any{"name": fmt.Sprintf("Race %d", i), "accountRole": "RECEIVABLE", "sourceModule": "race", "accountCode": recv.str("code")})
			if r.Status == 201 {
				mu.Lock()
				ok++
				mu.Unlock()
			} else if r.Status != 422 && r.Status != 409 {
				t.Errorf("race %d: %d %s", i, r.Status, r.Raw)
			}
		})
		if ok != 1 {
			t.Errorf("%d saved", ok)
		}
	})
}
