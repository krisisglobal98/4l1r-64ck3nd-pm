//go:build e2e

// Employee Management, stage 5 (Portal Master side): the master Jenis Dokumen Karyawan.
package e2e

import (
	"strings"
	"testing"
)

const edBase = "/pm/masters/employee-document-types"

func TestEmployeeDocumentTypes(t *testing.T) {
	t.Run("EDT01 a company starts with the common document types; KTP is sensitive, required, uploaded by employees", func(t *testing.T) {
		list := must(t, call(t, "GET", edBase, nil), 200)
		byName := map[string]map[string]any{}
		for _, x := range list.List {
			byName[x["name"].(string)] = x
		}
		ktp := byName["KTP"]
		if len(list.List) < 13 || ktp == nil || ktp["sensitive"] != true || ktp["required"] != true || ktp["selfUpload"] != true || ktp["category"] != "identity" {
			t.Fatalf("seeded %d: %v", len(list.List), ktp)
		}
		if s := byName["SIM"]; s == nil || s["hasExpiry"] != true || s["multiple"] != true {
			t.Errorf("SIM: %v", s)
		}
		if list.List[0]["category"] != "identity" {
			t.Errorf("ordered by category: %v", list.List[0])
		}
	})

	t.Run("EDT02 required for listed types and jabatan, with a retention schedule; codes kept in their stored spelling", func(t *testing.T) {
		st := newStatus(t)
		grade := must(t, call(t, "POST", grBase, map[string]any{"name": "Grade dokumen", "rank": nextGradeRank()}), 201).str("code")
		jab := must(t, call(t, "POST", jbBase, map[string]any{"name": "Operator Alat Berat", "gradeCode": grade, "kind": "fungsional", "levelCode": "unit"}), 201).str("code")
		jra := schedule(t, map[string]any{"name": "Berkas kepegawaian " + uniq("U"), "activeYears": 2, "inactiveYears": 8, "finalAction": "destroy"})
		r := must(t, call(t, "POST", edBase, map[string]any{"name": "Sertifikat K3 " + uniq("U"), "category": "license", "required": true,
			"employmentTypeCodes": []string{strings.ToLower(st)}, "jabatanCodes": []string{jab}, "hasExpiry": true, "numberRequired": true,
			"retentionCode": jra.str("code")}), 201)
		if !genCodeOf("MDK").MatchString(r.str("code")) || r.Obj["retentionName"] != jra.str("name") {
			t.Fatalf("created: %s", r.Raw)
		}
		if l := r.Obj["employmentTypeCodes"].([]any); len(l) != 1 || l[0] != st {
			t.Errorf("types: %v", l)
		}
		// A partial update keeps the lists and the schedule.
		u := must(t, call(t, "PUT", edBase+"/"+r.str("code"), map[string]any{"selfUpload": true}), 200)
		if u.Obj["selfUpload"] != true || len(u.Obj["jabatanCodes"].([]any)) != 1 || u.Obj["retentionCode"] != jra.str("code") {
			t.Errorf("updated: %s", u.Raw)
		}
		// The schedule is in use now.
		if d := call(t, "DELETE", jraBase+"/"+jra.str("code"), nil); want(t, d, 409) && !strings.Contains(d.str("message"), "jenis dokumen karyawan") {
			t.Errorf("delete schedule: %s", d.Raw)
		}
		// Not required any more: the lists must go too.
		if x := call(t, "PUT", edBase+"/"+r.str("code"), map[string]any{"required": false}); want(t, x, 422) &&
			x.problem("employmentTypeCodes") != "Hanya untuk dokumen wajib; centang Wajib atau kosongkan daftar ini." {
			t.Errorf("not required with lists: %s", x.Raw)
		}
		ok := must(t, call(t, "PUT", edBase+"/"+r.str("code"), map[string]any{"required": false, "employmentTypeCodes": []string{}, "jabatanCodes": []string{}}), 200)
		if len(ok.Obj["employmentTypeCodes"].([]any)) != 0 {
			t.Errorf("cleared: %s", ok.Raw)
		}
	})

	t.Run("EDT03 refusals: category, unknown codes, one name", func(t *testing.T) {
		cases := []struct {
			body       map[string]any
			field, msg string
		}{
			{map[string]any{"name": "x"}, "category", "Kategori wajib diisi."},
			{map[string]any{"name": "x", "category": "ktp"}, "category", "Kategori harus salah satu dari: identity, employment, decree, education, license, finance, exit, other."},
			{map[string]any{"name": "x", "category": "other", "required": true, "employmentTypeCodes": []string{"NOPE"}}, "employmentTypeCodes", `Jenis hubungan kerja "NOPE" tidak ditemukan.`},
			{map[string]any{"name": "x", "category": "other", "required": true, "jabatanCodes": []string{"NOPE"}}, "jabatanCodes", `Jabatan "NOPE" tidak ditemukan.`},
			{map[string]any{"name": "x", "category": "other", "retentionCode": "NOPE"}, "retentionCode", `Jadwal retensi "NOPE" tidak ditemukan.`},
			{map[string]any{"name": "ktp", "category": "identity"}, "name", ""},
		}
		for _, c := range cases {
			r := call(t, "POST", edBase, c.body)
			if want(t, r, 422) && (c.msg == "" && r.problem(c.field) == "" || c.msg != "" && r.problem(c.field) != c.msg) {
				t.Errorf("%s: got %q, want %q (%s)", c.field, r.problem(c.field), c.msg, trunc(r.Raw))
			}
		}
	})

	t.Run("EDT04 Excel template with the lists", func(t *testing.T) {
		if r := call(t, "GET", edBase+"/template.xlsx", nil); r.Status != 200 || !strings.Contains(r.Header.Get("Content-Type"), "spreadsheet") {
			t.Errorf("template: %d", r.Status)
		}
	})
}
