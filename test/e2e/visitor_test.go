//go:build e2e

// Buku Tamu masters: Jenis Tamu (/pm/masters/visitor-types), Tujuan Kunjungan (/pm/masters/visit-purposes), Pos
// Penerimaan (/pm/masters/reception-posts), Penerima Tamu Unit (/pm/masters/unit-receivers), the reads every signed-in
// user has (/pm/visitor-types, /pm/visit-purposes, /pm/reception-posts, /pm/unit-receivers), the seeded number pattern
// VIS.VISIT and the numbering scope "building". Positive, negative and stress.
package e2e

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	vtBase = "/pm/masters/visitor-types"
	vpBase = "/pm/masters/visit-purposes"
	rpBase = "/pm/masters/reception-posts"
	urBase = "/pm/masters/unit-receivers"
)

var visSeq atomic.Int64

func newVisitorType(t testing.TB, extra map[string]any) resp {
	t.Helper()
	b := map[string]any{"name": fmt.Sprintf("Jenis Tamu Uji %d", visSeq.Add(1))}
	for k, v := range extra {
		b[k] = v
	}
	return must(t, call(t, "POST", vtBase, b), 201)
}

func newPost(t testing.TB, building string, extra map[string]any) resp {
	t.Helper()
	b := map[string]any{"name": fmt.Sprintf("Lobi %d", visSeq.Add(1)), "buildingCode": building}
	for k, v := range extra {
		b[k] = v
	}
	return must(t, call(t, "POST", rpBase, b), 201)
}

