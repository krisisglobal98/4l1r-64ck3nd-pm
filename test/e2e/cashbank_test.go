//go:build e2e

// Kas & Bank (Accounting Phase 2): Profil Mutasi Bank, cash boxes and bank accounts, cash document numbering.
package e2e

import (
	"testing"
)

const bspBase = "/pm/masters/bank-statement-profiles"

func idrCode(t testing.TB) string {
	t.Helper()
	cur := must(t, call(t, "GET", curBase, nil), 200).List
	return byKey(cur, "isoCode", "IDR")["code"].(string)
}

func TestCashBankMasters(t *testing.T) {
	t.Run("CB01 every company starts with the draft BRI statement profile, marked as an assumption", func(t *testing.T) {
		list := must(t, call(t, "GET", bspBase, nil), 200).List
		bri := byKey(list, "name", "BRI (draf)")
		if bri == nil || bri["assumption"] != true || bri["fileFormat"] != "xlsx" || bri["headerMarker"] != "TANGGAL TRANSAKSI" ||
			bri["colDebit"] != "DEBET" || bri["colCredit"] != "KREDIT" || !genCodeOf("MPB").MatchString(bri["code"].(string)) {
			t.Errorf("bri %v", bri)
		}
	})

	t.Run("CB02 a CSV profile needs the header marker, date, description, money columns and date formats", func(t *testing.T) {
		r := call(t, "POST", bspBase, map[string]any{"name": "Kosong", "fileFormat": "csv"})
		for _, f := range []string{"headerMarker", "colDate", "colDescription", "colDebit", "dateFormats"} {
			if r.Status != 422 || r.problem(f) == "" {
				t.Errorf("%s: %d %s", f, r.Status, r.Raw)
			}
		}
		r = call(t, "POST", bspBase, map[string]any{"name": "Campur", "fileFormat": "csv", "headerMarker": "Tanggal", "colDate": "Tanggal",
			"colDescription": "Keterangan", "colDebit": "Debit", "colAmount": "Nilai", "dateFormats": "yyyy-MM-dd", "thousandSeparator": ".", "decimalSeparator": "."})
		if r.Status != 422 || r.problem("colAmount") == "" || r.problem("colCredit") == "" || r.problem("thousandSeparator") == "" {
			t.Errorf("mixed %d %s", r.Status, r.Raw)
		}
		ok := must(t, call(t, "POST", bspBase, map[string]any{"name": "Mandiri CSV " + acctNo("M"), "fileFormat": "csv", "csvDelimiter": "tab", "headerMarker": "Tanggal",
			"colDate": "Tanggal", "colDescription": "Keterangan", "colAmount": "Nilai", "colDirection": "D/K", "debitMarker": "D",
			"dateFormats": "dd/MM/yyyy", "thousandSeparator": "space", "decimalSeparator": ","}), 201)
		if ok.str("csvDelimiter") != "\t" || ok.str("thousandSeparator") != " " || ok.str("decimalSeparator") != "," {
			t.Errorf("separators %s", ok.Raw)
		}
		if r := call(t, "POST", bspBase, map[string]any{"name": "MT940 " + acctNo("T"), "fileFormat": "mt940"}); !want(t, r, 201) {
			return
		}
	})

	t.Run("CB03 a cash box needs no bank or account number; its ceiling and profile rules", func(t *testing.T) {
		idr := idrCode(t)
		kas := must(t, call(t, "POST", cbaBase, map[string]any{"name": "Kas Kecil " + acctNo("K"), "kind": "cash", "accountName": "Kas Kecil Kantor",
			"currencyCode": idr, "cashCeiling": 5000000, "glAccountCode": newAccount(t, "cash_bank", nil).str("code")}), 201)
		if kas.str("kind") != "cash" || kas.str("currencyIso") != "IDR" || kas.str("bankCode") != "" || kas.str("accountNumber") != "" || kas.Obj["cashCeiling"] != 5000000.0 {
			t.Errorf("kas %s", kas.Raw)
		}
		bri := byKey(must(t, call(t, "GET", bspBase, nil), 200).List, "name", "BRI (draf)")
		r := call(t, "POST", cbaBase, map[string]any{"name": "Kas Salah", "kind": "cash", "accountName": "Kas", "currencyCode": idr,
			"statementProfileCode": bri["code"], "invoiceDefault": true})
		if r.Status != 422 || r.problem("statementProfileCode") == "" || r.problem("invoiceDefault") == "" {
			t.Errorf("kas rules %d %s", r.Status, r.Raw)
		}
		bank := must(t, call(t, "POST", bkBase, map[string]any{"name": "Bank Kas Uji " + acctNo("B")}), 201)
		r = call(t, "POST", cbaBase, map[string]any{"name": "Bank Tanpa Nomor", "bankCode": bank.str("code"), "accountName": "PT Uji", "currencyCode": idr, "cashCeiling": 100})
		if r.Status != 422 || r.problem("accountNumber") == "" || r.problem("cashCeiling") == "" {
			t.Errorf("bank rules %d %s", r.Status, r.Raw)
		}
		withProfile := must(t, call(t, "POST", cbaBase, map[string]any{"name": "BRI Mutasi " + acctNo("R"), "bankCode": bank.str("code"), "accountName": "PT Uji",
			"accountNumber": acctNo("9") + "01", "currencyCode": idr, "statementProfileCode": bri["code"]}), 201)
		if withProfile.str("statementProfileCode") != bri["code"] || withProfile.str("kind") != "bank" {
			t.Errorf("profile %s", withProfile.Raw)
		}
		if d := call(t, "DELETE", bspBase+"/"+bri["code"].(string), nil); d.Status == 200 || d.Status == 204 {
			t.Errorf("a profile in use was deleted: %d", d.Status)
		}
	})

	t.Run("CB04 one Kas & Bank account per bank account (decision P2)", func(t *testing.T) {
		idr := idrCode(t)
		gl := newAccount(t, "cash_bank", nil)
		bank := must(t, call(t, "POST", bkBase, map[string]any{"name": "Bank GL Uji " + acctNo("G")}), 201)
		must(t, call(t, "POST", cbaBase, map[string]any{"name": "Rek A " + acctNo("A"), "bankCode": bank.str("code"), "accountName": "PT Uji",
			"accountNumber": acctNo("7") + "11", "currencyCode": idr, "glAccountCode": gl.str("code")}), 201)
		r := call(t, "POST", cbaBase, map[string]any{"name": "Rek B " + acctNo("B"), "bankCode": bank.str("code"), "accountName": "PT Uji",
			"accountNumber": acctNo("7") + "22", "currencyCode": idr, "glAccountCode": gl.str("code")})
		if r.Status != 422 || r.problem("glAccountCode") == "" {
			t.Errorf("shared GL account %d %s", r.Status, r.Raw)
		}
	})

	t.Run("CB05 numbering of cash documents per legal entity", func(t *testing.T) {
		list := must(t, call(t, "GET", "/pm/masters/numbering", nil), 200).List
		for _, dt := range []string{"ACCT.CR", "ACCT.CP", "ACCT.CT"} {
			if n := byKey(list, "docType", dt); n == nil || n["scope"] != "company" {
				t.Errorf("%s: %v", dt, n)
			}
		}
	})
}
