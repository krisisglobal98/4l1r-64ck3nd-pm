//go:build e2e

// Absensi, Tahap 0 (Portal Master side): Shift Kerja with its rules, Pola Jadwal, Kode Kehadiran, Jenis Cuti dan Izin, and
// what the attendance service reads at GET /pm/work-shifts, /pm/work-patterns, /pm/attendance-codes, /pm/leave-types and
// /pm/overtime-rules (Aturan Lembur, Tahap 4) and /pm/attendance-locations (Lokasi Absen, Tahap 6).
package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const (
	mjwBase = "/pm/masters/work-patterns"
	mkhBase = "/pm/masters/attendance-codes"
	mjcBase = "/pm/masters/leave-types"
	mlbBase = "/pm/masters/overtime-rules"
	mlnBase = "/pm/masters/attendance-locations"
)

type tier = map[string]any

// tiersOf writes multipliers short: 1, 1.5, 0, 2 is up to hour 1 × 1.5, then × 2.
func tiersOf(pairs ...any) []any {
	out := []any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		x := tier{"factor": pairs[i+1], "upTo": pairs[i]}
		if pairs[i] == 0 {
			x["upTo"] = nil
		}
		out = append(out, x)
	}
	return out
}

func TestAttendanceMasters(t *testing.T) {
	shift := func(t *testing.T, start, end string) string {
		t.Helper()
		return must(t, call(t, "POST", wsBase, map[string]any{"name": uniq("Shift "), "start": start, "end": end, "night": end <= start}), 201).str("code")
	}
	symbols := func(t *testing.T) map[string]map[string]any {
		t.Helper()
		out := map[string]map[string]any{}
		for _, x := range must(t, call(t, "GET", mkhBase, nil), 200).List {
			out[x["symbol"].(string)] = x
		}
		return out
	}
	// refuse sends each body and wants its problem on the named field.
	type bad struct {
		body        map[string]any
		field, text string
	}
	refuse := func(t *testing.T, base string, cases []bad) {
		t.Helper()
		for _, c := range cases {
			if x := call(t, "POST", base, c.body); want(t, x, 422) && (x.problem(c.field) == "" || !strings.Contains(x.problem(c.field), c.text)) {
				t.Errorf("%v → %s: %s", c.body, c.field, x.Raw)
			}
		}
	}

	t.Run("AB01 a company starts with a code for every daily result and the leave types of the law", func(t *testing.T) {
		c := must(t, call(t, "GET", mkhBase, nil), 200)
		if len(c.List) < 11 || c.List[0]["symbol"] != "H" || !genCodeOf("MKH").MatchString(c.List[0]["code"].(string)) {
			t.Fatalf("codes: %s", trunc(c.Raw))
		}
		seen := map[string]bool{}
		for _, x := range c.List {
			seen[x["category"].(string)] = true
		}
		if len(seen) != 10 {
			t.Errorf("categories %v", seen)
		}
		by := symbols(t)
		if m := by["M"]; m["category"] != "absent" || m["cutsWage"] != true || m["paid"] != false {
			t.Errorf("mangkir: %v", m)
		}
		if u := by["TK"]; u["category"] != "unexplained" || u["cutsWage"] != false {
			t.Errorf("tanpa keterangan: %v", u)
		}
		l := byName(must(t, call(t, "GET", mjcBase, nil), 200).List)
		if x := l["Cuti Tahunan"]; x == nil || x["quotaKind"] != "yearly" || x["quota"] != 12.0 || x["prorate"] != true || x["debtMax"] != 0.0 ||
			x["attendanceCode"] != by["C"]["code"] || !genCodeOf("MJC").MatchString(x["code"].(string)) || fmt.Sprint(x["approvalSteps"]) != "[supervisor]" {
			t.Errorf("tahunan: %v", x)
		}
		if x := l["Cuti Melahirkan"]; x == nil || x["quota"] != 3.0 || x["quotaUnit"] != "month" || x["dayCount"] != "calendar" || x["gender"] != "female" || x["medical"] != true {
			t.Errorf("melahirkan: %v", x)
		}
	})

	t.Run("AB02 a shift: breaks, tolerance and windows have defaults, are kept, and never let one punch count on two days", func(t *testing.T) {
		x := must(t, call(t, "POST", wsBase, map[string]any{"name": uniq("Kantor "), "start": "08:00", "end": "17:00"}), 201)
		if x.Obj["breakStart"] != nil || x.Obj["breakMinutes"] != 0.0 || x.Obj["lateTolerance"] != 0.0 || x.Obj["windowBefore"] != 180.0 || x.Obj["windowAfter"] != 360.0 {
			t.Errorf("defaults: %s", x.Raw)
		}
		path := wsBase + "/" + x.str("code")
		must(t, call(t, "PUT", path, map[string]any{"breakStart": "12:00", "breakMinutes": 60, "lateTolerance": 10}), 200)
		// A change of something else keeps them.
		must(t, call(t, "PUT", path, map[string]any{"description": "Jam kantor"}), 200)
		if g := must(t, call(t, "GET", path, nil), 200); g.str("breakStart") != "12:00" || g.Obj["breakMinutes"] != 60.0 || g.Obj["lateTolerance"] != 10.0 {
			t.Errorf("kept: %s", g.Raw)
		}
		day := func(more ...any) map[string]any {
			m := map[string]any{"name": uniq("S "), "start": "08:00", "end": "17:00"}
			for i := 0; i+1 < len(more); i += 2 {
				m[more[i].(string)] = more[i+1]
			}
			return m
		}
		refuse(t, wsBase, []bad{
			{day("breakStart", "07:00", "breakMinutes", 30), "breakStart", "di dalam jam shift"},
			{day("breakStart", "12:00"), "breakMinutes", "Isi lama istirahat"},
			{day("breakStart", "siang", "breakMinutes", 30), "breakStart", "HH:MM"},
			{day("breakMinutes", 481), "breakMinutes", "paling besar"},
			{day("lateTolerance", -1), "lateTolerance", ""},
			{day("windowBefore", 500, "windowAfter", 500), "windowAfter", "24 jam"},
		})
		long := must(t, call(t, "POST", wsBase, map[string]any{"name": uniq("Jaga 24 jam "), "start": "08:00", "end": "08:00", "night": true}), 201)
		if long.Obj["windowBefore"] != 0.0 || long.Obj["windowAfter"] != 0.0 {
			t.Errorf("24 hours: %s", long.Raw)
		}
	})

	t.Run("AB03 a pattern: whole weeks from Monday or any length from its date, days off, live shifts; the shift stays while used", func(t *testing.T) {
		a, b := shift(t, "07:00", "15:00"), shift(t, "23:00", "07:00")
		cycle := func(codes ...any) []any {
			out := []any{}
			for _, c := range codes {
				out = append(out, map[string]any{"shiftCode": c})
			}
			return out
		}
		week := cycle(strings.ToLower(a), a, a, a, a, nil, nil)
		x := must(t, call(t, "POST", mjwBase, map[string]any{"name": uniq("Kantor "), "days": week}), 201)
		d := objs(x.Obj["days"])
		if x.str("anchor") != "monday" || x.Obj["followHoliday"] != true || len(d) != 7 || d[0]["shiftCode"] != a || d[6]["shiftCode"] != nil || !genCodeOf("MJW").MatchString(x.str("code")) {
			t.Fatalf("week: %s", x.Raw)
		}
		must(t, call(t, "POST", mjwBase, map[string]any{"name": uniq("Rotasi "), "anchor": "start", "followHoliday": false, "days": cycle(a, a, b, b, nil)}), 201)
		many := []any{}
		for range 63 {
			many = append(many, a)
		}
		refuse(t, mjwBase, []bad{
			{map[string]any{"name": uniq("P ")}, "days", "minimal satu hari kerja"},
			{map[string]any{"name": uniq("P "), "days": cycle(nil, nil, nil, nil, nil, nil, nil)}, "days", "minimal satu hari kerja"},
			{map[string]any{"name": uniq("P "), "days": cycle(a, a, nil)}, "days", "sekarang 3 hari"},
			{map[string]any{"name": uniq("P "), "anchor": "start", "days": cycle(many...)}, "days", "62"},
			{map[string]any{"name": uniq("P "), "anchor": "start", "days": cycle(a, "MSF999")}, "days.1.shiftCode", "tidak ditemukan"},
			{map[string]any{"name": strings.ToUpper(x.str("name")), "days": week}, "name", "sudah ada"},
		})
		if r := call(t, "DELETE", wsBase+"/"+b, nil); want(t, r, 409) && !strings.Contains(r.str("message"), "1 pola jadwal") {
			t.Errorf("shift in use: %s", r.Raw)
		}
		// An inactive shift stays where it already is and is not chosen anew.
		must(t, call(t, "PUT", wsBase+"/"+a, map[string]any{"active": false}), 200)
		must(t, call(t, "PUT", mjwBase+"/"+x.str("code"), map[string]any{"description": "tetap"}), 200)
		refuse(t, mjwBase, []bad{{map[string]any{"name": uniq("P "), "days": week}, "days.0.shiftCode", "nonaktif"}})
	})

	t.Run("AB04 a code: one symbol per company, paid never cuts the wage; it stays while a leave type counts as it", func(t *testing.T) {
		x := must(t, call(t, "POST", mkhBase, map[string]any{"name": uniq("Cuti Khusus "), "symbol": "ck", "category": "leave", "paid": true}), 201)
		if x.str("symbol") != "CK" || x.str("color") != "gray" {
			t.Errorf("stored: %s", x.Raw)
		}
		refuse(t, mkhBase, []bad{
			{map[string]any{"name": uniq("K "), "symbol": "Ck", "category": "leave"}, "symbol", "sudah dipakai"},
			{map[string]any{"name": uniq("K "), "symbol": "C K", "category": "leave"}, "symbol", "tanpa spasi"},
			{map[string]any{"name": uniq("K "), "symbol": "Z1", "category": "bolos"}, "category", ""},
			{map[string]any{"name": uniq("K "), "symbol": "Z1", "category": "leave", "paid": true, "cutsWage": true}, "cutsWage", "pilih salah satu"},
		})
		l := must(t, call(t, "POST", mjcBase, map[string]any{"name": uniq("Cuti Khusus "), "category": "long", "attendanceCode": strings.ToLower(x.str("code"))}), 201)
		if l.str("attendanceCode") != x.str("code") {
			t.Errorf("leave: %s", l.Raw)
		}
		if r := call(t, "PUT", mkhBase+"/"+x.str("code"), map[string]any{"category": "present"}); want(t, r, 422) && !strings.Contains(r.problem("category"), "dipakai Jenis Cuti") {
			t.Errorf("category in use: %s", r.Raw)
		}
		if r := call(t, "DELETE", mkhBase+"/"+x.str("code"), nil); want(t, r, 409) && !strings.Contains(r.str("message"), "1 jenis cuti dan izin") {
			t.Errorf("delete in use: %s", r.Raw)
		}
		must(t, call(t, "DELETE", mjcBase+"/"+l.str("code"), nil), 204)
		must(t, call(t, "DELETE", mkhBase+"/"+x.str("code"), nil), 204)
	})

	t.Run("AB05 a leave type: its quota, carrying over, documents and approval fit together", func(t *testing.T) {
		by := symbols(t)
		c := by["C"]["code"]
		x := must(t, call(t, "POST", mjcBase, map[string]any{"name": uniq("Cuti Tahunan Staf "), "category": "annual", "attendanceCode": c, "quotaKind": "yearly", "quota": 12.5,
			"halfDay": true, "carryMax": 6, "carryMonths": 6, "debtMax": 2, "approvalSteps": []any{"HR", "supervisor"}, "minServiceMonths": 12}), 201)
		if x.Obj["quota"] != 12.5 || x.Obj["carryMax"] != 6.0 || x.Obj["carryMonths"] != 6.0 || fmt.Sprint(x.Obj["approvalSteps"]) != "[supervisor hr]" || x.Obj["selfRequest"] != true {
			t.Errorf("stored: %s", x.Raw)
		}
		leave := func(more ...any) map[string]any {
			m := map[string]any{"name": uniq("Jenis "), "category": "permit", "attendanceCode": c}
			for i := 0; i+1 < len(more); i += 2 {
				m[more[i].(string)] = more[i+1]
			}
			return m
		}
		refuse(t, mjcBase, []bad{
			{leave("quotaKind", "yearly"), "quota", "wajib"},
			{leave("quota", 3), "quota", "Kosongkan"},
			{leave("quotaKind", "event", "quota", 2.3), "quota", "setengah hari"},
			{leave("quotaKind", "event", "quota", 3, "quotaUnit", "month"), "quotaUnit", "hari kalender"},
			{leave("quotaKind", "event", "quota", 1.5, "quotaUnit", "month", "dayCount", "calendar"), "quota", "bilangan bulat"},
			{leave("dayCount", "calendar", "halfDay", true), "halfDay", ""},
			{leave("quotaKind", "event", "quota", 3, "carryMax", 1), "carryMax", "saldo per tahun"},
			{leave("quotaKind", "yearly", "quota", 12, "carryMax", 13), "carryMax", "melebihi"},
			{leave("quotaKind", "yearly", "quota", 12, "carryMonths", 3), "carryMonths", ""},
			{leave("medical", true), "medical", ""},
			{leave("documentRule", "optional", "documentAfterDays", 1), "documentAfterDays", "wajib"},
			{leave("noticeDays", 3, "backdateDays", 3), "backdateDays", "salah satu"},
			{leave("approvalSteps", []any{"supervisor2"}), "approvalSteps", "keduanya"},
			{leave("approvalSteps", []any{"direktur"}), "approvalSteps", ""},
			{leave("attendanceCode", by["H"]["code"]), "attendanceCode", "berkategori"},
			{leave("attendanceCode", "MKH999"), "attendanceCode", "tidak ditemukan"},
		})
	})

	t.Run("AB06 every signed-in user reads what is in use; ?all=true adds the rest for days gone by", func(t *testing.T) {
		s := shift(t, "09:00", "18:00")
		must(t, call(t, "PUT", wsBase+"/"+s, map[string]any{"active": false}), 200)
		as := []string{"X-Act-Grants", "ess.leave=read"}
		if x := find(must(t, call(t, "GET", "/pm/work-shifts", nil, as...), 200).List, s); x != nil {
			t.Errorf("out of use: %v", x)
		}
		if x := find(must(t, call(t, "GET", "/pm/work-shifts?all=true", nil, as...), 200).List, s); x == nil || x["inUse"] != false || x["start"] != "09:00" || x["windowAfter"] != 360.0 {
			t.Errorf("all: %v", x)
		}
		if x := must(t, call(t, "GET", "/pm/attendance-codes", nil, as...), 200).List; x[0]["symbol"] != "H" || x[0]["inUse"] != true {
			t.Errorf("codes: %v", x[0])
		}
		if x := byName(must(t, call(t, "GET", "/pm/leave-types", nil, as...), 200).List)["Sakit"]; x == nil || x["documentRule"] != "required" || x["quota"] != nil {
			t.Errorf("leave types: %v", x)
		}
		must(t, call(t, "GET", "/pm/work-patterns", nil, as...), 200)
		for _, base := range []string{mjwBase, mkhBase, mjcBase} {
			want(t, call(t, "GET", base, nil, as...), 403)
		}
	})

	t.Run("AB07 another company has its own seeds and never sees these", func(t *testing.T) {
		mine := must(t, call(t, "POST", mjcBase, map[string]any{"name": uniq("Rahasia "), "category": "permit", "attendanceCode": symbols(t)["I"]["code"]}), 201)
		other := as("00000000-0000-7000-8000-0000000ab507")
		l := must(t, call(t, "GET", "/pm/leave-types", nil, other...), 200)
		if len(l.List) != 13 || byName(l.List)[mine.str("name")] != nil {
			t.Errorf("other company: %d %s", len(l.List), trunc(l.Raw))
		}
		if n := len(must(t, call(t, "GET", "/pm/attendance-codes", nil, other...), 200).List); n != 11 {
			t.Errorf("codes of the other company: %d", n)
		}
		want(t, call(t, "DELETE", mjcBase+"/MJC999", nil, other...), 404)
		// What a company deleted does not come back, and the seeds are made once.
		var n int
		if err := owner.QueryRow(context.Background(), `SELECT count(*) FROM pm.leave_type WHERE tenant_id = '00000000-0000-7000-8000-0000000ab507'`).Scan(&n); err != nil || n != 13 {
			t.Errorf("rows %d %v", n, err)
		}
	})

	t.Run("AB08 Excel: shifts, cycles written short, codes and leave types; problems name the column", func(t *testing.T) {
		sh := uniq("Impor Shift ")
		y := upload(t, wsBase, true, []any{"Kode", "Nama Shift", "Jam Masuk", "Jam Pulang", "Shift Malam", "Mulai Istirahat", "Lama Istirahat (menit)"},
			[]any{"", sh, "08:00", "17:00", "", "12:00", 60}, []any{"", uniq("Impor Malam "), 0.9583333333, "07:00", "Ya", "", 30})
		if y.Obj["added"] != 2.0 || y.Obj["committed"] != true {
			t.Fatalf("shifts: %s %s", counts(y), trunc(y.Raw))
		}
		if g := must(t, call(t, "GET", wsBase+"/"+rowCode(y, 1), nil), 200); g.str("start") != "23:00" || g.Obj["breakMinutes"] != 30.0 {
			t.Errorf("an Excel time: %s", g.Raw)
		}
		y = upload(t, wsBase, false, []any{"Kode", "Nama Shift", "Jam Masuk", "Jam Pulang"}, []any{"", uniq("Salah "), "pagi", "17:00"}, []any{"", sh, "08:00", "17:00"})
		if y.Obj["failed"] != 2.0 || !strings.Contains(rowProblems(y, 0), "Jam Masuk: ") || !strings.Contains(rowProblems(y, 1), "Nama Shift: ") {
			t.Errorf("shift problems: %s %s", rowProblems(y, 0), rowProblems(y, 1))
		}

		head := []any{"Kode", "Nama Pola", "Awal Siklus", "Hari Siklus", "Libur pada Hari Libur Resmi"}
		y = upload(t, mjwBase, true, head, []any{"", uniq("Pola "), "Mulai tanggal penugasan", sh + " x5, Libur x2\n" + sh, "Tidak"})
		if y.Obj["added"] != 1.0 {
			t.Fatalf("pattern: %s", trunc(y.Raw))
		}
		if d := objs(must(t, call(t, "GET", mjwBase+"/"+rowCode(y, 0), nil), 200).Obj["days"]); len(d) != 8 || d[4]["shiftCode"] == nil || d[5]["shiftCode"] != nil || d[7]["shiftCode"] == nil {
			t.Errorf("days: %v", d)
		}
		y = upload(t, mjwBase, false, head, []any{"", uniq("Pola "), "", sh + " x5", ""}, []any{"", uniq("Pola "), "", "Shift Hantu x5", ""}, []any{"", uniq("Pola "), "", sh + " x99", ""})
		if y.Obj["failed"] != 3.0 || !strings.Contains(rowProblems(y, 0), "Hari Siklus: ") || !strings.Contains(rowProblems(y, 1), "tidak ditemukan") || !strings.Contains(rowProblems(y, 2), "62") {
			t.Errorf("pattern problems: %s", trunc(y.Raw))
		}

		y = upload(t, mkhBase, false, []any{"Kode", "Nama Kode Kehadiran", "Simbol", "Kategori", "Dibayar", "Memotong Upah"},
			[]any{"", uniq("Dinas "), "D1", "Tugas luar", "Ya", ""}, []any{"", uniq("Salah "), "D2", "Hadir", "Ya", "Ya"}, []any{"", uniq("Salah "), "h", "Hadir", "", ""})
		if y.Obj["added"] != 1.0 || y.Obj["failed"] != 2.0 || !strings.Contains(rowProblems(y, 1), "Memotong Upah: ") || !strings.Contains(rowProblems(y, 2), "Simbol: ") {
			t.Errorf("codes: %s", trunc(y.Raw))
		}

		y = upload(t, mjcBase, true, []any{"Kode", "Nama Jenis Cuti atau Izin", "Kategori", "Kode Kehadiran", "Jenis Kuota", "Kuota", "Persetujuan", "Diajukan Karyawan"},
			[]any{"", uniq("Impor Cuti "), "Alasan penting", "I", "Batas per pengajuan", 2, "Atasan langsung, HR", "Tidak"})
		if y.Obj["added"] != 1.0 {
			t.Fatalf("leave: %s", trunc(y.Raw))
		}
		if g := must(t, call(t, "GET", mjcBase+"/"+rowCode(y, 0), nil), 200); g.Obj["quota"] != 2.0 || g.Obj["selfRequest"] != false || fmt.Sprint(g.Obj["approvalSteps"]) != "[supervisor hr]" {
			t.Errorf("leave stored: %s", g.Raw)
		}
		for _, base := range []string{wsBase, mjwBase, mkhBase, mjcBase} {
			must(t, call(t, "GET", base+"/template.xlsx", nil), 200)
		}
	})
	t.Run("AB09 the overtime rule of PP 35/2021 is there, and a rule says how every hour counts", func(t *testing.T) {
		l := must(t, call(t, "GET", mlbBase, nil), 200)
		x := byName(l.List)["Lembur PP 35/2021"]
		if x == nil || !genCodeOf("MLB").MatchString(x["code"].(string)) || x["dayLimit"] != 4.0 || x["weekLimit"] != 18.0 || x["mealHours"] != 4.0 || x["roundTo"] != 1.0 || x["exemptBasis"] != nil {
			t.Fatalf("seed: %v", x)
		}
		short := func(list any) (out string) {
			for _, d := range objs(list) {
				out += fmt.Sprintf("%v×%v ", d["upTo"], d["factor"])
			}
			return strings.TrimSpace(out)
		}
		for key, want := range map[string]string{"workday": "1×1.5 <nil>×2", "rest5": "8×2 9×3 <nil>×4", "rest6": "7×2 8×3 <nil>×4", "short": "5×2 6×3 <nil>×4"} {
			if got := short(x[key]); got != want {
				t.Errorf("%s: %s, want %s", key, got, want)
			}
		}
		body := func(more ...any) map[string]any {
			m := map[string]any{"name": uniq("Aturan "), "workday": tiersOf(1, 1.5, 0, 2), "rest5": tiersOf(8, 2, 9, 3, 0, 4), "rest6": tiersOf(7, 2, 8, 3, 0, 4), "short": tiersOf(0, 2)}
			for i := 0; i+1 < len(more); i += 2 {
				m[more[i].(string)] = more[i+1]
			}
			return m
		}
		refuse(t, mlbBase, []bad{
			{body("workday", nil), "workday", "wajib diisi"},
			{body("workday", tiersOf(1, 1.5)), "workday.0.upTo", "Kosongkan di baris terakhir"},
			{body("rest5", tiersOf(8, 2, 8, 3, 0, 4)), "rest5.1.upTo", "harus naik"},
			{body("rest6", tiersOf(0, 2, 8, 3)), "rest6.0.upTo", "wajib diisi"},
			{body("short", tiersOf(0, 0.5)), "short.0.factor", "antara 1 dan 10"},
			{body("roundTo", 7), "roundTo", "membagi satu jam"},
			{body("roundMode", "sideways"), "roundMode", "salah satu"},
			{body("dayLimit", 3.3), "dayLimit", "setengah jam"},
			{body("dayLimit", 5, "weekLimit", 4), "weekLimit", "tidak boleh kurang"},
			{body("exemptGrades", []string{"NOPE"}, "exemptBasis", "PP Pasal 9"), "exemptGrades", "tidak ditemukan"},
			{body("exemptBasis", "PP Pasal 9"), "exemptBasis", "Pilih grade atau jabatannya"},
			{map[string]any{"name": "lembur pp 35/2021"}, "name", ""},
		})
	})

	t.Run("AB10 who is not owed overtime pay needs its regulation; the attendance service gets the jabatan, those of a grade included", func(t *testing.T) {
		grade := must(t, call(t, "POST", grBase, map[string]any{"name": uniq("Manajer "), "rank": nextGradeRank()}), 201).str("code")
		of := must(t, call(t, "POST", jbBase, map[string]any{"name": uniq("Kepala "), "gradeCode": grade, "kind": "fungsional", "levelCode": "unit"}), 201).str("code")
		staff := must(t, call(t, "POST", grBase, map[string]any{"name": uniq("Staf "), "rank": nextGradeRank()}), 201).str("code")
		named := must(t, call(t, "POST", jbBase, map[string]any{"name": uniq("Penasihat "), "gradeCode": staff, "kind": "fungsional", "levelCode": "unit"}), 201).str("code")
		other := must(t, call(t, "POST", jbBase, map[string]any{"name": uniq("Staf "), "gradeCode": staff, "kind": "fungsional", "levelCode": "unit"}), 201).str("code")
		body := map[string]any{"name": uniq("Aturan 2027 "), "workday": tiersOf(1, 1.5, 0, 2), "rest5": tiersOf(0, 2), "rest6": tiersOf(0, 2), "short": tiersOf(0, 2), "validFrom": "2027-01-01",
			"roundTo": 30, "roundMode": "nearest", "minMinutes": 30, "lateDays": 3, "exemptGrades": []string{strings.ToLower(grade)}, "exemptJabatan": []string{named}}
		if x := call(t, "POST", mlbBase, body); want(t, x, 422) && !strings.Contains(x.problem("exemptBasis"), "Pasal 27") {
			t.Errorf("no basis: %s", x.Raw)
		}
		body["exemptBasis"] = "Peraturan Perusahaan Pasal 21"
		x := must(t, call(t, "POST", mlbBase, body), 201)
		if fmt.Sprint(x.Obj["exemptGrades"]) != "["+grade+"]" {
			t.Errorf("stored: %s", x.Raw)
		}
		l := must(t, call(t, "GET", "/pm/overtime-rules?all=true", nil), 200).List
		if l[0]["code"] != x.str("code") || l[0]["validFrom"] != "2027-01-01" || l[0]["active"] != true || l[0]["roundTo"] != 30.0 {
			t.Fatalf("read: %v", l[0])
		}
		if got := fmt.Sprint(l[0]["exemptJabatan"]); !strings.Contains(got, of) || !strings.Contains(got, named) || strings.Contains(got, other) {
			t.Errorf("exempt: %s", got)
		}
		// Not yet in force: only with ?all=true. In use: neither the grade nor the jabatan can be deleted.
		for _, y := range must(t, call(t, "GET", "/pm/overtime-rules", nil), 200).List {
			if y["code"] == x.str("code") && l[0]["inUse"] != true {
				t.Errorf("listed before its start: %v", y)
			}
		}
		for _, path := range []string{grBase + "/" + grade, jbBase + "/" + named} {
			if d := call(t, "DELETE", path, nil); d.Status != 409 || !strings.Contains(string(d.Raw), "aturan lembur") {
				t.Errorf("delete %s: %d %s", path, d.Status, d.Raw)
			}
		}
	})

	t.Run("AB11 Excel: multipliers written short", func(t *testing.T) {
		head := []any{"Kode", "Nama Aturan", "Hari Kerja", "Hari Libur (5 hari kerja)", "Hari Libur (6 hari kerja)", "Libur Resmi di Hari Terpendek", "Pembulatan (menit)", "Arah Pembulatan"}
		y := upload(t, mlbBase, true, head, []any{"", uniq("Impor "), "1 = 1.5, seterusnya = 2", "8=2, 9=3, seterusnya=4", "7 = 2\n8 = 3\nseterusnya = 4", "Seterusnya = 2", 15, "Terdekat"})
		if y.Obj["added"] != 1.0 {
			t.Fatalf("added: %s", trunc(y.Raw))
		}
		if g := must(t, call(t, "GET", mlbBase+"/"+rowCode(y, 0), nil), 200); len(objs(g.Obj["rest6"])) != 3 || objs(g.Obj["workday"])[0]["factor"] != 1.5 || g.Obj["roundTo"] != 15.0 || g.str("roundMode") != "nearest" {
			t.Errorf("stored: %s", g.Raw)
		}
		y = upload(t, mlbBase, false, head[:6], []any{"", uniq("Salah "), "satu setengah", "seterusnya=2", "seterusnya=2", "seterusnya=2"}, []any{"", uniq("Salah "), "1 = 1.5", "seterusnya=2", "seterusnya=2", "seterusnya=2"})
		if y.Obj["failed"] != 2.0 || !strings.Contains(rowProblems(y, 0), "Hari Kerja: Tulis seperti") || !strings.Contains(rowProblems(y, 1), "Hari Kerja: ") {
			t.Errorf("problems: %s | %s", rowProblems(y, 0), rowProblems(y, 1))
		}
		must(t, call(t, "GET", mlbBase+"/template.xlsx", nil), 200)
	})

	place := func(t *testing.T) string {
		t.Helper()
		return must(t, call(t, "POST", wlBase, map[string]any{"name": uniq("Kantor "), "kind": "remote"}), 201).str("code")
	}
	t.Run("AB12 a Lokasi Absen is a point with a radius at a Lokasi Kerja; the attendance service reads those in use", func(t *testing.T) {
		at := place(t)
		body := func(more ...any) map[string]any {
			m := map[string]any{"name": uniq("Gerbang "), "workLocationCode": at, "latitude": -6.175392, "longitude": 106.827153}
			for i := 0; i+1 < len(more); i += 2 {
				m[more[i].(string)] = more[i+1]
			}
			return m
		}
		x := must(t, call(t, "POST", mlnBase, body("workLocationCode", strings.ToLower(at), "latitude", -6.17539249871, "longitude", "106.8271528")), 201)
		if !genCodeOf("MLN").MatchString(x.str("code")) || x.Obj["radius"] != 100.0 || x.Obj["latitude"] != -6.175392 || x.Obj["longitude"] != 106.827153 || x.str("workLocationCode") != at {
			t.Fatalf("stored: %s", x.Raw)
		}
		refuse(t, mlnBase, []bad{
			{body("workLocationCode", nil), "workLocationCode", "wajib diisi"},
			{body("workLocationCode", "NOPE"), "workLocationCode", "tidak ditemukan"},
			{body("latitude", nil), "latitude", "wajib diisi"},
			{body("latitude", 106.8, "longitude", -6.1), "latitude", "antara -90 dan 90"},
			{body("longitude", 181), "longitude", "antara -180 dan 180"},
			{body("longitude", "timur"), "longitude", "harus berupa angka"},
			{body("latitude", 0, "longitude", 0), "latitude", "tengah laut"},
			{body("radius", 19), "radius", ""},
			{body("radius", 5001), "radius", "paling besar 5000"},
			{body("name", x.str("name")), "name", "sudah ada"},
		})
		must(t, call(t, "POST", mlnBase, body("radius", 20)), 201)
		off := must(t, call(t, "POST", mlnBase, body("isActive", false, "active", false)), 201).str("code")
		read := func(path string) map[string]map[string]any {
			out := map[string]map[string]any{}
			for _, y := range must(t, call(t, "GET", path, nil), 200).List {
				out[y["code"].(string)] = y
			}
			return out
		}
		l := read("/pm/attendance-locations")
		if y := l[x.str("code")]; y == nil || y["latitude"] != -6.175392 || y["radius"] != 100.0 || y["workLocationCode"] != at || y["workLocationName"] == "" || y["inUse"] != true {
			t.Errorf("read: %v", y)
		}
		if l[off] != nil || read("/pm/attendance-locations?all=true")[off]["inUse"] != false {
			t.Errorf("out of use: %v", l[off])
		}
		if d := call(t, "DELETE", wlBase+"/"+at, nil); d.Status != 409 || !strings.Contains(string(d.Raw), "lokasi absen") {
			t.Errorf("delete the Lokasi Kerja: %d %s", d.Status, d.Raw)
		}
	})

	t.Run("AB13 Excel: Lokasi Absen with coordinates as a map gives them", func(t *testing.T) {
		at := place(t)
		head := []any{"Kode", "Nama Lokasi Absen", "Lokasi Kerja", "Lintang", "Bujur", "Radius (meter)"}
		y := upload(t, mlnBase, true, head, []any{"", uniq("Impor "), at, "-6.1753924", 106.8271528, ""}, []any{"", uniq("Impor "), at, -2.5330123456, 140.7181, 250})
		if y.Obj["added"] != 2.0 {
			t.Fatalf("added: %s", trunc(y.Raw))
		}
		if g := must(t, call(t, "GET", mlnBase+"/"+rowCode(y, 1), nil), 200); g.Obj["latitude"] != -2.533012 || g.Obj["radius"] != 250.0 {
			t.Errorf("stored: %s", g.Raw)
		}
		y = upload(t, mlnBase, false, head, []any{"", uniq("Salah "), "Tidak Ada", "enam", 106.8, 10})
		if p := rowProblems(y, 0); y.Obj["failed"] != 1.0 || !strings.Contains(p, "Lokasi Kerja: ") || !strings.Contains(p, "Lintang: ") {
			t.Errorf("problems: %s", p)
		}
		must(t, call(t, "GET", mlnBase+"/template.xlsx", nil), 200)
	})
}
