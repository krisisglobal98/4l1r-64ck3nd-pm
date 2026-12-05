//go:build e2e

// Employee Self Service, Tahap 0 (Portal Master side): the masters Jenis Layanan Karyawan and Tim Layanan Karyawan.
package e2e

import (
	"strings"
	"testing"
)

const (
	esvBase = "/pm/masters/employee-service-types"
	estBase = "/pm/masters/employee-service-teams"
)

func TestEmployeeServices(t *testing.T) {
	t.Run("ESV01 a company starts with the first catalog: HR services, the optional ones off, Employee Management's two entries; a central team", func(t *testing.T) {
		list := must(t, call(t, "GET", esvBase, nil), 200)
		by := map[string]map[string]any{}
		for _, x := range list.List {
			by[x["name"].(string)] = x
		}
		skk := by["Surat Keterangan Kerja"]
		if skk == nil || skk["resultKind"] != "letter" || skk["numberingDocType"] != "ESS.SKK" || skk["slaDays"] != float64(2) || skk["active"] != true {
			t.Fatalf("SKK: %v", skk)
		}
		if fs := skk["fields"].([]any); len(fs) != 4 || fs[0].(map[string]any)["key"] != "tujuan_surat" {
			t.Errorf("SKK fields: %v", fs)
		}
		if !strings.Contains(skk["formSpec"].(string), "Tujuan surat | pilihan | wajib | Pengajuan kredit / KPR;") {
			t.Errorf("form spec: %q", skk["formSpec"])
		}
		if x := by["Surat Keterangan Penghasilan"]; x == nil || x["sensitive"] != true || x["active"] != false {
			t.Errorf("SKP off and sensitive: %v", x)
		}
		if x := by["Perubahan Data Pribadi"]; x == nil || x["owner"] != "em" || x["linkPath"] != "/employee-self-service/profile" || x["feedKind"] != "em.request" {
			t.Errorf("EM entry: %v", x)
		}
		if !genCodeOf("MLY").MatchString(skk["code"].(string)) {
			t.Errorf("code: %v", skk["code"])
		}
		teams := must(t, call(t, "GET", estBase, nil), 200)
		if len(teams.List) == 0 || teams.List[0]["central"] != true || !genCodeOf("MTY").MatchString(teams.List[0]["code"].(string)) {
			t.Errorf("central team: %s", teams.Raw)
		}
	})

	t.Run("ESV02 an HR letter: form spec parsed into fields, template checked against them, format must exist", func(t *testing.T) {
		name := "Surat Keterangan Magang " + uniq("U")
		r := must(t, call(t, "POST", esvBase, map[string]any{"name": name, "category": "letter", "resultKind": "letter", "numberingDocType": "ess.skk",
			"formSpec":       "Tujuan | pilihan | wajib | Kampus; Lainnya\nCatatan | paragraf\nCatatan | teks",
			"letterTemplate": "Menerangkan {nama} ({noInduk}) untuk {isian:tujuan}. {isian:catatan_2}", "slaDays": 4}), 201)
		fs := r.Obj["fields"].([]any)
		if len(fs) != 3 || fs[2].(map[string]any)["key"] != "catatan_2" || r.Obj["numberingDocType"] != "ESS.SKK" || r.Obj["owner"] != "hr" || r.Obj["approval"] != "none" {
			t.Fatalf("created: %s", r.Raw)
		}
		if x := call(t, "PUT", esvBase+"/"+r.str("code"), map[string]any{"letterTemplate": "{gaji} untuk {isian:tidak_ada}"}); want(t, x, 422) && !strings.Contains(x.problem("letterTemplate"), "{gaji}") {
			t.Errorf("unknown placeholder: %s", x.Raw)
		}
		if x := call(t, "PUT", esvBase+"/"+r.str("code"), map[string]any{"numberingDocType": "ESS.TIDAK"}); want(t, x, 422) && !strings.Contains(x.problem("numberingDocType"), "belum ada") {
			t.Errorf("unknown format: %s", x.Raw)
		}
		// A partial update keeps the form.
		u := must(t, call(t, "PUT", esvBase+"/"+r.str("code"), map[string]any{"sensitive": true}), 200)
		if len(u.Obj["fields"].([]any)) != 3 || u.Obj["sensitive"] != true {
			t.Errorf("kept: %s", u.Raw)
		}
	})

	t.Run("ESV03 refusals: a module entry needs its page and no form; a letter needs a format; bad form lines name the line", func(t *testing.T) {
		cases := []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{"name": uniq("Cuti "), "category": "request", "owner": "leave"}, "linkPath", "Wajib untuk layanan milik modul lain"},
			{map[string]any{"name": uniq("Cuti "), "category": "request", "owner": "leave", "linkPath": "/leave", "formSpec": "A | teks"}, "formSpec", "memakai formulir modul itu"},
			{map[string]any{"name": uniq("Cuti "), "category": "request", "owner": "leave", "linkPath": "/leave", "approval": "supervisor"}, "approval", "diatur modul itu"},
			{map[string]any{"name": uniq("Cuti "), "category": "request", "owner": "leave", "linkPath": "http://x"}, "linkPath", "diawali /"},
			{map[string]any{"name": uniq("Surat "), "category": "letter", "resultKind": "letter"}, "numberingDocType", "Wajib untuk hasil Surat"},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "numberingDocType": "ESS.SKK"}, "numberingDocType", "Hanya untuk hasil Surat"},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "formSpec": "A | pilihan | wajib | satu"}, "formSpec", "Baris 1: isian pilihan butuh sedikitnya dua"},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "formSpec": "A\nB | gambar"}, "formSpec", "Baris 2: jenis isian \"gambar\""},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "slaDays": 61}, "slaDays", "paling lama 60"},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "owner": "payroll-x"}, "owner", "harus salah satu"},
			{map[string]any{"name": uniq("Tanya "), "category": "question", "workLocationCodes": []string{"NOPE"}}, "workLocationCodes", "tidak ditemukan"},
		}
		for _, c := range cases {
			if x := call(t, "POST", esvBase, c.body); want(t, x, 422) && !strings.Contains(x.problem(c.field), c.text) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
		ok := must(t, call(t, "POST", esvBase, map[string]any{"name": uniq("Klaim "), "category": "request", "owner": "reimbursement", "linkPath": "/reimbursement/new", "feedKind": "reimbursement.claim"}), 201)
		if ok.Obj["fields"] == nil || len(ok.Obj["fields"].([]any)) != 0 {
			t.Errorf("module entry: %s", ok.Raw)
		}
	})

	t.Run("ESV04 teams: one central per company, a location in one team, members are employees; usage blocks deleting a location", func(t *testing.T) {
		if x := call(t, "POST", estBase, map[string]any{"name": uniq("Pusat "), "central": true}); want(t, x, 422) && !strings.Contains(x.problem("central"), "sudah ada") {
			t.Errorf("second central: %s", x.Raw)
		}
		if x := call(t, "POST", estBase, map[string]any{"name": uniq("Tanpa ")}); want(t, x, 422) && x.problem("workLocationCodes") == "" {
			t.Errorf("no location: %s", x.Raw)
		}
		loc := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "remote"}), 201).str("code")
		emp := newEmployee(t)
		team := must(t, call(t, "POST", estBase, map[string]any{"name": uniq("Tim Kebun "), "workLocationCodes": []string{strings.ToLower(loc)}, "memberCodes": []string{emp}}), 201)
		if l := team.Obj["workLocationCodes"].([]any); len(l) != 1 || l[0] != loc {
			t.Errorf("stored spelling: %s", team.Raw)
		}
		if x := call(t, "POST", estBase, map[string]any{"name": uniq("Tim Lain "), "workLocationCodes": []string{loc}}); want(t, x, 422) && !strings.Contains(x.problem("workLocationCodes"), "sudah dilayani tim "+team.str("code")) {
			t.Errorf("location twice: %s", x.Raw)
		}
		if d := call(t, "DELETE", wlBase+"/"+loc, nil); want(t, d, 409) && !strings.Contains(d.str("message"), "tim layanan karyawan") {
			t.Errorf("delete location in use: %s", d.Raw)
		}
		loc2 := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "remote"}), 201).str("code")
		if x := call(t, "POST", estBase, map[string]any{"name": uniq("Tim Orang "), "workLocationCodes": []string{loc2}, "memberCodes": []string{"MKY-NOPE"}}); want(t, x, 422) &&
			!strings.Contains(x.problem("memberCodes"), "tidak ditemukan") {
			t.Errorf("unknown member: %s", x.Raw)
		}
	})

	t.Run("ESV06 tiered approval: an ordered chain of supervisor, supervisor2, hr_manager; only for approval chain", func(t *testing.T) {
		r := must(t, call(t, "POST", esvBase, map[string]any{"name": uniq("Mutasi Atas Permintaan "), "category": "request", "approval": "chain",
			"approvalSteps": []string{"supervisor", "SUPERVISOR2", "hr_manager"}, "resultKind": "action"}), 201)
		if l := r.Obj["approvalSteps"].([]any); len(l) != 3 || l[1] != "supervisor2" {
			t.Fatalf("chain: %s", r.Raw)
		}
		cases := []struct {
			body map[string]any
			text string
		}{
			{map[string]any{"name": uniq("A "), "category": "request", "approval": "chain"}, "Pilih tahap"},
			{map[string]any{"name": uniq("A "), "category": "request", "approval": "chain", "approvalSteps": []string{"supervisor2"}}, "menyusul atasan langsung"},
			{map[string]any{"name": uniq("A "), "category": "request", "approval": "chain", "approvalSteps": []string{"hr_manager", "supervisor"}}, "tahap terakhir"},
			{map[string]any{"name": uniq("A "), "category": "request", "approval": "none", "approvalSteps": []string{"supervisor"}}, "Hanya untuk Persetujuan berjenjang"},
			{map[string]any{"name": uniq("A "), "category": "request", "approval": "chain", "approvalSteps": []string{"direktur"}}, "supervisor, supervisor2"},
		}
		for _, c := range cases {
			if x := call(t, "POST", esvBase, c.body); want(t, x, 422) && !strings.Contains(x.problem("approvalSteps"), c.text) {
				t.Errorf("%v: %s", c.body, x.Raw)
			}
		}
		u := must(t, call(t, "PUT", esvBase+"/"+r.str("code"), map[string]any{"approval": "none", "approvalSteps": []string{}}), 200)
		if len(u.Obj["approvalSteps"].([]any)) != 0 {
			t.Errorf("cleared: %s", u.Raw)
		}
	})

	t.Run("ESV05 Excel: both masters have a template", func(t *testing.T) {
		for _, b := range []string{esvBase, estBase} {
			r := call(t, "GET", b+"/template.xlsx", nil)
			if r.Status != 200 || len(r.Raw) < 1000 {
				t.Errorf("%s template: %d", b, r.Status)
			}
		}
	})
}