func strsOf(x any) []string {
	var out []string
	if xs, ok := x.([]any); ok {
		for _, y := range xs {
			if s, ok := y.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestVisitorMastersPositive(t *testing.T) {
	t.Run("VS01 the seeded kinds are served to every user with their rules", func(t *testing.T) {
		list := call(t, "GET", "/pm/visitor-types", nil)
		if !want(t, list, 200) {
			return
		}
		found := map[string]map[string]any{}
		for _, x := range list.List {
			found[x["name"].(string)] = x
		}
		k, c, i := found["Kurir"], found["Regulator / Instansi Pemerintah"], found["Karyawan Lokasi Lain"]
		if len(list.List) < 12 || k == nil || k["checkIdentity"] != false || c == nil || c["escortRequired"] != true || c["companyRequired"] != true ||
			i == nil || i["origin"] != "internal" || i["passDays"] != 1.0 {
			t.Errorf("seed %s", trunc(list.Raw))
		}
	})
	t.Run("VS02 a new kind: generated code and defaults; an internal kind sees no identity by default", func(t *testing.T) {
		x := newVisitorType(t, nil)
		if !genCodeOf("MJT").MatchString(x.str("code")) || x.str("origin") != "external" || x.str("color") != "blue" || x.Obj["checkIdentity"] != true ||
			x.Obj["companyRequired"] != false || x.Obj["escortRequired"] != false || x.Obj["passDays"] != 1.0 {
			t.Fatalf("defaults %s", trunc(x.Raw))
		}
		in := newVisitorType(t, map[string]any{"origin": "internal", "color": "teal", "passDays": 5, "escortRequired": true})
		if in.Obj["checkIdentity"] != false || in.str("color") != "teal" || in.Obj["passDays"] != 5.0 || in.Obj["escortRequired"] != true {
			t.Errorf("internal %s", trunc(in.Raw))
		}
		u := must(t, call(t, "PUT", vtBase+"/"+in.str("code"), map[string]any{"checkIdentity": true, "version": in.Obj["version"]}), 200)
		if u.Obj["checkIdentity"] != true || u.Obj["passDays"] != 5.0 || u.str("origin") != "internal" {
			t.Errorf("kept %s", trunc(u.Raw))
		}
	})
	t.Run("VS03 a purpose for some kinds, in order; the seeded Interview is for candidates; the read lists kind codes", func(t *testing.T) {
		a, b := newVisitorType(t, nil), newVisitorType(t, nil)
		p := must(t, call(t, "POST", vpBase, map[string]any{"name": fmt.Sprintf("Tujuan Uji %d", visSeq.Add(1)), "visitorTypeCodes": []string{b.str("code"), a.str("code")}}), 201)
		got := strsOf(p.Obj["visitorTypeCodes"])
		if !genCodeOf("MTU").MatchString(p.str("code")) || len(got) != 2 || got[0] != b.str("code") || p.Obj["visitorTypes"].([]any)[1].(map[string]any)["name"] != a.str("name") {
			t.Fatalf("purpose %s", trunc(p.Raw))
		}
		all := must(t, call(t, "POST", vpBase, map[string]any{"name": fmt.Sprintf("Tujuan Umum %d", visSeq.Add(1))}), 201)
		if len(strsOf(all.Obj["visitorTypeCodes"])) != 0 {
			t.Errorf("every kind %s", trunc(all.Raw))
		}
		list := must(t, call(t, "GET", "/pm/visit-purposes", nil), 200)
		var interview, mine map[string]any
		for _, x := range list.List {
			switch x["name"] {
			case "Interview":
				interview = x
			case p.str("name"):
				mine = x
			}
		}
		if interview == nil || len(strsOf(interview["visitorTypeCodes"])) != 1 || mine == nil || len(strsOf(mine["visitorTypeCodes"])) != 2 {
			t.Errorf("read %s", trunc(list.Raw))
		}
	})
	t.Run("VS04 a post: building, hours, officers in order, head count; the read gives the building's clock and officer ids", func(t *testing.T) {
		b := testBuilding(t, map[string]any{"floors": 10, "timeZone": "Asia/Makassar"})
		e1, e2 := newEmployee(t), newEmployee(t)
		p := newPost(t, b.str("code"), map[string]any{"kind": "security", "floor": "1", "openTime": "07:00", "closeTime": "21:30", "groupHeadcount": true,
			"officerCodes": []string{e2, e1}})
		o := strsOf(p.Obj["officerCodes"])
		if !genCodeOf("MPT").MatchString(p.str("code")) || p.str("kind") != "security" || p.str("openTime") != "07:00" || p.str("closeTime") != "21:30" ||
			p.Obj["groupHeadcount"] != true || p.str("timeZone") != "Asia/Makassar" || len(o) != 2 || o[0] != e2 {
			t.Fatalf("post %s", trunc(p.Raw))
		}
		d := newPost(t, b.str("code"), nil)
		if d.str("kind") != "lobby" || d.str("openTime") != "08:00" || d.str("closeTime") != "17:00" || d.Obj["groupHeadcount"] != false || len(strsOf(d.Obj["officerCodes"])) != 0 {
			t.Errorf("defaults %s", trunc(d.Raw))
		}
		list := must(t, call(t, "GET", "/pm/reception-posts", nil), 200)
		var mine map[string]any
		for _, x := range list.List {
			if x["code"] == p.str("code") {
				mine = x
			}
		}
		if mine == nil || mine["building"].(map[string]any)["timeZone"] != "Asia/Makassar" {
			t.Fatalf("read %s", trunc(list.Raw))
		}
		offs := mine["officers"].([]any)
		if len(offs) != 2 || offs[0].(map[string]any)["code"] != e2 || offs[0].(map[string]any)["id"] == "" {
			t.Errorf("officers %s", trunc(list.Raw))
		}
	})
	t.Run("VS05 a unit's receivers in order; an empty name becomes the unit's", func(t *testing.T) {
		br := newBranch(t)
		r1, r2 := newEmployee(t), newEmployee(t)
		u := must(t, call(t, "POST", urBase, map[string]any{"unitCode": br.u, "receiverCodes": []string{r2, r1}}), 201)
		got := strsOf(u.Obj["receiverCodes"])
		if !genCodeOf("MPU").MatchString(u.str("code")) || u.str("name") != "Kebun" || u.str("unitName") != "Kebun" || len(got) != 2 || got[0] != r2 {
			t.Fatalf("receiver %s", trunc(u.Raw))
		}
		x := must(t, call(t, "PUT", urBase+"/"+u.str("code"), map[string]any{"receiverCodes": []string{r1}, "version": u.Obj["version"]}), 200)
		if got := strsOf(x.Obj["receiverCodes"]); len(got) != 1 || got[0] != r1 || x.str("name") != "Kebun" {
			t.Errorf("changed %s", trunc(x.Raw))
		}
		list := must(t, call(t, "GET", "/pm/unit-receivers", nil), 200)
		ok := false
		for _, y := range list.List {
			ok = ok || y["unitCode"] == br.u && len(y["receivers"].([]any)) == 1
		}
		if !ok {
			t.Errorf("read %s", trunc(list.Raw))
		}
	})
	t.Run("VS06 the visit number pattern is seeded; a pattern may count per building with {GDG}", func(t *testing.T) {
		n := must(t, call(t, "GET", "/pm/numbering/VIS.VISIT?date=2026-12-01", nil), 200)
		if n.str("pattern") != "VIS/{SEQ:4}/{MM}/{YY}" || n.str("scope") != "global" {
			t.Errorf("seed %s", trunc(n.Raw))
		}
		b := must(t, call(t, "POST", numBase, map[string]any{"name": "Kunjungan per gedung", "docType": fmt.Sprintf("VIS.B%d", visSeq.Add(1)),
			"pattern": "VIS/{GDG}/{SEQ:4}/{MM}/{YY}", "reset": "monthly", "scope": "building", "validFrom": "2026-01-01"}), 201)
		if b.str("scope") != "building" {
			t.Errorf("building scope %s", trunc(b.Raw))
		}
	})
	t.Run("VS07 the registration form is in Pengaturan Form with its core fields locked", func(t *testing.T) {
		f := must(t, call(t, "GET", "/pm/form-settings/visitor.registration", nil), 200)
		locked := map[string]bool{}
		for _, x := range f.Obj["fields"].([]any) {
			m := x.(map[string]any)
			locked[m["key"].(string)] = m["locked"] == true
		}
		if !locked["name"] || !locked["visitorTypeCode"] || !locked["purposeCode"] || !locked["host"] || locked["phone"] {
			t.Errorf("form %s", trunc(f.Raw))
		}
	})
}

func TestVisitorMastersNegative(t *testing.T) {
	t.Run("VN01 a kind: pass days 1–31, a known origin and colour, a unique name", func(t *testing.T) {
		for field, body := range map[string]map[string]any{
			"passDays": {"name": "Jenis Salah", "passDays": 40},
			"origin":   {"name": "Jenis Salah 2", "origin": "vip"},
			"color":    {"name": "Jenis Salah 3", "color": "pink"},
		} {
			if x := call(t, "POST", vtBase, body); !want(t, x, 422) || x.problem(field) == "" {
				t.Errorf("%s: %s", field, trunc(x.Raw))
			}
		}
		if x := call(t, "POST", vtBase, map[string]any{"name": "vendor / SUPPLIER"}); !want(t, x, 422) || x.problem("name") == "" {
			t.Errorf("duplicate %s", trunc(x.Raw))
		}
	})
	t.Run("VN02 a purpose names live kinds; a kind a purpose uses cannot be deleted", func(t *testing.T) {
		if x := call(t, "POST", vpBase, map[string]any{"name": "Tujuan Salah", "visitorTypeCodes": []string{"MJT999"}}); !want(t, x, 422) || x.problem("visitorTypeCodes") == "" {
			t.Errorf("unknown kind %s", trunc(x.Raw))
		}
		k := newVisitorType(t, nil)
		must(t, call(t, "POST", vpBase, map[string]any{"name": fmt.Sprintf("Tujuan Pakai %d", visSeq.Add(1)), "visitorTypeCodes": []string{k.str("code")}}), 201)
		if x := call(t, "DELETE", vtBase+"/"+k.str("code"), nil); !want(t, x, 409) {
			t.Errorf("delete used %s", trunc(x.Raw))
		}
	})
	t.Run("VN03 a post: a building, hours in order on quarters, a floor the building has, one name per building", func(t *testing.T) {
		b := testBuilding(t, map[string]any{"floors": 3})
		for field, body := range map[string]map[string]any{
			"buildingCode": {"name": "Pos Salah"},
			"closeTime":    {"name": "Pos Salah", "buildingCode": b.str("code"), "openTime": "17:00", "closeTime": "08:00"},
			"openTime":     {"name": "Pos Salah", "buildingCode": b.str("code"), "openTime": "08:10"},
			"floor":        {"name": "Pos Salah", "buildingCode": b.str("code"), "floor": "9"},
			"kind":         {"name": "Pos Salah", "buildingCode": b.str("code"), "kind": "parkir"},
			"officerCodes": {"name": "Pos Salah", "buildingCode": b.str("code"), "officerCodes": []string{"MKY9999"}},
		} {
			if x := call(t, "POST", rpBase, body); !want(t, x, 422) || x.problem(field) == "" {
				t.Errorf("%s: %s", field, trunc(x.Raw))
			}
		}
		p := newPost(t, b.str("code"), nil)
		if x := call(t, "POST", rpBase, map[string]any{"name": p.str("name"), "buildingCode": b.str("code")}); !want(t, x, 422) || x.problem("name") == "" {
			t.Errorf("same building %s", trunc(x.Raw))
		}
		newPost(t, testBuilding(t, nil).str("code"), map[string]any{"name": p.str("name")}) // another building may
	})
	t.Run("VN04 a building, an officer or a unit in use cannot be deleted", func(t *testing.T) {
		b := testBuilding(t, nil)
		e := newEmployee(t)
		newPost(t, b.str("code"), map[string]any{"officerCodes": []string{e}})
		if x := call(t, "DELETE", bldBase+"/"+b.str("code"), nil); !want(t, x, 409) {
			t.Errorf("building %s", trunc(x.Raw))
		}
		if x := call(t, "DELETE", emBase+"/"+e, nil); !want(t, x, 409) {
			t.Errorf("officer %s", trunc(x.Raw))
		}
		br := newBranch(t)
		must(t, call(t, "POST", urBase, map[string]any{"unitCode": br.u, "receiverCodes": []string{newEmployee(t)}}), 201)
		if x := call(t, "DELETE", ouBase+"/"+br.u, nil); !want(t, x, 409) {
			t.Errorf("unit %s", trunc(x.Raw))
		}
	})
	t.Run("VN05 a unit's receivers: a live unit, at least one receiver, one record per unit", func(t *testing.T) {
		br := newBranch(t)
		if x := call(t, "POST", urBase, map[string]any{"unitCode": br.u}); !want(t, x, 422) || x.problem("receiverCodes") == "" {
			t.Errorf("none %s", trunc(x.Raw))
		}
		if x := call(t, "POST", urBase, map[string]any{"unitCode": "MUO999", "receiverCodes": []string{newEmployee(t)}}); !want(t, x, 422) || x.problem("unitCode") == "" {
			t.Errorf("unknown unit %s", trunc(x.Raw))
		}
		must(t, call(t, "POST", urBase, map[string]any{"unitCode": br.u, "receiverCodes": []string{newEmployee(t)}}), 201)
		if x := call(t, "POST", urBase, map[string]any{"unitCode": br.u, "receiverCodes": []string{newEmployee(t)}}); !want(t, x, 422) || x.problem("unitCode") == "" {
			t.Errorf("second %s", trunc(x.Raw))
		}
	})
	t.Run("VN06 a per-building pattern needs {GDG}", func(t *testing.T) {
		x := call(t, "POST", numBase, map[string]any{"name": "Tanpa gedung", "docType": "VIS.NOGDG", "pattern": "VIS/{SEQ:4}/{MM}/{YY}", "reset": "monthly", "scope": "building", "validFrom": "2026-01-01"})
		if !want(t, x, 422) || x.problem("pattern") == "" {
			t.Errorf("no GDG %s", trunc(x.Raw))
		}
	})
}

func TestVisitorMastersStress(t *testing.T) {
	t.Run("VX01 60 posts at once: 60 unique codes", func(t *testing.T) {
		b := testBuilding(t, nil).str("code")
		var mu sync.Mutex
		codes := map[string]bool{}
		parallel(60, 12, func(i int) {
			r := call(t, "POST", rpBase, map[string]any{"name": fmt.Sprintf("Pos Paralel %d-%d", visSeq.Add(1), i), "buildingCode": b})
			if r.Status != 201 {
				t.Errorf("post %d: %d %s", i, r.Status, trunc(r.Raw))
				return
			}
			mu.Lock()
			codes[r.str("code")] = true
			mu.Unlock()
		})
		if len(codes) != 60 {
			t.Errorf("codes %d", len(codes))
		}
	})
	t.Run("VX02 20 receivers of one unit at once: exactly one wins", func(t *testing.T) {
		br := newBranch(t)
		e := newEmployee(t)
		var ok atomic.Int64
		parallel(20, 10, func(int) {
			r := call(t, "POST", urBase, map[string]any{"unitCode": br.u, "receiverCodes": []string{e}})
			switch r.Status {
			case 201:
				ok.Add(1)
			case 409, 422:
			default:
				t.Errorf("unexpected %d %s", r.Status, trunc(r.Raw))
			}
		})
		if ok.Load() != 1 {
			t.Errorf("winners %d", ok.Load())
		}
	})
}
