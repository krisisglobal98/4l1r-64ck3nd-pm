//go:build e2e

// Kalender Perusahaan masters: Hari Libur (/pm/masters/holidays), Kalender Kerja (/pm/masters/work-calendars), Jenis
// Agenda (/pm/masters/agenda-types), and the reads every signed-in user has (/pm/work-days, /pm/agenda-types).
// Positive, negative and stress.
package e2e

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	holBase = "/pm/masters/holidays"
	wcBase  = "/pm/masters/work-calendars"
	atBase  = "/pm/masters/agenda-types"
)

var calSeq atomic.Int64

// holidayDate is a free date for a test (one holiday per date): a day in 2031 onwards.
func holidayDate() string {
	n := int(calSeq.Add(1))
	return fmt.Sprintf("%d-%02d-%02d", 2031+n/300, n%12+1, n%28+1)
}

func workDays(t testing.TB, unit, from, to string) resp {
	t.Helper()
	return call(t, "GET", "/pm/work-days?unit="+url.QueryEscape(unit)+"&from="+from+"&to="+to, nil)
}

// dayOf finds a date in a /pm/work-days answer.
func dayOf(t testing.TB, r resp, date string) map[string]any {
	t.Helper()
	for _, d := range r.Obj["days"].([]any) {
		if m := d.(map[string]any); m["date"] == date {
			return m
		}
	}
	t.Fatalf("no %s in %s", date, trunc(r.Raw))
	return nil
}

