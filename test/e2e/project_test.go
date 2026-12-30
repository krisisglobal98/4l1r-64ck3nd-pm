//go:build e2e

// Project Management, Tahap 0 (Portal Master side): Status Tugas, Template Proyek, Jenis Proyek and what the project
// service reads at GET /pm/project-*.
package e2e

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

const (
	pjsBase = "/pm/masters/project-statuses"
	pjtBase = "/pm/masters/project-templates"
	pjyBase = "/pm/masters/project-types"
)

func st(code string, more ...any) map[string]any {
	m := map[string]any{"statusCode": code}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	return m
}

func objs(x any) []map[string]any {
	out := []map[string]any{}
	for _, r := range x.([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func find(list []map[string]any, code string) map[string]any {
	for _, x := range list {
		if x["code"] == code {
			return x
		}
	}
	return nil
}

func TestProjectMasters(t *testing.T) {
	status := func(t *testing.T, category string) string {
		t.Helper()
		return must(t, call(t, "POST", pjsBase, map[string]any{"name": uniq("Status "), "category": category}), 201).str("code")
	}

	t.Run("PJ01 a company starts with six statuses, three templates (Kanban first) and four kinds", func(t *testing.T) {
		s := must(t, call(t, "GET", pjsBase, nil), 200)
		if len(s.List) < 6 || s.List[0]["name"] != "Belum Dikerjakan" || s.List[0]["category"] != "todo" || !genCodeOf("MSG").MatchString(s.List[0]["code"].(string)) {
			t.Fatalf("statuses: %s", trunc(s.Raw))
		}
		done := byName(s.List)["Selesai"]
		if done == nil || done["category"] != "done" || done["color"] != "green" {
			t.Errorf("Selesai: %v", done)
		}
		tp := must(t, call(t, "GET", pjtBase, nil), 200)
		if len(tp.List) < 3 || tp.List[0]["name"] != "Kanban Umum" || tp.List[0]["method"] != "kanban" || !genCodeOf("MTR").MatchString(tp.List[0]["code"].(string)) {
			t.Fatalf("templates: %s", trunc(tp.Raw))
		}
		by := byName(tp.List)
		if x := by["Scrum Tim Pengembang"]; x == nil || x["method"] != "scrum" || len(objs(x["statuses"])) != 6 || x["labels"] != "Backend, Frontend, Perbaikan, Dokumentasi" {
			t.Errorf("scrum: %v", x)
		}
		if x := by["Proyek Bertahap"]; x == nil || x["method"] != "phased" || len(objs(x["phases"])) != 5 || objs(x["tasks"])[0]["phase"] != "Persiapan" {
			t.Errorf("phased: %v", x)
		}
		ty := byName(must(t, call(t, "GET", pjyBase, nil), 200).List)
		if x := ty["Teknologi Informasi"]; x == nil || x["templateCode"] != by["Scrum Tim Pengembang"]["code"] || !genCodeOf("MJY").MatchString(x["code"].(string)) {
			t.Errorf("Teknologi Informasi: %v", x)
		}
	})

	t.Run("PJ02 a status needs a category; its name is unique; the category stays while a template uses it, and so does the status", func(t *testing.T) {
		a := must(t, call(t, "POST", pjsBase, map[string]any{"name": uniq("Menunggu "), "category": "doing"}), 201)
		if a.str("color") != "gray" || a.Obj["sortOrder"] != float64(0) {
			t.Errorf("defaults: %s", a.Raw)
		}
		for _, c := range []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{"name": uniq("S ")}, "category", "wajib"},
			{map[string]any{"name": uniq("S "), "category": "ditunda"}, "category", ""},
			{map[string]any{"name": uniq("S "), "category": "todo", "color": "pink"}, "color", ""},
			{map[string]any{"name": uniq("S "), "category": "todo", "sortOrder": 10000}, "sortOrder", "paling besar"},
			{map[string]any{"name": strings.ToUpper(a.str("name")), "category": "todo"}, "name", "sudah ada"},
		} {
			if x := call(t, "POST", pjsBase, c.body); want(t, x, 422) && (x.problem(c.field) == "" || !strings.Contains(x.problem(c.field), c.text)) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
		// Free until a template uses it.
		must(t, call(t, "PUT", pjsBase+"/"+a.str("code"), map[string]any{"category": "todo"}), 200)
		tp := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Pemakai "), "statuses": []any{st(a.str("code")), st(status(t, "done"))}}), 201)
		if x := call(t, "PUT", pjsBase+"/"+a.str("code"), map[string]any{"category": "done"}); want(t, x, 422) && !strings.Contains(x.problem("category"), "dipakai Template Proyek") {
			t.Errorf("category in use: %s", x.Raw)
		}
		must(t, call(t, "PUT", pjsBase+"/"+a.str("code"), map[string]any{"color": "red", "name": uniq("Menunggu Pihak Lain ")}), 200)
		if d := call(t, "DELETE", pjsBase+"/"+a.str("code"), nil); want(t, d, 409) && !strings.Contains(d.str("message"), "1 template proyek") {
			t.Errorf("delete in use: %s", d.Raw)
		}
		must(t, call(t, "DELETE", pjtBase+"/"+tp.str("code"), nil), 204)
		must(t, call(t, "DELETE", pjsBase+"/"+a.str("code"), nil), 204)
	})

	t.Run("PJ03 a template: the board starts and ends, a status once, one WIP limit per column, phases only when phased, a task in a known phase", func(t *testing.T) {
		todo, doing, review, done := status(t, "todo"), status(t, "doing"), status(t, "doing"), status(t, "done")
		x := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Papan "), "labels": "Penting; penting, Dokumen\n Hukum ", "statuses": []any{
			st(strings.ToLower(todo)), st(doing, "columnName", "Proses", "wipLimit", 4), st(review, "columnName", "proses"), st(done)}}), 201)
		s := objs(x.Obj["statuses"])
		if x.str("method") != "kanban" || s[0]["statusCode"] != todo || s[1]["wipLimit"] != float64(4) || x.str("labels") != "Penting, Dokumen, Hukum" ||
			len(objs(x.Obj["phases"])) != 0 || len(objs(x.Obj["tasks"])) != 0 {
			t.Fatalf("stored: %s", x.Raw)
		}
		ok := []any{st(todo), st(done)}
		many := []any{}
		for i := 0; i < 13; i++ {
			many = append(many, st(todo))
		}
		for _, c := range []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{}, "statuses", "minimal satu status"},
			{map[string]any{"statuses": []any{st(todo), st(doing)}}, "statuses", "berkategori Selesai"},
			{map[string]any{"statuses": []any{st(done)}}, "statuses", "belum selesai"},
			{map[string]any{"statuses": many}, "statuses", "12"},
			{map[string]any{"statuses": []any{st(todo), st(strings.ToLower(todo)), st(done)}}, "statuses.1.statusCode", "sama dengan baris 1"},
			{map[string]any{"statuses": []any{st(todo), st("MSG-NOPE")}}, "statuses.1.statusCode", "tidak ditemukan"},
			{map[string]any{"statuses": []any{st(todo), st("")}}, "statuses.1.statusCode", "wajib"},
			{map[string]any{"statuses": []any{st(doing, "columnName", "P", "wipLimit", 2), st(review, "columnName", "p", "wipLimit", 3), st(done)}}, "statuses.1.wipLimit", "satu kolom satu batas"},
			{map[string]any{"statuses": []any{st(todo, "wipLimit", 0), st(done)}}, "statuses.0.wipLimit", ""},
			{map[string]any{"statuses": ok, "method": "waterfall"}, "method", ""},
			{map[string]any{"statuses": ok, "method": "phased"}, "phases", "minimal satu tahap"},
			{map[string]any{"statuses": ok, "phases": []any{map[string]any{"name": "Awal"}}}, "phases", "hanya untuk metode kerja Bertahap"},
			{map[string]any{"statuses": ok, "method": "phased", "phases": []any{map[string]any{"name": "Awal"}, map[string]any{"name": "awal"}}}, "phases.1.name", "sudah dipakai"},
			{map[string]any{"statuses": ok, "tasks": []any{map[string]any{"title": "A", "phase": "Awal"}}}, "tasks.0.phase", "kosongkan"},
			{map[string]any{"statuses": ok, "method": "phased", "phases": []any{map[string]any{"name": "Awal"}}, "tasks": []any{map[string]any{"title": "A", "phase": "Akhir"}}}, "tasks.0.phase", "tidak ada di daftar tahap"},
			{map[string]any{"statuses": ok, "tasks": []any{map[string]any{"title": "A", "kind": "epic"}}}, "tasks.0.kind", ""},
			{map[string]any{"statuses": ok, "labels": strings.Repeat("x", 41)}, "labels", "terlalu panjang"},
		} {
			c.body["name"] = uniq("T ")
			if r := call(t, "POST", pjtBase, c.body); want(t, r, 422) && (r.problem(c.field) == "" || !strings.Contains(r.problem(c.field), c.text)) {
				t.Errorf("%v → %s: %s", c.body, c.field, r.Raw)
			}
		}
		// The form sends hidden lists as null; a phase keeps its spelling in the tasks.
		p := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Bertahap "), "method": "phased", "statuses": ok, "phases": []any{map[string]any{"name": "Awal", "days": 3}},
			"tasks": []any{map[string]any{"title": "Mulai", "phase": "AWAL"}}}), 201)
		if k := objs(p.Obj["tasks"])[0]; k["phase"] != "Awal" || k["kind"] != "task" {
			t.Errorf("task: %v", k)
		}
		q := must(t, call(t, "PUT", pjtBase+"/"+p.str("code"), map[string]any{"method": "scrum", "phases": nil, "tasks": nil}), 200)
		if len(objs(q.Obj["phases"])) != 0 || len(objs(q.Obj["statuses"])) != 2 {
			t.Errorf("to scrum: %s", q.Raw)
		}
		// A status deactivated later stays in the templates that hold it, and is not chosen anew.
		must(t, call(t, "PUT", pjsBase+"/"+review, map[string]any{"active": false}), 200)
		must(t, call(t, "PUT", pjtBase+"/"+x.str("code"), map[string]any{"description": "Tetap"}), 200)
		if r := call(t, "POST", pjtBase, map[string]any{"name": uniq("T "), "statuses": []any{st(review), st(done)}}); want(t, r, 422) && !strings.Contains(r.problem("statuses.0.statusCode"), "nonaktif") {
			t.Errorf("inactive: %s", r.Raw)
		}
	})

	t.Run("PJ04 a kind of project offers a live template; the template stays while a kind uses it", func(t *testing.T) {
		tp := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Untuk Jenis "), "statuses": []any{st(status(t, "todo")), st(status(t, "done"))}}), 201)
		y := must(t, call(t, "POST", pjyBase, map[string]any{"name": uniq("Jenis "), "templateCode": strings.ToLower(tp.str("code"))}), 201)
		if y.str("templateCode") != tp.str("code") {
			t.Errorf("stored spelling: %s", y.Raw)
		}
		if r := call(t, "POST", pjyBase, map[string]any{"name": uniq("Jenis "), "templateCode": "MTR-NOPE"}); want(t, r, 422) && !strings.Contains(r.problem("templateCode"), "tidak ditemukan") {
			t.Errorf("unknown: %s", r.Raw)
		}
		if d := call(t, "DELETE", pjtBase+"/"+tp.str("code"), nil); want(t, d, 409) && !strings.Contains(d.str("message"), "1 jenis proyek") {
			t.Errorf("delete in use: %s", d.Raw)
		}
		must(t, call(t, "POST", pjyBase, map[string]any{"name": uniq("Tanpa Template ")}), 201)
	})

	t.Run("PJ05 what the project service reads: the board worked out into columns; what is out of use is left out", func(t *testing.T) {
		todo, doing, review, done := status(t, "todo"), status(t, "doing"), status(t, "doing"), status(t, "done")
		tp := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Baca "), "sortOrder": 9000, "labels": "A, B", "statuses": []any{
			st(todo), st(doing, "columnName", "Proses"), st(review, "columnName", "PROSES", "wipLimit", 5), st(done)}}), 201).str("code")
		ty := must(t, call(t, "POST", pjyBase, map[string]any{"name": uniq("Baca Jenis "), "templateCode": tp}), 201).str("code")

		x := find(must(t, call(t, "GET", "/pm/project-templates", nil), 200).List, tp)
		if x == nil {
			t.Fatal("template not read")
		}
		c := objs(x["columns"])
		if len(c) != 3 || c[1]["name"] != "Proses" || c[1]["wipLimit"] != float64(5) || len(objs(c[1]["statuses"])) != 2 ||
			objs(c[1]["statuses"])[1]["category"] != "doing" || c[0]["name"] != objs(c[0]["statuses"])[0]["name"] || len(x["labels"].([]any)) != 2 {
			t.Errorf("columns: %v", x)
		}
		if l := must(t, call(t, "GET", "/pm/project-templates", nil), 200).List; l[0]["name"] != "Kanban Umum" {
			t.Errorf("the default comes first, a template without an order last: %v", l[0])
		}
		// An inactive status is not offered, but stays on the board that has it.
		must(t, call(t, "PUT", pjsBase+"/"+review, map[string]any{"active": false}), 200)
		if find(must(t, call(t, "GET", "/pm/project-statuses", nil), 200).List, review) != nil {
			t.Error("inactive status offered")
		}
		x = find(must(t, call(t, "GET", "/pm/project-templates", nil), 200).List, tp)
		if len(objs(objs(x["columns"])[1]["statuses"])) != 2 {
			t.Errorf("the board lost an inactive status: %v", x)
		}
		// A kind whose template is out of use has none.
		must(t, call(t, "PUT", pjtBase+"/"+tp, map[string]any{"active": false}), 200)
		if k := find(must(t, call(t, "GET", "/pm/project-types", nil), 200).List, ty); k == nil || k["templateCode"] != nil {
			t.Errorf("kind: %v", k)
		}
		if find(must(t, call(t, "GET", "/pm/project-templates", nil), 200).List, tp) != nil {
			t.Error("inactive template offered")
		}
	})

	t.Run("PJ06 another company has its own masters and never sees these", func(t *testing.T) {
		code := must(t, call(t, "POST", pjtBase, map[string]any{"name": uniq("Rahasia "), "statuses": []any{st(status(t, "todo")), st(status(t, "done"))}}), 201)
		theirs := must(t, call(t, "GET", pjtBase, nil, as(tenantB)...), 200).List
		if len(theirs) != 3 || byName(theirs)[code.str("name")] != nil {
			t.Errorf("templates of the other company: %d", len(theirs))
		}
		if len(must(t, call(t, "GET", "/pm/project-statuses", nil, as(tenantB)...), 200).List) != 6 {
			t.Error("statuses of the other company")
		}
		if r := call(t, "GET", pjtBase+"/"+code.str("code"), nil, as(tenantB)...); r.Status == 200 && r.str("name") == code.str("name") {
			t.Errorf("read across companies: %s", r.Raw)
		}
	})

	t.Run("PJ07 Excel: templates with their columns and lists; a board, phases and tasks from cells; problems name the column", func(t *testing.T) {
		for base, cols := range map[string][]string{
			pjsBase: {"Nama Status *", "Kategori *", "Warna"},
			pjyBase: {"Nama Jenis Proyek *", "Template Bawaan"},
			pjtBase: {"Nama Template *", "Metode Kerja", "Status Papan *", "Label", "Tahap", "Pekerjaan Awal"},
		} {
			f, err := excelize.OpenReader(bytes.NewReader(must(t, call(t, "GET", base+"/template.xlsx", nil), 200).Raw))
			if err != nil {
				t.Fatalf("%s: %v", base, err)
			}
			rows, _ := f.GetRows("Data")
			head := strings.ToLower(strings.Join(rows[0], "|"))
			for _, c := range cols {
				if !strings.Contains(head, strings.ToLower(c)) {
					t.Errorf("%s lacks %q in %q", base, c, head)
				}
			}
		}
		a, b := uniq("Impor Mulai "), uniq("Impor Beres ")
		s := upload(t, pjsBase, true, []any{"Kode", "Nama Status", "Kategori", "Warna", "Urutan Tampil"}, []any{"", a, "Belum mulai", "Biru", 5}, []any{"", b, "Selesai", "", ""})
		if s.Obj["committed"] != true || s.Obj["added"] != 2.0 {
			t.Fatalf("statuses %s %s", counts(s), trunc(s.Raw))
		}
		head := []any{"Kode", "Nama Template", "Metode Kerja", "Status Papan", "Label", "Tahap", "Pekerjaan Awal"}
		name := uniq("Impor Template ")
		good := []any{"", name, "Bertahap", a + " | Antrean | 7\n" + b, "Satu, Dua", "Awal | 5\nAkhir", "Rapat | | Awal\nCek hasil | Bug | akhir"}
		x := upload(t, pjtBase, false, head, good,
			[]any{"", uniq("Salah "), "Kanban", a + "\nTidak Ada", "", "", ""},
			[]any{"", uniq("Salah "), "Kanban", a + " | | banyak\n" + b, "", "", ""},
			[]any{"", uniq("Salah "), "Kanban", a + "\n" + b, "", "Awal | 5", ""},
			[]any{"", uniq("Salah "), "Kanban", a + "\n" + b, "", "", "Rapat | Epik"},
			[]any{"", uniq("Salah "), "Kanban", a + "\n" + a, "", "", ""},
		)
		if x.Obj["failed"] != 5.0 || x.Obj["added"] != 1.0 {
			t.Errorf("check %s %s", counts(x), trunc(x.Raw))
		}
		for i, text := range []string{"", "tidak ditemukan", "batas WIP harus bilangan bulat", "hanya untuk metode kerja Bertahap", "tidak dikenal", "Status Papan"} {
			if p := rowProblems(x, i); !strings.Contains(p, text) || (i == 0 && p != "") {
				t.Errorf("row %d: %q lacks %q", i, p, text)
			}
		}
		x = upload(t, pjtBase, true, head, good)
		if x.Obj["committed"] != true {
			t.Fatalf("commit %s %s", counts(x), rowProblems(x, 0))
		}
		got := must(t, call(t, "GET", pjtBase+"/"+rowCode(x, 0), nil), 200)
		s0, tk := objs(got.Obj["statuses"])[0], objs(got.Obj["tasks"])
		if got.str("method") != "phased" || s0["columnName"] != "Antrean" || s0["wipLimit"] != float64(7) || objs(got.Obj["phases"])[0]["days"] != float64(5) ||
			tk[0]["kind"] != "task" || tk[1]["kind"] != "bug" || tk[1]["phase"] != "Akhir" {
			t.Errorf("stored: %s", got.Raw)
		}
		y := upload(t, pjyBase, true, []any{"Kode", "Nama Jenis Proyek", "Template Bawaan"}, []any{"", uniq("Impor Jenis "), strings.ToUpper(name)})
		if y.Obj["committed"] != true || must(t, call(t, "GET", pjyBase+"/"+rowCode(y, 0), nil), 200).str("templateCode") != rowCode(x, 0) {
			t.Errorf("kind %s %s", counts(y), rowProblems(y, 0))
		}
	})

	t.Run("PJ08 extra fields of a kind of project: checked, keyed once, kept under a new name, read by the project service", func(t *testing.T) {
		field := func(name, kind string, more ...any) map[string]any {
			f := map[string]any{"name": name, "kind": kind}
			for i := 0; i+1 < len(more); i += 2 {
				f[more[i].(string)] = more[i+1]
			}
			return f
		}
		for what, bad := range map[string][]any{
			"fields.0.name":    {field("", "text")},
			"fields.1.name":    {field("Lokasi", "text"), field("lokasi", "date")},
			"fields.0.kind":    {field("Lokasi", "warna")},
			"fields.0.options": {field("Kota", "choice", "options", "Jakarta, jakarta")},
		} {
			if r := call(t, "POST", pjyBase, map[string]any{"name": uniq("Salah "), "fields": bad}); want(t, r, 422) && r.problem(what) == "" {
				t.Errorf("%s: %s", what, r.Raw)
			}
		}
		many := []any{}
		for i := range 21 {
			many = append(many, field(fmt.Sprint("F", i), "text"))
		}
		if r := call(t, "POST", pjyBase, map[string]any{"name": uniq("Salah "), "fields": many}); want(t, r, 422) && r.problem("fields") == "" {
			t.Errorf("too many: %s", r.Raw)
		}
		name := uniq("Jenis Field ")
		x := must(t, call(t, "POST", pjyBase, map[string]any{"name": name, "fields": []any{field("Nomor Anggaran", "text", "key", "karangan"),
			field("Kota", "choice", "options", "Jakarta; Bandung")}}), 201)
		had := objs(x.Obj["fields"])
		k0, k1 := had[0]["key"].(string), had[1]["key"].(string)
		if k0 == "" || k0 == "karangan" || k0 == k1 || had[1]["options"] != "Jakarta, Bandung" || had[0]["options"] != nil {
			t.Fatalf("made: %s", x.Raw)
		}
		x = must(t, call(t, "PUT", pjyBase+"/"+x.str("code"), map[string]any{"code": x.str("code"), "name": name, "version": x.Obj["version"], "fields": []any{
			field("Kota Asal", "choice", "key", k1, "options", "Jakarta, Bandung, Bogor"), field("nomor anggaran", "text"), field("Tanggal Serah", "date")}}), 200)
		now := objs(x.Obj["fields"])
		if now[0]["key"] != k1 || now[1]["key"] != k0 || now[2]["key"] == "" || now[2]["key"] == k0 || now[2]["key"] == k1 {
			t.Errorf("changed: %s", x.Raw)
		}
		read := find(must(t, call(t, "GET", "/pm/project-types", nil), 200).List, x.str("code"))
		if f := objs(read["fields"]); len(f) != 3 || f[0]["name"] != "Kota Asal" || len(f[0]["options"].([]any)) != 3 || len(f[1]["options"].([]any)) != 0 {
			t.Errorf("read: %v", read)
		}
		head := []any{"Kode", "Nama Jenis Proyek", "Field Tambahan"}
		y := upload(t, pjyBase, false, head, []any{"", uniq("Impor Jenis "), "Biaya | Angka\nDisetujui | Ya/Tidak\nCatatan"}, []any{"", uniq("Salah "), "Biaya | Uang"},
			[]any{"", uniq("Salah "), "Kota | Pilihan | Jakarta"})
		if y.Obj["added"] != 1.0 || y.Obj["failed"] != 2.0 || !strings.Contains(rowProblems(y, 1), "tidak dikenal") || !strings.Contains(rowProblems(y, 2), "Field Tambahan") {
			t.Errorf("workbook %s %s", counts(y), trunc(y.Raw))
		}
	})
}
