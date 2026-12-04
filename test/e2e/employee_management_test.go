//go:build e2e

// Employee Management, stage 0 (Portal Master side): Jenis Hubungan Kerja (categories), Lokasi Kerja, Alasan
// Perubahan, the new Karyawan fields (preferred name, work location, lifecycle state, end date) and the Karyawan lock
// while a company keeps its employees in Employee Management (System Parameter EMPLOYEE_SOURCE = EM).
package e2e

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	wlBase = "/pm/masters/work-locations"
	crBase = "/pm/masters/change-reasons"
	// tenantEM is a company of its own for the lock cases (they switch EMPLOYEE_SOURCE for the whole company).
	tenantEM = "00000000-0000-7000-8000-0000000000c3"
)

var (
	emSeq      atomic.Int64
	emCityOnce sync.Once
	emCityCode string
)

// emCity is one city for every case of this file (the suite's test countries are few: 26 ISO codes).
func emCity(t testing.TB) string {
	t.Helper()
	emCityOnce.Do(func() { emCityCode = testCity(t) })
	return emCityCode
}

// asEM is the Employee Management service's token (default-user mode stand-in).
var asEM = []string{"X-Act-Service", "em"}

func wlName() string { return fmt.Sprintf("Lokasi Uji %d", emSeq.Add(1)) }