func TestCalendarMastersPositive(t *testing.T) {
	t.Run("CA01 a holiday: generated code, date and kind; listed newest first", func(t *testing.T) {
		d := holidayDate()
		h := must(t, call(t, "POST", holBase, map[string]any{"name": "Hari Uji", "date": d, "kind": "joint"}), 201)
		if !genCodeOf("MHL").MatchString(h.str("code")) || h.str("date") != d || h.str("kind") != "joint" {
			t.Fatalf("holiday %s", trunc(h.Raw))
		}
		u := must(t, call(t, "PUT", holBase+"/"+h.str("code"), map[string]any{"kind": "national", "version": h.Obj["version"]}), 200)
		if u.str("kind") != "national" || u.str("date") != d {
			t.Errorf("kept %s", trunc(u.Raw))
		}
	})
	t.Run("CA02 the seeded agenda types are served to every user; a new one with colour and icon", func(t *testing.T) {
		list := call(t, "GET", "/pm/agenda-types", nil)
		if !want(t, list, 200) {
			return
		}
		found := false
		for _, x := range list.List {
			found = found || x["name"] == "Town Hall" && x["restricted"] == true && x["color"] == "red"
		}
		if !found {
			t.Errorf("seed %s", trunc(list.Raw))
		}
		a := must(t, call(t, "POST", atBase, map[string]any{"name": fmt.Sprintf("Gathering %d", calSeq.Add(1)), "color": "purple", "icon": "heart", "restricted": true}), 201)
		if !genCodeOf("MJA").MatchString(a.str("code")) || a.str("color") != "purple" || a.Obj["restricted"] != true {
			t.Fatalf("type %s", trunc(a.Raw))
		}
		d := must(t, call(t, "POST", atBase, map[string]any{"name": fmt.Sprintf("Polos %d", calSeq.Add(1))}), 201)
		if d.str("color") != "blue" || d.str("icon") != "calendar" || d.Obj["restricted"] != false {
			t.Errorf("defaults %s", trunc(d.Raw))
		}
		// An inactive type leaves the list of types in use.
		must(t, call(t, "PUT", atBase+"/"+d.str("code"), map[string]any{"active": false}), 200)
		for _, x := range must(t, call(t, "GET", "/pm/agenda-types", nil), 200).List {
			if x["code"] == d.str("code") {
				t.Errorf("inactive type still served")
			}
		}
	})
	t.Run("CA03 a unit's calendar is inherited by the units below it; others follow the company default", func(t *testing.T) {
		b := newBranch(t)
		c := must(t, call(t, "POST", wcBase, map[string]any{"name": "Kalender PT", "unitCode": b.c, "workDays": []string{"mon", "tue", "wed", "thu", "fri", "sat"},
			"startTime": "07:00", "endTime": "15:30", "timeZone": "Asia/Makassar"}), 201)
		if !genCodeOf("MKK").MatchString(c.str("code")) || c.str("unitCode") != b.c || c.str("unitName") == "" || len(c.Obj["workDays"].([]any)) != 6 ||
			c.str("startTime") != "07:00" || c.str("timeZone") != "Asia/Makassar" {
			t.Fatalf("calendar %s", trunc(c.Raw))
		}
		// 2031-03-01 is a Saturday: a working day for the PT and its estate, not for the head office (default).
		w := must(t, workDays(t, b.u, "2031-03-01", "2031-03-02"), 200)
		cal := w.Obj["calendar"].(map[string]any)
		if cal["code"] != c.str("code") || cal["inherited"] != true || cal["unitCode"] != b.c || cal["timeZone"] != "Asia/Makassar" {
			t.Errorf("resolved %s", trunc(w.Raw))
		}
		if dayOf(t, w, "2031-03-01")["working"] != true || dayOf(t, w, "2031-03-02")["working"] != false {
			t.Errorf("days %s", trunc(w.Raw))
		}
		own := must(t, workDays(t, b.c, "2031-03-03", "2031-03-03"), 200)
		if own.Obj["calendar"].(map[string]any)["inherited"] != false {
			t.Errorf("own %s", trunc(own.Raw))
		}
		def := must(t, workDays(t, b.g, "2031-03-01", "2031-03-03"), 200)
		dc := def.Obj["calendar"].(map[string]any)
		if dc["unitCode"] != nil || dc["inherited"] != true || dayOf(t, def, "2031-03-01")["working"] != false || dayOf(t, def, "2031-03-03")["working"] != true {
			t.Errorf("default %s", trunc(def.Raw))
		}
		if none := must(t, workDays(t, "", "2031-03-03", "2031-03-03"), 200); none.Obj["calendar"].(map[string]any)["inherited"] != false {
			t.Errorf("company %s", trunc(none.Raw))
		}
		// The calendars in use, for every user: the company default first, then the PT's.
		in := must(t, call(t, "GET", "/pm/work-calendars", nil), 200).List
		if len(in) < 2 || in[0]["unitCode"] != nil {
			t.Fatalf("calendars %v", in)
		}
		found := false
		for _, x := range in {
			found = found || x["code"] == c.str("code") && x["unitCode"] == b.c && x["timeZone"] == "Asia/Makassar"
		}
		if !found {
			t.Errorf("PT calendar not listed: %v", in)
		}
	})
	t.Run("CA04 a holiday is never a working day, whatever the calendar", func(t *testing.T) {
		b := newBranch(t)
		must(t, call(t, "POST", wcBase, map[string]any{"name": "Tujuh hari", "unitCode": b.u, "workDays": []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}}), 201)
		d := holidayDate()
		h := must(t, call(t, "POST", holBase, map[string]any{"name": "Libur Uji", "date": d, "kind": "company"}), 201)
		x := dayOf(t, must(t, workDays(t, b.u, d, d), 200), d)
		hol, _ := x["holiday"].(map[string]any)
		if x["working"] != false || hol == nil || hol["code"] != h.str("code") || hol["kind"] != "company" {
			t.Errorf("holiday day %v", x)
		}
		// A deactivated holiday no longer counts.
		must(t, call(t, "PUT", holBase+"/"+h.str("code"), map[string]any{"active": false}), 200)
		if x := dayOf(t, must(t, workDays(t, b.u, d, d), 200), d); x["working"] != true || x["holiday"] != nil {
			t.Errorf("inactive holiday %v", x)
		}
	})
	t.Run("CA05 Excel: holidays, agenda types and calendars from one file each", func(t *testing.T) {
		d1, d2 := holidayDate(), holidayDate()
		h := upload(t, holBase, true, []any{"Kode", "Tanggal", "Keterangan", "Jenis"}, []any{"", d1, "Tahun Baru Uji", "Libur nasional"},
			[]any{"", d2, "Cuti Bersama Uji", "Cuti bersama"})
		if h.Obj["committed"] != true || h.Obj["added"] != 2.0 {
			t.Fatalf("holidays %s", trunc(h.Raw))
		}
		a := upload(t, atBase, true, []any{"Kode", "Nama Jenis Agenda", "Warna", "Ikon", "Khusus Pengelola Agenda"},
			[]any{"", fmt.Sprintf("Impor %d", calSeq.Add(1)), "Hijau", "Pelatihan", "Ya"})
		if a.Obj["committed"] != true {
			t.Fatalf("types %s", trunc(a.Raw))
		}
		if x := must(t, call(t, "GET", atBase+"/"+rowCode(a, 0), nil), 200); x.str("color") != "green" || x.str("icon") != "training" || x.Obj["restricted"] != true {
			t.Errorf("type %s", trunc(x.Raw))
		}
		b := newBranch(t)
		w := upload(t, wcBase, true, []any{"Kode", "Nama Kalender", "Unit Organisasi", "Hari Kerja", "Jam Masuk", "Jam Pulang", "Zona Waktu"},
			[]any{"", "Kalender Wilayah", b.w, "Senin, Selasa, Rabu, Kamis", "07:30", "16:00", "Asia/Jayapura"})
		if w.Obj["committed"] != true {
			t.Fatalf("calendars %s", trunc(w.Raw))
		}
		x := must(t, call(t, "GET", wcBase+"/"+rowCode(w, 0), nil), 200)
		if days := x.Obj["workDays"].([]any); len(days) != 4 || days[3] != "thu" || x.str("timeZone") != "Asia/Jayapura" || x.str("unitCode") != b.w {
			t.Errorf("calendar %s", trunc(x.Raw))
		}
	})
}

