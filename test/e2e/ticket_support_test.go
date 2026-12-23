//go:build e2e

// Ticket Support, Tahap 0 (Portal Master side): Kategori Tiket, Prioritas & SLA, Tim Penanganan, Kode Penyelesaian,
// what the ticket service reads at GET /pm/ticket-*, its number pattern, parameters and form.
package e2e

import (
	"strings"
	"testing"
)

const (
	tkcBase = "/pm/masters/ticket-categories"
	tkpBase = "/pm/masters/ticket-priorities"
	tktBase = "/pm/masters/ticket-teams"
	tkrBase = "/pm/masters/ticket-resolutions"
)

func byName(list []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, x := range list {
		out[x["name"].(string)] = x
	}
	return out
}

func TestTicketSupport(t *testing.T) {
	t.Run("TKS01 a company starts with P1–P4 and the matrix, the category tree with a subcategory per ALIR module, six resolution codes and a central team", func(t *testing.T) {
		pr := must(t, call(t, "GET", tkpBase, nil), 200)
		if len(pr.List) < 4 || pr.List[0]["name"] != "P1 Kritis" || pr.List[0]["rank"] != float64(1) || pr.List[0]["responseMinutes"] != float64(30) ||
			pr.List[0]["resolveMinutes"] != float64(240) || pr.List[0]["warnPercent"] != float64(75) || !genCodeOf("MSL").MatchString(pr.List[0]["code"].(string)) {
			t.Fatalf("priorities: %s", trunc(pr.Raw))
		}
		cells := 0
		for _, x := range pr.List[:4] {
			cells += len(x["matrixCells"].([]any))
		}
		if cells != 9 {
			t.Errorf("the matrix has nine cells, got %d", cells)
		}
		cats := byName(must(t, call(t, "GET", tkcBase, nil), 200).List)
		alir, reset := cats["Aplikasi ALIR"], cats["Reset Kata Sandi"]
		if alir == nil || alir["parentCode"] != nil || !genCodeOf("MKI").MatchString(alir["code"].(string)) {
			t.Fatalf("Aplikasi ALIR: %v", alir)
		}
		if x := cats["Akunting & Finance"]; x == nil || x["parentCode"] != alir["code"] || x["moduleKey"] != "accounting" {
			t.Errorf("module subcategory: %v", x)
		}
		if reset == nil || reset["kind"] != "request" || reset["resolveMinutes"] != float64(60) || len(reset["fields"].([]any)) != 1 {
			t.Errorf("Reset Kata Sandi: %v", reset)
		}
		if x := cats["Permintaan Akses"]; x == nil || x["approval"] != "supervisor" {
			t.Errorf("Permintaan Akses: %v", x)
		}
		if x := cats["Pertanyaan Umum"]; x == nil || x["kind"] != "question" {
			t.Errorf("Pertanyaan Umum: %v", x)
		}
		res := must(t, call(t, "GET", tkrBase, nil), 200)
		if len(res.List) < 6 || res.List[0]["outcome"] != "resolved" || !genCodeOf("MRS").MatchString(res.List[0]["code"].(string)) {
			t.Errorf("resolutions: %s", trunc(res.Raw))
		}
		team := byName(must(t, call(t, "GET", tktBase, nil), 200).List)["Tim Helpdesk TI"]
		if team == nil || team["central"] != true || len(team["categoryCodes"].([]any)) < 8 || len(team["workLocationCodes"].([]any)) != 0 ||
			!genCodeOf("MTH").MatchString(team["code"].(string)) {
			t.Errorf("central team: %v", team)
		}
		if x := must(t, call(t, "GET", "/pm/numbering/TKT.TICKET?date=2026-12-23", nil), 200); x.str("pattern") != "TKT/{YYYY}/{MM}/{SEQ:5}" {
			t.Errorf("number pattern: %s", x.Raw)
		}
	})

	t.Run("TKS02 categories: two levels, a request may need approval, a module from the list, a name once per parent, the form parsed", func(t *testing.T) {
		top := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Fasilitas "), "kind": "request", "sortOrder": 500}), 201)
		child := must(t, call(t, "POST", tkcBase, map[string]any{"name": "Lainnya", "parentCode": strings.ToLower(top.str("code")), "kind": "request",
			"approval": "coordinator", "formSpec": "Ruangan | teks | wajib\nKeterangan | paragraf", "responseMinutes": 30, "resolveMinutes": 120}), 201)
		if child.str("parentCode") != top.str("code") || len(child.Obj["fields"].([]any)) != 2 || child.str("approval") != "coordinator" {
			t.Fatalf("child: %s", child.Raw)
		}
		// The same name under another parent is fine; under the same parent it is not.
		other := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Gedung ")}), 201)
		must(t, call(t, "POST", tkcBase, map[string]any{"name": "Lainnya", "parentCode": other.str("code")}), 201)
		cases := []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{"name": "lainnya", "parentCode": top.str("code")}, "name", "di induk yang sama"},
			{map[string]any{"name": uniq("Cucu "), "parentCode": child.str("code")}, "parentCode", "induk harus kategori teratas"},
			{map[string]any{"name": uniq("X "), "kind": "incident", "approval": "supervisor"}, "approval", "hanya untuk kategori Permintaan"},
			{map[string]any{"name": uniq("X "), "moduleKey": "webmail"}, "moduleKey", "dari daftar"},
			{map[string]any{"name": uniq("X "), "responseMinutes": 60, "resolveMinutes": 30}, "resolveMinutes", "lebih cepat"},
			{map[string]any{"name": uniq("X "), "resolveMinutes": 50000}, "resolveMinutes", "paling lama"},
			{map[string]any{"name": uniq("X "), "parentCode": "MKI-NOPE"}, "parentCode", "tidak ditemukan"},
			{map[string]any{"name": uniq("X "), "priorityCode": "MSL-NOPE"}, "priorityCode", "tidak ditemukan"},
			{map[string]any{"name": uniq("X "), "formSpec": "A | gambar"}, "formSpec", "gambar"},
		}
		for _, c := range cases {
			if x := call(t, "POST", tkcBase, c.body); want(t, x, 422) && !strings.Contains(x.problem(c.field), c.text) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
		// A category with subcategories stays at the top; it is not deleted while they live.
		if x := call(t, "PUT", tkcBase+"/"+top.str("code"), map[string]any{"parentCode": other.str("code")}); want(t, x, 422) && !strings.Contains(x.problem("parentCode"), "subkategori") {
			t.Errorf("move a parent: %s", x.Raw)
		}
		if d := call(t, "DELETE", tkcBase+"/"+top.str("code"), nil); want(t, d, 409) && !strings.Contains(d.str("message"), "subkategori") {
			t.Errorf("delete a parent: %s", d.Raw)
		}
		// A partial update keeps the form.
		u := must(t, call(t, "PUT", tkcBase+"/"+child.str("code"), map[string]any{"confidential": true}), 200)
		if len(u.Obj["fields"].([]any)) != 2 || u.Obj["confidential"] != true || u.Obj["resolveMinutes"] != float64(120) {
			t.Errorf("kept: %s", u.Raw)
		}
	})

	t.Run("TKS03 priorities: a rank and a matrix cell belong to one priority; escalation 2 after 1; a priority in use is not deleted", func(t *testing.T) {
		p := must(t, call(t, "POST", tkpBase, map[string]any{"name": uniq("P9 Uji "), "rank": 9, "color": "gray", "responseMinutes": 600, "resolveMinutes": 4800,
			"escalate1Minutes": 60, "escalate2Minutes": 120}), 201)
		cases := []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{"name": uniq("P "), "rank": 9, "responseMinutes": 1, "resolveMinutes": 2}, "rank", "sudah dipakai"},
			{map[string]any{"name": uniq("P "), "rank": 10, "responseMinutes": 1, "resolveMinutes": 2}, "rank", "1 sampai 9"},
			{map[string]any{"name": uniq("P "), "rank": 8, "responseMinutes": 1, "resolveMinutes": 2, "matrixCells": []string{"COMPANY:HIGH"}}, "matrixCells", "sudah milik prioritas P1 Kritis"},
			{map[string]any{"name": uniq("P "), "rank": 8, "responseMinutes": 1, "resolveMinutes": 2, "matrixCells": []string{"semua:tinggi"}}, "matrixCells", "<dampak>:<urgensi>"},
			{map[string]any{"name": uniq("P "), "rank": 8, "responseMinutes": 1, "resolveMinutes": 2, "escalate2Minutes": 30}, "escalate2Minutes", "eskalasi 1 lebih dulu"},
			{map[string]any{"name": uniq("P "), "rank": 8, "responseMinutes": 1, "resolveMinutes": 2, "escalate1Minutes": 30, "escalate2Minutes": 30}, "escalate2Minutes", "sesudah eskalasi 1"},
			{map[string]any{"name": uniq("P "), "rank": 8, "responseMinutes": 1, "resolveMinutes": 2, "warnPercent": 99}, "warnPercent", "50 sampai 95"},
			{map[string]any{"name": uniq("P "), "rank": 8}, "responseMinutes", "wajib"},
		}
		for _, c := range cases {
			if x := call(t, "POST", tkpBase, c.body); want(t, x, 422) && !strings.Contains(x.problem(c.field), c.text) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
		cat := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Berprioritas "), "priorityCode": strings.ToLower(p.str("code"))}), 201)
		if cat.str("priorityCode") != p.str("code") {
			t.Errorf("stored spelling: %s", cat.Raw)
		}
		if d := call(t, "DELETE", tkpBase+"/"+p.str("code"), nil); want(t, d, 409) && !strings.Contains(d.str("message"), "prioritas bawaan") {
			t.Errorf("delete a priority in use: %s", d.Raw)
		}
		must(t, call(t, "DELETE", tkcBase+"/"+cat.str("code"), nil), 204)
		must(t, call(t, "DELETE", tkpBase+"/"+p.str("code"), nil), 204)
	})

	t.Run("TKS04 teams (T18): a category at a location has one team, a category one central team; coordinators are members; usage blocks deletes", func(t *testing.T) {
		cat := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Listrik ")}), 201).str("code")
		loc := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "remote"}), 201).str("code")
		emp, emp2 := newEmployee(t), newEmployee(t)
		team := must(t, call(t, "POST", tktBase, map[string]any{"name": uniq("Tim Listrik "), "categoryCodes": []string{strings.ToLower(cat)},
			"workLocationCodes": []string{strings.ToLower(loc)}, "memberCodes": []string{emp, emp2}, "coordinatorCodes": []string{strings.ToLower(emp)}}), 201)
		if c := team.Obj["categoryCodes"].([]any); len(c) != 1 || c[0] != cat || team.Obj["coordinatorCodes"].([]any)[0] != emp {
			t.Fatalf("stored spelling: %s", team.Raw)
		}
		central := must(t, call(t, "POST", tktBase, map[string]any{"name": uniq("Pusat Listrik "), "categoryCodes": []string{cat}, "central": true}), 201)
		cases := []struct {
			body  map[string]any
			field string
			text  string
		}{
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}, "workLocationCodes": []string{loc}}, "workLocationCodes", "sudah ditangani tim"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}, "central": true}, "categoryCodes", "sudah punya tim pusat"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}, "central": true, "workLocationCodes": []string{loc}}, "workLocationCodes", "kosongkan lokasi"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}}, "workLocationCodes", "jadikan tim pusat"},
			{map[string]any{"name": uniq("T "), "workLocationCodes": []string{loc}}, "categoryCodes", "Pilih kategori"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}, "central": true, "memberCodes": []string{emp}, "coordinatorCodes": []string{emp2}}, "coordinatorCodes", "harus anggota"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{"MKI-NOPE"}, "central": true}, "categoryCodes", "tidak ditemukan"},
			{map[string]any{"name": uniq("T "), "categoryCodes": []string{cat}, "workLocationCodes": []string{loc}, "unitCode": "MUO-NOPE"}, "unitCode", "tidak ditemukan"},
		}
		for _, c := range cases {
			if x := call(t, "POST", tktBase, c.body); want(t, x, 422) && !strings.Contains(x.problem(c.field), c.text) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
		// An inactive team does not hold its places.
		must(t, call(t, "PUT", tktBase+"/"+central.str("code"), map[string]any{"active": false}), 200)
		must(t, call(t, "POST", tktBase, map[string]any{"name": uniq("Pusat Baru "), "categoryCodes": []string{cat}, "central": true}), 201)
		if d := call(t, "DELETE", wlBase+"/"+loc, nil); want(t, d, 409) && !strings.Contains(d.str("message"), "tim penanganan tiket") {
			t.Errorf("delete a location in use: %s", d.Raw)
		}
		if d := call(t, "DELETE", tkcBase+"/"+cat, nil); want(t, d, 409) && !strings.Contains(d.str("message"), "tim penanganan tiket") {
			t.Errorf("delete a category in use: %s", d.Raw)
		}
		if d := call(t, "DELETE", emBase+"/"+emp2, nil); d.Status != 409 || !strings.Contains(d.str("message"), "tim penanganan tiket") {
			t.Errorf("delete a member: %d %s", d.Status, trunc(d.Raw))
		}
	})

	t.Run("TKS05 reads for every signed-in user: categories under their parent, active teams with members (id, coordinator), priorities by rank", func(t *testing.T) {
		top := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Baca "), "sortOrder": 9000}), 201)
		sub := must(t, call(t, "POST", tkcBase, map[string]any{"name": uniq("Anak "), "parentCode": top.str("code")}), 201)
		as := []string{"X-Act-As", "11111111-1111-7111-8111-111111111111|pembaca|ess.leave=read"}
		cats := call(t, "GET", "/pm/ticket-categories", nil, as...)
		if !want(t, cats, 200) {
			return
		}
		at := map[string]int{}
		for i, x := range cats.List {
			at[x["code"].(string)] = i
		}
		if at[sub.str("code")] != at[top.str("code")]+1 {
			t.Errorf("a subcategory follows its parent: %d %d", at[top.str("code")], at[sub.str("code")])
		}
		must(t, call(t, "PUT", tkcBase+"/"+top.str("code"), map[string]any{"active": false}), 200)
		for _, x := range must(t, call(t, "GET", "/pm/ticket-categories", nil, as...), 200).List {
			if x["code"] == sub.str("code") {
				t.Errorf("a subcategory of an inactive category is left out")
			}
		}
		emp := newEmployee(t)
		loc := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "remote"}), 201).str("code")
		team := must(t, call(t, "POST", tktBase, map[string]any{"name": uniq("Tim Baca "), "categoryCodes": []string{sub.str("code")}, "workLocationCodes": []string{loc},
			"memberCodes": []string{emp}, "coordinatorCodes": []string{emp}}), 201)
		var found map[string]any
		for _, x := range must(t, call(t, "GET", "/pm/ticket-teams", nil, as...), 200).List {
			if x["code"] == team.str("code") {
				found = x
			}
		}
		if found == nil {
			t.Fatalf("team not read")
		}
		m := found["members"].([]any)
		if len(m) != 1 || m[0].(map[string]any)["code"] != emp || m[0].(map[string]any)["coordinator"] != true || m[0].(map[string]any)["id"] == "" {
			t.Errorf("members: %v", found)
		}
		pr := must(t, call(t, "GET", "/pm/ticket-priorities", nil, as...), 200).List
		if len(pr) < 4 || pr[0]["rank"] != float64(1) || pr[1]["rank"] != float64(2) {
			t.Errorf("priorities by rank: %v", pr)
		}
		if l := must(t, call(t, "GET", "/pm/ticket-resolutions", nil, as...), 200).List; len(l) < 6 {
			t.Errorf("resolutions: %v", l)
		}
	})

	t.Run("TKS06 Excel templates, the parameters of the module, the reporter's form", func(t *testing.T) {
		for _, b := range []string{tkcBase, tkpBase, tktBase, tkrBase} {
			r := call(t, "GET", b+"/template.xlsx", nil)
			if r.Status != 200 || len(r.Raw) < 1000 {
				t.Errorf("%s template: %d", b, r.Status)
			}
		}
		if x := call(t, "POST", sysParamBase, map[string]any{"name": "Tutup otomatis", "key": "TICKET_AUTO_CLOSE_DAYS", "value": "0", "module": "ticket-support"}); want(t, x, 422) && x.problem("value") == "" {
			t.Errorf("bad value: %s", x.Raw)
		}
		p := must(t, call(t, "POST", sysParamBase, map[string]any{"name": "Tutup otomatis", "key": "TICKET_AUTO_CLOSE_DAYS", "value": "4", "module": "ticket-support"}), 201)
		if x := must(t, call(t, "GET", "/pm/parameters/TICKET_AUTO_CLOSE_DAYS", nil), 200); x.str("value") != "4" {
			t.Errorf("read: %s", x.Raw)
		}
		must(t, call(t, "DELETE", sysParamBase+"/"+p.str("code"), nil), 204)
		f := must(t, call(t, "GET", fsBase+"/ticket.create", nil), 200)
		if f.str("key") != "ticket.create" || len(f.Obj["fields"].([]any)) != 10 {
			t.Errorf("form: %s", trunc(f.Raw))
		}
	})
}