func TestEmployeeManagementPositive(t *testing.T) {
	city := emCity(t)

	t.Run("EMP01 Jenis Hubungan Kerja: category, permanent follows it; contract needs an end date by default; old clients' permanent still works", func(t *testing.T) {
		c := must(t, call(t, "POST", esBase, map[string]any{"name": "PKWT uji", "category": "contract", "contractMonths": 12}), 201)
		if c.str("category") != "contract" || c.Obj["permanent"] != false || c.Obj["requiresEndDate"] != true {
			t.Errorf("contract: %s", c.Raw)
		}
		p := must(t, call(t, "POST", esBase, map[string]any{"name": "PKWTT uji", "category": "permanent"}), 201)
		if p.Obj["permanent"] != true || p.Obj["requiresEndDate"] != false {
			t.Errorf("permanent: %s", p.Raw)
		}
		old := must(t, call(t, "POST", esBase, map[string]any{"name": "Lama", "permanent": true}), 201)
		if old.str("category") != "permanent" {
			t.Errorf("legacy: %s", old.Raw)
		}
		u := call(t, "PUT", esBase+"/"+c.str("code"), map[string]any{"category": "daily", "contractMonths": 0, "requiresEndDate": false})
		if want(t, u, 200) && (u.str("category") != "daily" || u.Obj["permanent"] != false) {
			t.Errorf("update: %s", u.Raw)
		}
	})

	t.Run("EMP02 Lokasi Kerja: generated code, city, unit, buildings in order; a remote location needs no city", func(t *testing.T) {
		b1 := testBuilding(t, map[string]any{"cityCode": city}).str("code")
		b2 := testBuilding(t, map[string]any{"cityCode": city}).str("code")
		o := newOrg(t)
		l := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "head_office", "cityCode": strings.ToLower(city), "unitCode": o.b.u,
			"address": "Jl. Sudirman 1", "buildingCodes": []string{b2, b1}}), 201)
		if !genCodeOf("MLP").MatchString(l.str("code")) || l.str("kind") != "head_office" || l.str("cityCode") != city || l.str("unitCode") != o.b.u ||
			fmt.Sprint(l.Obj["buildingCodes"]) != fmt.Sprintf("[%s %s]", b2, b1) {
			t.Errorf("got %s", l.Raw)
		}
		u := call(t, "PUT", wlBase+"/"+l.str("code"), map[string]any{"buildingCodes": []string{b1}, "version": 1})
		if want(t, u, 200) && fmt.Sprint(u.Obj["buildingCodes"]) != fmt.Sprintf("[%s]", b1) {
			t.Errorf("update: %s", u.Raw)
		}
		// b2 is free again: another location may take it.
		must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city, "buildingCodes": []string{b2}}), 201)
		r := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "kind": "remote"}), 201)
		if r.Obj["cityCode"] != nil {
			t.Errorf("remote: %s", r.Raw)
		}
	})

	t.Run("EMP03 Alasan Perubahan: the company starts with the standard reasons; voluntary only on exit reasons", func(t *testing.T) {
		list := must(t, call(t, "GET", crBase, nil), 200)
		byEvent := map[string]int{}
		for _, x := range list.List {
			byEvent[x["event"].(string)]++
		}
		if byEvent["assignment"] < 6 || byEvent["status"] < 3 || byEvent["exit"] < 5 || byEvent["correction"] < 1 {
			t.Errorf("seeded: %v", byEvent)
		}
		e := must(t, call(t, "POST", crBase, map[string]any{"name": "Pindah ke anak perusahaan", "event": "exit", "voluntary": true, "requiresDocument": true}), 201)
		if !genCodeOf("MAL").MatchString(e.str("code")) || e.Obj["voluntary"] != true || e.Obj["requiresDocument"] != true {
			t.Errorf("exit: %s", e.Raw)
		}
		a := must(t, call(t, "POST", crBase, map[string]any{"name": "Pindah ke anak perusahaan", "event": "assignment", "voluntary": true}), 201)
		if a.Obj["voluntary"] != nil {
			t.Errorf("assignment keeps no voluntary: %s", a.Raw)
		}
	})

	t.Run("EMP04 Karyawan: preferred name and work location; the lifecycle state follows Status aktif; a state sent by a page is ignored", func(t *testing.T) {
		loc := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city}), 201).str("code")
		st := newStatus(t)
		e := must(t, call(t, "POST", emBase, map[string]any{"name": "Siti Rahmawati", "preferredName": " Siti ", "nik": nextNik(), "employmentStatusCode": st,
			"workLocationCode": loc, "lifecycleState": "candidate", "endDate": "2030-01-01"}), 201)
		if e.str("preferredName") != "Siti" || e.str("workLocationCode") != loc || e.str("workLocationName") == "" || e.str("lifecycleState") != "active" ||
			e.Obj["endDate"] != nil {
			t.Errorf("create: %s", e.Raw)
		}
		off := call(t, "PUT", emBase+"/"+e.str("code"), map[string]any{"active": false})
		if want(t, off, 200) && off.str("lifecycleState") != "left" {
			t.Errorf("inactive: %s", off.Raw)
		}
		on := call(t, "PUT", emBase+"/"+e.str("code"), map[string]any{"active": true})
		if want(t, on, 200) && on.str("lifecycleState") != "active" {
			t.Errorf("active again: %s", on.Raw)
		}
		if d := call(t, "DELETE", wlBase+"/"+loc, nil); !want(t, d, 409) || !strings.Contains(d.str("message"), "1 karyawan") {
			t.Errorf("location in use: %s", d.Raw)
		}
	})

	t.Run("EMP05 the Employee Management service sets the state and the end date; Status aktif follows the state", func(t *testing.T) {
		st := newStatus(t)
		c := must(t, call(t, "POST", emBase, map[string]any{"name": "Calon Uji", "nik": nextNik(), "employmentStatusCode": st, "joinDate": "2027-01-04",
			"lifecycleState": "candidate"}, asEM...), 201)
		if c.str("lifecycleState") != "candidate" || c.Obj["active"] != false {
			t.Errorf("candidate: %s", c.Raw)
		}
		a := call(t, "PUT", emBase+"/"+c.str("code"), map[string]any{"lifecycleState": "active"}, asEM...)
		if want(t, a, 200) && (a.str("lifecycleState") != "active" || a.Obj["active"] != true) {
			t.Errorf("active: %s", a.Raw)
		}
		l := call(t, "PUT", emBase+"/"+c.str("code"), map[string]any{"lifecycleState": "leaving", "endDate": "2027-06-30"}, asEM...)
		if want(t, l, 200) && (l.str("lifecycleState") != "leaving" || l.Obj["active"] != true || l.str("endDate") != "2027-06-30") {
			t.Errorf("leaving: %s", l.Raw)
		}
		// A page's change keeps the state "leaving" while active, and the end date.
		p := call(t, "PUT", emBase+"/"+c.str("code"), map[string]any{"preferredName": "Calon"})
		if want(t, p, 200) && (p.str("lifecycleState") != "leaving" || p.str("endDate") != "2027-06-30") {
			t.Errorf("page change: %s", p.Raw)
		}
		g := call(t, "PUT", emBase+"/"+c.str("code"), map[string]any{"lifecycleState": "left"}, asEM...)
		if want(t, g, 200) && (g.str("lifecycleState") != "left" || g.Obj["active"] != false) {
			t.Errorf("left: %s", g.Raw)
		}
	})

	t.Run("EMP06 EMPLOYEE_SOURCE = EM: only the Employee Management service changes Karyawan; reading stays open; PM again unlocks", func(t *testing.T) {
		in := func(h ...string) []string { return append(as(tenantEM), h...) }
		st := must(t, call(t, "POST", esBase, map[string]any{"name": "Tetap", "category": "permanent"}, in()...), 201).str("code")
		e := must(t, call(t, "POST", emBase, map[string]any{"name": "Sebelum Kunci", "nik": nextNik(), "employmentStatusCode": st}, in()...), 201).str("code")
		p := must(t, call(t, "POST", sysParamBase, map[string]any{"name": "Sumber karyawan", "key": "EMPLOYEE_SOURCE", "value": "EM", "module": "hr"}, in()...), 201).str("code")
		for _, r := range []resp{
			call(t, "POST", emBase, map[string]any{"name": "Baru", "nik": nextNik(), "employmentStatusCode": st}, in()...),
			call(t, "PUT", emBase+"/"+e, map[string]any{"name": "Diubah"}, in()...),
			call(t, "DELETE", emBase+"/"+e, nil, in()...),
		} {
			if r.Status != 403 || r.str("code") != "EMPLOYEE_MANAGED_BY_EM" {
				t.Errorf("locked: %d %s", r.Status, trunc(r.Raw))
			}
		}
		want(t, call(t, "GET", emBase+"/"+e, nil, in()...), 200)
		if r := call(t, "PUT", emBase+"/"+e, map[string]any{"name": "Oleh EM"}, in(asEM...)...); want(t, r, 200) && r.str("name") != "Oleh EM" {
			t.Errorf("service: %s", r.Raw)
		}
		must(t, call(t, "PUT", sysParamBase+"/"+p, map[string]any{"value": "PM"}, in()...), 200)
		want(t, call(t, "PUT", emBase+"/"+e, map[string]any{"name": "Terbuka lagi"}, in()...), 200)
		// Another company is never locked by this one's parameter.
		want(t, call(t, "POST", emBase, map[string]any{"name": "Perusahaan lain", "nik": nextNik(), "employmentStatusCode": newStatus(t)}), 201)
	})

	t.Run("EMP07 Pengaturan Persetujuan lists the four Employee Management documents, approval by default", func(t *testing.T) {
		r := must(t, call(t, "GET", asBase, nil), 200)
		found := map[string]string{}
		for _, d := range r.Obj["docs"].([]any) {
			m := d.(map[string]any)
			if strings.HasPrefix(m["key"].(string), "em.") {
				found[m["key"].(string)] = m["mode"].(string)
			}
		}
		for _, k := range []string{"em.registration", "em.assignment", "em.status", "em.exit"} {
			if found[k] != "approval" {
				t.Errorf("%s: %v", k, found)
			}
		}
	})

	t.Run("EMP08 Excel templates of Lokasi Kerja and Alasan Perubahan", func(t *testing.T) {
		for _, b := range []string{wlBase, crBase} {
			if r := call(t, "GET", b+"/template.xlsx", nil); r.Status != 200 || !strings.Contains(r.Header.Get("Content-Type"), "spreadsheet") {
				t.Errorf("%s: %d", b, r.Status)
			}
		}
	})
}