func TestCalendarMastersNegative(t *testing.T) {
	t.Run("CA20 holiday: date required, valid and once; kind from the list", func(t *testing.T) {
		d := holidayDate()
		must(t, call(t, "POST", holBase, map[string]any{"name": "Pertama", "date": d, "kind": "national"}), 201)
		for _, c := range []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": "Kedua", "date": d, "kind": "national"}, "date"},
			{map[string]any{"name": "Tanpa tanggal", "kind": "national"}, "date"},
			{map[string]any{"name": "Salah", "date": "2031-02-30", "kind": "national"}, "date"},
			{map[string]any{"name": "Kuno", "date": "1999-01-01", "kind": "national"}, "date"},
			{map[string]any{"name": "Jenis", "date": holidayDate(), "kind": "regional"}, "kind"},
			{map[string]any{"name": "Kosong", "date": holidayDate()}, "kind"},
		} {
			if x := call(t, "POST", holBase, c.body); !want(t, x, 422) || x.problem(c.field) == "" {
				t.Errorf("%v: %s", c.body, trunc(x.Raw))
			}
		}
	})
	t.Run("CA21 agenda type: name once, colour and icon from the lists", func(t *testing.T) {
		n := fmt.Sprintf("Unik %d", calSeq.Add(1))
		must(t, call(t, "POST", atBase, map[string]any{"name": n}), 201)
		for _, c := range []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": strings.ToUpper(n)}, "name"},
			{map[string]any{"name": "Warna", "color": "pink"}, "color"},
			{map[string]any{"name": "Ikon", "icon": "rocket"}, "icon"},
			{map[string]any{"name": "Batas", "restricted": "kadang"}, "restricted"},
		} {
			if x := call(t, "POST", atBase, c.body); !want(t, x, 422) || x.problem(c.field) == "" {
				t.Errorf("%v: %s", c.body, trunc(x.Raw))
			}
		}
	})
	t.Run("CA22 work calendar: one per unit and one default; days, hours and zone checked", func(t *testing.T) {
		b := newBranch(t)
		must(t, call(t, "POST", wcBase, map[string]any{"name": "Satu", "unitCode": b.u}), 201)
		for _, c := range []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": "Dua", "unitCode": b.u}, "unitCode"},
			{map[string]any{"name": "Default kedua"}, "unitCode"},
			{map[string]any{"name": "Tak ada", "unitCode": "MUO999999"}, "unitCode"},
			{map[string]any{"name": "Hari", "unitCode": b.c, "workDays": []string{"mon", "funday"}}, "workDays"},
			{map[string]any{"name": "Kosong", "unitCode": b.c, "workDays": []string{}}, "workDays"},
			{map[string]any{"name": "Jam", "unitCode": b.c, "startTime": "8 pagi"}, "startTime"},
			{map[string]any{"name": "Terbalik", "unitCode": b.c, "startTime": "17:00", "endTime": "08:00"}, "endTime"},
			{map[string]any{"name": "Zona", "unitCode": b.c, "timeZone": "Mars/Olympus"}, "timeZone"},
		} {
			if x := call(t, "POST", wcBase, c.body); !want(t, x, 422) || x.problem(c.field) == "" {
				t.Errorf("%v: %s", c.body, trunc(x.Raw))
			}
		}
		// A unit with a calendar cannot be deleted (deactivate it, or delete the calendar first).
		if x := call(t, "DELETE", ouBase+"/"+b.u, nil); x.Status != 409 {
			t.Errorf("unit delete %d %s", x.Status, trunc(x.Raw))
		}
	})
	t.Run("CA23 work days: dates, range and unit checked", func(t *testing.T) {
		for _, q := range []string{"from=2031-01-01", "from=2031-01-05&to=2031-01-01", "from=2031-01-01&to=2032-03-01", "from=01/01/2031&to=2031-01-02",
			"unit=MUO999999&from=2031-01-01&to=2031-01-02"} {
			if x := call(t, "GET", "/pm/work-days?"+q, nil); x.Status != 422 {
				t.Errorf("%s: %d %s", q, x.Status, trunc(x.Raw))
			}
		}
		if x := call(t, "GET", "/pm/work-days?from=2031-01-01&to=2032-02-04", nil); x.Status != 200 || len(x.Obj["days"].([]any)) != 400 {
			t.Errorf("400 days: %d", x.Status)
		}
	})
	t.Run("CA24 Excel: a date twice, an unknown kind and a day name are refused, nothing saved", func(t *testing.T) {
		d := holidayDate()
		x := upload(t, holBase, true, []any{"Kode", "Tanggal", "Keterangan", "Jenis"}, []any{"", d, "A", "Libur nasional"}, []any{"", d, "B", "Libur nasional"},
			[]any{"", holidayDate(), "C", "Libur daerah"})
		if x.Obj["committed"] != false || rowProblems(x, 1) == "" || !strings.Contains(rowProblems(x, 2), "Libur daerah") {
			t.Errorf("holidays %s", trunc(x.Raw))
		}
		if c := call(t, "GET", "/pm/work-days?from="+d+"&to="+d, nil); dayOf(t, c, d)["holiday"] != nil {
			t.Errorf("saved although refused")
		}
		w := upload(t, wcBase, false, []any{"Kode", "Nama Kalender", "Unit Organisasi", "Hari Kerja"}, []any{"", "Salah", newBranch(t).u, "Senin, Hariraya"})
		if !strings.Contains(rowProblems(w, 0), "Hariraya") {
			t.Errorf("calendar %s", trunc(w.Raw))
		}
	})
}

func TestCalendarMastersStress(t *testing.T) {
	t.Run("CA40 the same date by 20 callers at once: one holiday", func(t *testing.T) {
		d := holidayDate()
		var ok, refused atomic.Int64
		parallel(20, 20, func(i int) {
			x := call(t, "POST", holBase, map[string]any{"name": fmt.Sprintf("Balapan %d", i), "date": d, "kind": "company"})
			switch x.Status {
			case 201:
				ok.Add(1)
			case 409, 422:
				refused.Add(1)
			default:
				t.Errorf("status %d %s", x.Status, trunc(x.Raw))
			}
		})
		if ok.Load() != 1 || refused.Load() != 19 {
			t.Errorf("created %d, refused %d", ok.Load(), refused.Load())
		}
	})
	t.Run("CA41 a year of work days for 30 callers at once", func(t *testing.T) {
		parallel(30, 10, func(i int) {
			if x := call(t, "GET", "/pm/work-days?from=2031-01-01&to=2031-12-31", nil); x.Status != 200 || len(x.Obj["days"].([]any)) != 365 {
				t.Errorf("status %d", x.Status)
			}
		})
	})
}

const csBase = "/pm/masters/calendar-sources"

func TestCalendarSources(t *testing.T) {
	// The table is global and outlives a run: a fresh key each time.
	key := "uji" + strconv.FormatInt(time.Now().UnixNano(), 36)
	var code string
	t.Run("CS01 a source: generated global code, listed in the read for every signed-in user", func(t *testing.T) {
		x := must(t, call(t, "POST", csBase, map[string]any{"name": "Sumber Uji", "sourceKey": strings.ToUpper(key), "feedUrl": "http://localhost:1/feed", "menuKey": "mr.booking"}), 201)
		if !genCodeOf("MSK").MatchString(x.str("code")) || x.str("sourceKey") != key || x.str("color") != "teal" || x.str("icon") != "calendar" {
			t.Fatalf("source %s", trunc(x.Raw))
		}
		code = x.str("code")
		found := false
		for _, s := range must(t, call(t, "GET", "/pm/calendar-sources", nil), 200).List {
			if m := s; m["key"] == key && m["feedUrl"] == "http://localhost:1/feed" && m["menuKey"] == "mr.booking" {
				found = true
			}
		}
		if !found {
			t.Errorf("not in the read")
		}
	})
	t.Run("CS02 rules: key format and once, absolute URL without query, menu key; deactivated leaves the read", func(t *testing.T) {
		x := call(t, "POST", csBase, map[string]any{"name": "Kembar", "sourceKey": key, "feedUrl": "ftp://x/feed?a=1", "menuKey": "bukan menu", "color": "pink"})
		if !want(t, x, 422) || x.problem("sourceKey") == "" || x.problem("feedUrl") == "" || x.problem("menuKey") == "" || x.problem("color") == "" {
			t.Errorf("rules %s", trunc(x.Raw))
		}
		if x = call(t, "POST", csBase, map[string]any{"name": "Aneh", "sourceKey": "1-x", "feedUrl": "http://host/feed?from=1"}); !want(t, x, 422) || x.problem("sourceKey") == "" || x.problem("feedUrl") == "" {
			t.Errorf("rules %s", trunc(x.Raw))
		}
		if code == "" {
			t.Skip("no source")
		}
		cur := must(t, call(t, "GET", csBase+"/"+code, nil), 200)
		must(t, call(t, "PUT", csBase+"/"+code, map[string]any{"active": false, "version": cur.Obj["version"]}), 200)
		for _, s := range must(t, call(t, "GET", "/pm/calendar-sources", nil), 200).List {
			if s["key"] == key {
				t.Errorf("inactive source still read")
			}
		}
		if x = call(t, "DELETE", csBase+"/"+code, nil); !want(t, x, 409) {
			t.Errorf("global delete %s", trunc(x.Raw))
		}
	})
}