func TestEmployeeManagementNegative(t *testing.T) {
	city := emCity(t)
	st := newStatus(t)
	cases := []struct {
		id, path string
		body     map[string]any
		field    string
		msg      string
	}{
		{"EMN01", esBase, map[string]any{"name": "x", "category": "tetap"}, "category", "Kategori harus salah satu dari: permanent, contract, daily, intern, outsourced."},
		{"EMN02", esBase, map[string]any{"name": "x", "category": "permanent", "requiresEndDate": true}, "requiresEndDate", "Hubungan kerja Tetap (PKWTT) tidak punya tanggal akhir."},
		{"EMN03", wlBase, map[string]any{"name": "x"}, "cityCode", "Pilih kota lokasi kerja (kosong hanya untuk kerja jarak jauh)."},
		{"EMN04", wlBase, map[string]any{"name": "x", "cityCode": city, "kind": "kebun"}, "kind", "Jenis lokasi harus salah satu dari: head_office, office, site, plant, warehouse, remote, other."},
		{"EMN05", wlBase, map[string]any{"name": "x", "cityCode": city, "buildingCodes": []string{"NOPE"}}, "buildingCodes", `Gedung "NOPE" tidak ditemukan.`},
		{"EMN06", crBase, map[string]any{"name": "x"}, "event", "Pilih jenis kejadian."},
		{"EMN07", emBase, map[string]any{"name": "x", "nik": nextNik(), "employmentStatusCode": st, "workLocationCode": "NOPE"}, "workLocationCode", `Lokasi kerja "NOPE" tidak ditemukan.`},
		{"EMN08", emBase, map[string]any{"name": "x", "nik": nextNik(), "employmentStatusCode": st, "preferredName": strings.Repeat("a", 61)}, "preferredName", "Nama panggilan paling banyak 60 karakter."},
		{"EMN09", sysParamBase, map[string]any{"name": "x", "key": "EMPLOYEE_SOURCE", "value": "HRIS"}, "value", "Nilai: PM (Karyawan diubah di Portal Master) atau EM (hanya lewat Employee Management)."},
		{"EMN10", sysParamBase, map[string]any{"name": "x", "key": "EM_RETRO_DAYS", "value": "400"}, "value", "Jumlah hari 0–365."},
		{"EMN10b", sysParamBase, map[string]any{"name": "x", "key": "EM_PRIVATE_RETENTION_YEARS", "value": "tiga"}, "value", "Jumlah tahun 0–100 (0: tidak dihapus otomatis)."},
	}
	for _, c := range cases {
		t.Run(c.id+" "+c.field, func(t *testing.T) {
			r := call(t, "POST", c.path, c.body)
			if want(t, r, 422) && r.problem(c.field) != c.msg {
				t.Errorf("%s: got %q, want %q (%s)", c.field, r.problem(c.field), c.msg, trunc(r.Raw))
			}
		})
	}

	t.Run("EMN11 a building is in one location only; the same building twice is kept once; name unique", func(t *testing.T) {
		b := testBuilding(t, map[string]any{"cityCode": city})
		first := must(t, call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city, "buildingCodes": []string{b.str("code")}}), 201)
		if r := call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city, "buildingCodes": []string{b.str("code")}}); want(t, r, 422) &&
			r.problem("buildingCodes") != fmt.Sprintf("Gedung %s sudah termasuk lokasi kerja %s; lepaskan dari sana lebih dulu.", b.str("name"), first.str("name")) {
			t.Errorf("taken: %s", r.Raw)
		}
		b2 := testBuilding(t, map[string]any{"cityCode": city}).str("code")
		// The same building twice (any case) is kept once.
		if r := call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city, "buildingCodes": []string{b2, strings.ToLower(b2)}}); want(t, r, 201) &&
			fmt.Sprint(r.Obj["buildingCodes"]) != fmt.Sprintf("[%s]", b2) {
			t.Errorf("twice: %s", r.Raw)
		}
		if r := call(t, "POST", wlBase, map[string]any{"name": strings.ToUpper(first.str("name")), "cityCode": city}); want(t, r, 422) &&
			r.problem("name") != fmt.Sprintf("Lokasi kerja %s sudah ada.", strings.ToUpper(first.str("name"))) {
			t.Errorf("name: %s", r.Raw)
		}
		if d := call(t, "DELETE", bldBase+"/"+b.str("code"), nil); !want(t, d, 409) || !strings.Contains(d.str("message"), "1 lokasi kerja") {
			t.Errorf("building in use: %s", d.Raw)
		}
	})

	t.Run("EMN12 a reason's event never changes; one name per event", func(t *testing.T) {
		r := must(t, call(t, "POST", crBase, map[string]any{"name": "Alasan Uji", "event": "assignment"}), 201)
		if u := call(t, "PUT", crBase+"/"+r.str("code"), map[string]any{"event": "exit"}); want(t, u, 422) &&
			u.problem("event") != "Jenis kejadian tidak dapat diubah; buat alasan baru untuk kejadian lain." {
			t.Errorf("event: %s", u.Raw)
		}
		if d := call(t, "POST", crBase, map[string]any{"name": "alasan uji", "event": "assignment"}); want(t, d, 422) &&
			d.problem("name") != fmt.Sprintf("Alasan alasan uji untuk Perubahan penugasan sudah ada (%s).", r.str("code")) {
			t.Errorf("name: %s", d.Raw)
		}
	})

	t.Run("EMN13 the service: a new employee needs a state; the end date not before the join date", func(t *testing.T) {
		if r := call(t, "POST", emBase, map[string]any{"name": "x", "nik": nextNik(), "employmentStatusCode": st}, asEM...); want(t, r, 422) &&
			r.problem("lifecycleState") != "Pilih status siklus karyawan." {
			t.Errorf("state: %s", r.Raw)
		}
		if r := call(t, "POST", emBase, map[string]any{"name": "x", "nik": nextNik(), "employmentStatusCode": st, "lifecycleState": "left", "joinDate": "2026-05-01",
			"endDate": "2026-04-30"}, asEM...); want(t, r, 422) && r.problem("endDate") != "Tanggal keluar tidak boleh sebelum tanggal masuk." {
			t.Errorf("end date: %s", r.Raw)
		}
		if r := call(t, "POST", emBase, map[string]any{"name": "x", "nik": nextNik(), "employmentStatusCode": st, "lifecycleState": "pensiun"}, asEM...); want(t, r, 422) &&
			!strings.Contains(r.problem("lifecycleState"), "candidate, active, leaving, left") {
			t.Errorf("unknown state: %s", r.Raw)
		}
	})

	t.Run("EMN14 odd codes 404, bad bodies 400", func(t *testing.T) {
		for _, b := range []string{wlBase, crBase} {
			if r := call(t, "GET", b+"/%00", nil); r.Status != 404 {
				t.Errorf("%s: %d", b, r.Status)
			}
			if r := call(t, "POST", b, "["); r.Status != 400 {
				t.Errorf("%s: %d", b, r.Status)
			}
		}
	})
}