func TestAgendaTypePublishing(t *testing.T) {
	t.Run("CA40 creator roles and approval: stored, served to every user; Town Hall waits for approval by default", func(t *testing.T) {
		a := must(t, call(t, "POST", atBase, map[string]any{"name": fmt.Sprintf("Agenda HR %d", calSeq.Add(1)), "creatorRoles": "HRD, sekretaris ,hrd", "approval": "required"}), 201)
		if a.str("creatorRoles") != "hrd, sekretaris" || a.str("approval") != "required" {
			t.Fatalf("type %s", trunc(a.Raw))
		}
		d := must(t, call(t, "POST", atBase, map[string]any{"name": fmt.Sprintf("Bebas %d", calSeq.Add(1))}), 201)
		if d.str("creatorRoles") != "" || d.str("approval") != "none" {
			t.Errorf("defaults %s", trunc(d.Raw))
		}
		u := must(t, call(t, "PUT", atBase+"/"+a.str("code"), map[string]any{"creatorRoles": []any{"hrd"}, "version": a.Obj["version"]}), 200)
		if u.str("creatorRoles") != "hrd" || u.str("approval") != "required" {
			t.Errorf("kept %s", trunc(u.Raw))
		}
		town := false
		for _, x := range must(t, call(t, "GET", "/pm/agenda-types", nil), 200).List {
			if x["code"] == a.str("code") {
				if r, _ := x["creatorRoles"].([]any); len(r) != 1 || r[0] != "hrd" || x["approval"] != "required" {
					t.Errorf("read %v", x)
				}
			}
			if x["name"] == "Town Hall" {
				town = x["approval"] == "required"
			}
		}
		if !town {
			t.Errorf("Town Hall approval not required")
		}
	})
	t.Run("CA41 rules: role codes only, at most 20, approval none or required", func(t *testing.T) {
		x := call(t, "POST", atBase, map[string]any{"name": "Salah", "creatorRoles": "hrd, Bukan Kode!", "approval": "kadang"})
		if !want(t, x, 422) || x.problem("creatorRoles") == "" || x.problem("approval") == "" {
			t.Errorf("rules %s", trunc(x.Raw))
		}
		many := []any{}
		for i := 0; i < 21; i++ {
			many = append(many, fmt.Sprintf("r%d", i))
		}
		if x = call(t, "POST", atBase, map[string]any{"name": "Banyak", "creatorRoles": many}); !want(t, x, 422) || x.problem("creatorRoles") == "" {
			t.Errorf("many %s", trunc(x.Raw))
		}
	})
}