func TestEmployeeManagementStress(t *testing.T) {
	t.Run("EMS01 30 locations race for one building: exactly one gets it, none fails with 500", func(t *testing.T) {
		city := emCity(t)
		b := testBuilding(t, map[string]any{"cityCode": city}).str("code")
		var mu sync.Mutex
		st := map[int]int{}
		parallel(30, 30, func(i int) {
			r := call(t, "POST", wlBase, map[string]any{"name": wlName(), "cityCode": city, "buildingCodes": []string{b}})
			mu.Lock()
			st[r.Status]++
			mu.Unlock()
		})
		var n int
		db.QueryRow(t.Context(), `SELECT count(*) FROM pm.work_location_building lb JOIN pm.building x ON x.id = lb.building_id WHERE x.code = $1`, b).Scan(&n)
		if n != 1 || st[500] > 0 || st[201] != 1 {
			t.Errorf("rows %d, statuses %v", n, st)
		}
	})

	t.Run("EMS02 the service and pages change one employee at once: the state and Status aktif never disagree", func(t *testing.T) {
		st := newStatus(t)
		e := must(t, call(t, "POST", emBase, map[string]any{"name": "Rebutan", "nik": nextNik(), "employmentStatusCode": st}), 201).str("code")
		var mu sync.Mutex
		codes := map[int]int{}
		parallel(60, 20, func(i int) {
			var r resp
			switch i % 3 {
			case 0:
				r = call(t, "PUT", emBase+"/"+e, map[string]any{"lifecycleState": []string{"candidate", "active", "leaving", "left"}[i%4]}, asEM...)
			case 1:
				r = call(t, "PUT", emBase+"/"+e, map[string]any{"active": i%2 == 0})
			default:
				r = call(t, "PUT", emBase+"/"+e, map[string]any{"preferredName": fmt.Sprint("P", i)})
			}
			mu.Lock()
			codes[r.Status]++
			mu.Unlock()
		})
		if codes[500] > 0 {
			t.Errorf("statuses %v", codes)
		}
		var bad int
		db.QueryRow(t.Context(), `SELECT count(*) FROM pm.employee WHERE is_active <> (lifecycle_state IN ('active', 'leaving'))`).Scan(&bad)
		if bad > 0 {
			t.Errorf("%d employees with state and Status aktif apart", bad)
		}
	})
}
