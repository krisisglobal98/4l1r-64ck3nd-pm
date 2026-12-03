//go:build e2e

// Phone Extension directory (Tahap 1): /pm/phone-directory/* — search, contact cards, browsing by building and unit,
// Kontak Layanan, the reach of people without an extension, Pengecualian Direktori, and the review queue.
package e2e

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

const pdBase = "/pm/phone-directory"

// dirPerson is an active employee named name holding position pos.
func dirPerson(t testing.TB, name, pos string) string {
	t.Helper()
	e := must(t, call(t, "POST", emBase, map[string]any{"name": name, "nik": nextNik(), "employmentStatusCode": newStatus(t), "email": strings.ToLower(strings.Fields(name)[0]) + "@contoh.co.id"}), 201).str("code")
	must(t, call(t, "PUT", psBase+"/"+pos, map[string]any{"holderEmployeeCode": e}), 200)
	return e
}

// tag is a word no other record of the run has, to search for.
func tag(prefix string) string { return fmt.Sprintf("%s%d", prefix, phSeq.Add(1)) }

func search(t testing.TB, q string, extra ...string) []map[string]any {
	t.Helper()
	path := pdBase + "/search?q=" + strings.ReplaceAll(q, " ", "+")
	for _, e := range extra {
		path += "&" + e
	}
	r := must(t, call(t, "GET", path, nil), 200)
	var out []map[string]any
	for _, h := range r.Obj["hits"].([]any) {
		out = append(out, h.(map[string]any))
	}
	return out
}

func hitOf(hits []map[string]any, kind, code string) map[string]any {
	for _, h := range hits {
		if h["kind"] == kind && h["code"] == code {
			return h
		}
	}
	return nil
}

func review(t testing.TB) map[string]any {
	t.Helper()
	return must(t, call(t, "GET", pdBase+"/review", nil), 200).Obj
}

func reviewHas(t testing.TB, kind, ext, emp string) bool {
	t.Helper()
	for _, it := range review(t)["items"].([]any) {
		m := it.(map[string]any)
		if m["kind"] == kind && m["extensionCode"] == ext && (emp == "" || m["employeeCode"] == emp) {
			return true
		}
	}
	return false
}

func TestPhoneDirectory(t *testing.T) {
	o := newOrg(t)
	b := phBuilding(t, map[string]any{"floors": 12})
	bc := b.str("code")

	t.Run("PD01 a person with an extension: found by name, the row is enough to call; the card has roles and lines", func(t *testing.T) {
		sur := tag("Gunawan")
		e := dirPerson(t, "Andi "+sur, o.pHead)
		num := nextExt()
		x := newExt(t, bc, map[string]any{"number": num, "floor": "3", "room": "Ruang Pengadaan", "holders": []map[string]any{{"employeeCode": e}}})
		for _, q := range []string{"andi " + sur, strings.ToLower(sur) + " andi", "andy " + sur[:len(sur)-1]} {
			h := hitOf(search(t, q), "person", e)
			if h == nil {
				t.Errorf("%q does not find %s", q, e)
				continue
			}
			if h["number"] != num || h["how"] != "own" || h["subtitle"] != "Manajer Kebun · Kebun" || h["place"] != b.str("name")+" · Lt. 3" || h["lineCode"] != x.str("code") {
				t.Errorf("hit %v", h)
			}
		}
		c := must(t, call(t, "GET", pdBase+"/people/"+strings.ToLower(e), nil), 200).Obj
		roles := c["roles"].([]any)
		lines := c["lines"].([]any)
		r0 := roles[0].(map[string]any)
		if c["email"] == nil || len(roles) != 1 || r0["jobTitle"] != "Manajer Kebun" || r0["unitCode"] != o.b.u || len(r0["unitPath"].([]any)) != 5 ||
			len(lines) != 1 || lines[0].(map[string]any)["number"] != num || lines[0].(map[string]any)["primary"] != true ||
			c["reach"].(map[string]any)["how"] != "own" {
			t.Errorf("card %v", c)
		}
	})

	t.Run("PD02 old spellings, titles and one-letter typos still find the person", func(t *testing.T) {
		sur := tag("Soetrisno")
		e := dirPerson(t, "Ir. Djoko "+sur+", S.Kom", o.pAsst)
		plain := "Sutrisno" + strings.TrimPrefix(sur, "Soetrisno")
		for _, q := range []string{"joko " + plain, "djoko", strings.ToLower(plain)} {
			if hitOf(search(t, q, "kind=person", "limit=50"), "person", e) == nil {
				t.Errorf("%q does not find Djoko %s", q, sur)
			}
		}
	})

	t.Run("PD03 digits search numbers: the exact extension first, then those starting with it; shared shows its users", func(t *testing.T) {
		p1, p2 := dirPerson(t, "Satu "+tag("Gudang"), o.pAsst), newEmployee(t)
		base := fmt.Sprintf("7%03d", phSeq.Add(1)%1000)
		exact := newExt(t, bc, map[string]any{"number": base, "name": "Admin Gudang", "shared": true, "holders": []map[string]any{{"employeeCode": p1}, {"employeeCode": p2}}})
		longer := newExt(t, bc, map[string]any{"number": base + "1"})
		hits := search(t, base, "kind=extension")
		if len(hits) < 2 || hits[0]["code"] != exact.str("code") || hitOf(hits, "extension", longer.str("code")) == nil {
			t.Fatalf("order %v", hits)
		}
		if s, _ := hits[0]["subtitle"].(string); hits[0]["shared"] != true || !strings.Contains(s, "Ekstensi bersama") {
			t.Errorf("shared %v", hits[0])
		}
		card := must(t, call(t, "GET", pdBase+"/extensions/"+exact.str("code"), nil), 200).Obj
		if n := len(card["reaches"].([]any)); n != 1 { // p2 holds no position: not in the directory, not named
			t.Errorf("reaches %v", card["reaches"])
		}
	})

	t.Run("PD04 without an extension: through the unit (or the one above), else the office's main number", func(t *testing.T) {
		ob := newOrg(t)
		e := dirPerson(t, "Tanpa "+tag("Ekstensi"), ob.pAsst)
		d := defaultSystem(t)
		must(t, call(t, "PUT", psysBase+"/"+d["code"].(string), map[string]any{"mainNumber": "0761 123456"}), 200)
		defer call(t, "PUT", psysBase+"/"+d["code"].(string), map[string]any{"mainNumber": nil})
		c := must(t, call(t, "GET", pdBase+"/people/"+e, nil), 200).Obj
		if r := c["reach"].(map[string]any); r["how"] != "operator" || r["number"] != "0761 123456" {
			t.Errorf("operator %v", r)
		}
		top := newExt(t, bc, map[string]any{"orgUnitCode": ob.b.c})
		c = must(t, call(t, "GET", pdBase+"/people/"+e, nil), 200).Obj
		r := c["reach"].(map[string]any)
		if l, _ := r["line"].(map[string]any); r["how"] != "unit" || l == nil || l["number"] != top.str("number") || !strings.Contains(r["label"].(string), "PT") {
			t.Errorf("unit %v", r)
		}
		u := must(t, call(t, "GET", pdBase+"/units/"+ob.b.u, nil), 200).Obj
		if in, _ := u["inherited"].(map[string]any); in == nil || in["code"] != ob.b.c || len(u["members"].([]any)) != 1 {
			t.Errorf("unit card %v", u)
		}
	})

	t.Run("PD05 exceptions: hidden people and their own lines disappear; via shows the other extension", func(t *testing.T) {
		ob := newOrg(t)
		hid := dirPerson(t, "Rahasia "+tag("Orang"), ob.pDirector)
		hx := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": hid}}})
		via := dirPerson(t, "Direktur "+tag("Utama"), ob.pHead)
		own := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": via}}})
		sec := newExt(t, bc, map[string]any{"name": "Sekretaris Direksi", "orgUnitCode": ob.b.u})
		must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": hid, "mode": "hidden", "reason": "Keamanan"}), 201)
		must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": via, "mode": "via", "viaExtensionCode": sec.str("code"), "reason": "Lewat sekretaris"}), 201)

		if r := call(t, "GET", pdBase+"/people/"+hid, nil); r.Status != 404 {
			t.Errorf("hidden card: %d", r.Status)
		}
		if hitOf(search(t, "rahasia"), "person", hid) != nil || hitOf(search(t, hx.str("number")), "extension", hx.str("code")) != nil {
			t.Error("hidden person or their extension is searchable")
		}
		h := hitOf(search(t, "direktur "+strings.TrimPrefix(must(t, call(t, "GET", emBase+"/"+via, nil), 200).str("name"), "Direktur ")), "person", via)
		if h == nil || h["how"] != "via" || h["number"] != sec.str("number") || !strings.Contains(h["howLabel"].(string), "Dihubungi lewat") {
			t.Errorf("via hit %v", h)
		}
		if hitOf(search(t, own.str("number")), "extension", own.str("code")) != nil {
			t.Error("the own extension of a via person is searchable")
		}
		c := must(t, call(t, "GET", pdBase+"/people/"+via, nil), 200).Obj
		if len(c["lines"].([]any)) != 0 || c["reach"].(map[string]any)["how"] != "via" {
			t.Errorf("via card %v", c)
		}
		u := must(t, call(t, "GET", pdBase+"/units/"+ob.b.c, nil), 200).Obj
		if len(u["members"].([]any)) != 0 {
			t.Errorf("hidden director listed in the unit: %v", u["members"])
		}
	})

	t.Run("PD06 units: found by name, code or alias; the card lists lines, members and sub-units", func(t *testing.T) {
		ob := newOrg(t)
		alias := tag("HRD")
		must(t, call(t, "POST", uaBase, map[string]any{"unitCode": ob.b.u, "aliases": alias + ", Personalia"}), 201)
		x := newExt(t, bc, map[string]any{"orgUnitCode": ob.b.u, "floor": "2"})
		m := dirPerson(t, "Anggota "+tag("Unit"), ob.pAsst)
		h := hitOf(search(t, strings.ToLower(alias)), "unit", ob.b.u)
		if h == nil || h["number"] != x.str("number") || h["how"] != "line" {
			t.Fatalf("alias hit %v", h)
		}
		if hitOf(search(t, ob.b.u), "unit", ob.b.u) == nil {
			t.Error("not found by code")
		}
		c := must(t, call(t, "GET", pdBase+"/units/"+ob.b.u, nil), 200).Obj
		mem := c["members"].([]any)
		if len(c["lines"].([]any)) != 1 || len(mem) != 1 || mem[0].(map[string]any)["code"] != m || mem[0].(map[string]any)["how"] != "unit" ||
			len(c["aliases"].([]any)) != 2 {
			t.Errorf("card %v", c)
		}
		parent := must(t, call(t, "GET", pdBase+"/units/"+ob.b.c, nil), 200).Obj
		if k := parent["children"].([]any); len(k) != 1 || k[0].(map[string]any)["numbers"].([]any)[0] != x.str("number") {
			t.Errorf("children %v", parent["children"])
		}
		found := false
		for _, n := range must(t, call(t, "GET", pdBase+"/units", nil), 200).List {
			if n["code"] == ob.b.u {
				found = n["parentCode"] == ob.b.c && n["people"] == 1.0
			}
		}
		if !found {
			t.Error("unit tree misses the unit")
		}
	})

	t.Run("PD07 Kontak Layanan: emergency first, before people at the same strength; an outside number by digits", func(t *testing.T) {
		name := tag("Klinik")
		s := must(t, call(t, "POST", scBase, map[string]any{"name": name, "category": "health", "buildingCode": bc, "aliases": "Poliklinik"}), 201)
		x := newExt(t, bc, map[string]any{"serviceContactCode": s.str("code")})
		em := must(t, call(t, "POST", scBase, map[string]any{"name": tag("Ambulans"), "category": "emergency", "emergency": true, "externalNumber": "118"}), 201)
		h := hitOf(search(t, strings.ToLower(name)), "service", s.str("code"))
		if h == nil || h["number"] != x.str("number") || h["subtitle"] != "Kesehatan · "+b.str("name") {
			t.Errorf("service hit %v", h)
		}
		if hitOf(search(t, "118"), "service", em.str("code")) == nil {
			t.Error("118 does not find the emergency contact")
		}
		list := must(t, call(t, "GET", pdBase+"/services", nil), 200).List
		if len(list) < 2 || list[0]["emergency"] != true {
			t.Errorf("emergency not first: %v", list[0])
		}
		one := must(t, call(t, "GET", pdBase+"/services/"+s.str("code"), nil), 200).Obj
		if len(one["lines"].([]any)) != 1 || one["categoryLabel"] != "Kesehatan" {
			t.Errorf("card %v", one)
		}
	})

	t.Run("PD08 browse a building: floors in order (1, 2, 10, then none); spare and inactive lines are not shown", func(t *testing.T) {
		nb := phBuilding(t, map[string]any{"floors": 10}).str("code")
		newExt(t, nb, map[string]any{"floor": "10"})
		newExt(t, nb, map[string]any{"floor": "2"})
		newExt(t, nb, map[string]any{"floor": "1"})
		newExt(t, nb, nil)
		newExt(t, nb, map[string]any{"floor": "2", "lineStatus": "spare"})
		v := must(t, call(t, "GET", pdBase+"/buildings/"+strings.ToLower(nb), nil), 200).Obj
		var floors []string
		for _, f := range v["floorList"].([]any) {
			fl, _ := f.(map[string]any)["floor"].(string)
			floors = append(floors, fl)
		}
		if strings.Join(floors, ",") != "1,2,10," || v["extensions"] != 4.0 {
			t.Errorf("floors %v, extensions %v", floors, v["extensions"])
		}
		for _, x := range must(t, call(t, "GET", pdBase+"/buildings", nil), 200).List {
			if x["code"] == nb && (x["extensions"] != 4.0 || x["systemName"] != "Sistem Telepon Utama") {
				t.Errorf("building list %v", x)
			}
		}
	})

	t.Run("PD09 review queue: resigned, transferred, without position, unheld, via to a dead line; saving clears the transfer", func(t *testing.T) {
		ob := newOrg(t)
		gone := dirPerson(t, "Keluar "+tag("Orang"), ob.pAsst)
		gx := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": gone}}})
		must(t, call(t, "PUT", emBase+"/"+gone, map[string]any{"active": false}), 200)
		if !reviewHas(t, "holder_inactive", gx.str("code"), gone) {
			t.Error("resigned holder not in review")
		}

		mover := dirPerson(t, "Pindah "+tag("Orang"), ob.pHead)
		mx := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": mover}}})
		must(t, call(t, "PUT", psBase+"/"+ob.pHead, map[string]any{"holderEmployeeCode": nil}), 200)
		if !reviewHas(t, "holder_unplaced", mx.str("code"), mover) {
			t.Error("holder without a position not in review")
		}
		must(t, call(t, "PUT", psBase+"/"+ob.pDirector, map[string]any{"holderEmployeeCode": mover}), 200)
		if !reviewHas(t, "holder_moved", mx.str("code"), mover) {
			t.Error("transferred holder not in review")
		}
		must(t, call(t, "PUT", extBase+"/"+mx.str("code"), map[string]any{"room": "Meja baru", "changeReason": "Tetap di meja ini"}), 200)
		if reviewHas(t, "holder_moved", mx.str("code"), mover) {
			t.Error("saving the extension did not clear the transfer")
		}

		empty := newExt(t, bc, nil)
		if !reviewHas(t, "unheld", empty.str("code"), "") {
			t.Error("extension without holder not in review")
		}

		boss := dirPerson(t, "Bos "+tag("Orang"), ob.pAsst)
		sec := newExt(t, bc, map[string]any{"orgUnitCode": ob.b.u})
		must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": boss, "mode": "via", "viaExtensionCode": sec.str("code"), "reason": "Sekretaris"}), 201)
		must(t, call(t, "PUT", extBase+"/"+sec.str("code"), map[string]any{"orgUnitCode": nil, "lineStatus": "inactive"}), 200)
		if !reviewHas(t, "via_unusable", sec.str("code"), boss) {
			t.Error("via to an inactive line not in review")
		}
		rv := must(t, call(t, "GET", pdBase+"/review?kind=unheld&building="+bc, nil), 200).Obj
		for _, it := range rv["items"].([]any) {
			if it.(map[string]any)["kind"] != "unheld" || it.(map[string]any)["buildingCode"] != bc {
				t.Errorf("filter %v", it)
			}
		}
		if rv["counts"].(map[string]any)["holder_inactive"].(float64) < 1 {
			t.Errorf("counts %v", rv["counts"])
		}
		if r := call(t, "GET", pdBase+"/review?kind=nope", nil); r.Status != 422 {
			t.Errorf("bad kind: %d", r.Status)
		}
	})

	t.Run("PD10 context: call scheme, the caller and their building, systems, what they may manage", func(t *testing.T) {
		e := dirPerson(t, "Saya "+tag("Sendiri"), newOrg(t).pAsst)
		x := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": e}}})
		id := must(t, call(t, "GET", emBase+"/"+e, nil), 200).str("id")
		c := must(t, call(t, "GET", pdBase+"/context", nil, "X-Employee-ID", id), 200).Obj
		me, _ := c["me"].(map[string]any)
		if c["callScheme"] != "tel" || me == nil || me["employeeCode"] != e || me["buildingCode"] != bc || me["number"] != x.str("number") ||
			c["canManage"] != true || len(c["systems"].([]any)) < 1 {
			t.Errorf("context %v", c)
		}
		if c := must(t, call(t, "GET", pdBase+"/context", nil), 200).Obj; c["me"] != nil {
			t.Errorf("no employee: %v", c["me"])
		}
	})

	t.Run("PD11 nothing found: suggestions from services and units; limits and bad input", func(t *testing.T) {
		name := tag("Security")
		must(t, call(t, "POST", scBase, map[string]any{"name": name, "category": "security"}), 201)
		r := must(t, call(t, "GET", pdBase+"/search?q="+strings.ToLower(name[:len(name)-1])+"zz+qqqqqq", nil), 200).Obj
		if len(r["hits"].([]any)) != 0 {
			t.Errorf("hits %v", r["hits"])
		}
		if r := call(t, "GET", pdBase+"/search?q=a&kind=robot", nil); r.Status != 422 {
			t.Errorf("bad kind %d", r.Status)
		}
		if r := must(t, call(t, "GET", pdBase+"/search?q=karyawan&limit=500", nil), 200).Obj; len(r["hits"].([]any)) > 50 {
			t.Errorf("limit not capped: %d", len(r["hits"].([]any)))
		}
		if r := must(t, call(t, "GET", pdBase+"/search?q=", nil), 200).Obj; len(r["hits"].([]any)) != 0 {
			t.Error("empty query gives hits")
		}
		for _, p := range []string{"/people/NOPE", "/units/NOPE", "/buildings/NOPE", "/services/NOPE", "/extensions/NOPE"} {
			if r := call(t, "GET", pdBase+p, nil); r.Status != 404 {
				t.Errorf("%s: %d", p, r.Status)
			}
		}
	})

	t.Run("PD12 tenants stay apart", func(t *testing.T) {
		sur := tag("Terpisah")
		e := dirPerson(t, "Orang "+sur, newOrg(t).pAsst)
		newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": e}}})
		r := must(t, call(t, "GET", pdBase+"/search?q="+strings.ToLower(sur), nil, as(tenantB)...), 200).Obj
		if len(r["hits"].([]any)) != 0 {
			t.Errorf("other tenant sees %v", r["hits"])
		}
	})

	t.Run("PD13 resolve kept favourites: found today, or the successor in the position of a person who left", func(t *testing.T) {
		ob := newOrg(t)
		old := dirPerson(t, "Lama "+tag("Pejabat"), ob.pHead)
		card := must(t, call(t, "GET", pdBase+"/people/"+old, nil), 200).Obj
		pos, _ := card["roles"].([]any)[0].(map[string]any)["positionCode"].(string)
		if pos != ob.pHead {
			t.Fatalf("positionCode %q, want %s", pos, ob.pHead)
		}
		x := newExt(t, bc, map[string]any{"orgUnitCode": ob.b.u})
		items := []map[string]any{{"kind": "person", "code": old, "positionCode": pos}, {"kind": "unit", "code": ob.b.u},
			{"kind": "extension", "code": x.str("code")}, {"kind": "service", "code": "NOPE"}, {"kind": "robot", "code": "X"}}
		r := must(t, call(t, "POST", pdBase+"/resolve", map[string]any{"items": items}), 200).List
		if len(r) != 5 || r[0]["found"] != true || r[1]["found"] != true || r[2]["found"] != true || r[3]["found"] != false || r[4]["found"] != false {
			t.Fatalf("resolve %v", r)
		}
		if h := r[1]["hit"].(map[string]any); h["number"] != x.str("number") {
			t.Errorf("unit hit %v", h)
		}
		next := dirPerson(t, "Baru "+tag("Pejabat"), ob.pHead) // takes the position over
		must(t, call(t, "PUT", emBase+"/"+old, map[string]any{"active": false}), 200)
		r = must(t, call(t, "POST", pdBase+"/resolve", map[string]any{"items": items[:1]}), 200).List
		rep, _ := r[0]["replacement"].(map[string]any)
		if r[0]["found"] != false || r[0]["hit"] != nil || rep == nil || rep["code"] != next {
			t.Errorf("successor %v", r[0])
		}
		big := make([]map[string]any, 201)
		for i := range big {
			big[i] = map[string]any{"kind": "unit", "code": "X"}
		}
		if x := call(t, "POST", pdBase+"/resolve", map[string]any{"items": big}); x.Status != 422 {
			t.Errorf("201 items: %d", x.Status)
		}
		if x := call(t, "POST", pdBase+"/resolve", map[string]any{"items": "x"}); x.Status != 422 {
			t.Errorf("bad body: %d", x.Status)
		}
	})

	// A maker of exceptions and contacts without the approve right (X-Act-Grants narrows the default user).
	maker := []string{"X-Act-Grants", "pm.directoryException=read,create,update,delete;pm.serviceContact=read,create,update,delete;phone.directory=read;pm.employee=read;pm.phoneExtension=read;pm.phoneSystem=read,update"}

	t.Run("PD14 approval on (no setting): a maker's exception waits and does nothing until approved; then only an approver changes it", func(t *testing.T) {
		ob := newOrg(t)
		e := dirPerson(t, "Tunggu "+tag("Setuju"), ob.pHead)
		x := must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "hidden", "reason": "Permintaan keamanan"}, maker...), 201)
		if x.Obj["state"] != "pending" {
			t.Fatalf("state %v", x.Obj["state"])
		}
		if r := call(t, "GET", pdBase+"/people/"+e, nil); r.Status != 200 {
			t.Errorf("pending exception already hides: %d", r.Status)
		}
		found := false
		for _, p := range must(t, call(t, "GET", "/pm/phone-approvals", nil), 200).List {
			found = found || p["kind"] == "exception" && p["code"] == x.str("code")
		}
		if !found {
			t.Error("not in the approvals list")
		}
		if r := call(t, "GET", "/pm/phone-approvals", nil, maker...); r.Status != 200 || len(r.List) != 0 {
			t.Errorf("a maker sees approvals: %d %v", r.Status, r.List)
		}
		if r := call(t, "POST", "/pm/phone-approvals/exception/"+x.str("code")+"/approve", nil, maker...); r.Status != 403 {
			t.Errorf("maker approves: %d", r.Status)
		}
		a := must(t, call(t, "POST", "/pm/phone-approvals/exception/"+x.str("code")+"/approve", nil), 200)
		if a.Obj["state"] != "approved" {
			t.Errorf("approve %s", a.Raw)
		}
		if r := call(t, "GET", pdBase+"/people/"+e, nil); r.Status != 404 {
			t.Errorf("approved exception does not hide: %d", r.Status)
		}
		if r := call(t, "POST", "/pm/phone-approvals/exception/"+x.str("code")+"/approve", nil); r.Status != 409 {
			t.Errorf("approve twice: %d", r.Status)
		}
		if r := call(t, "PUT", dxBase+"/"+x.str("code"), map[string]any{"reason": "Diubah"}, maker...); r.Status != 403 || r.str("code") != "APPROVAL_REQUIRED" {
			t.Errorf("maker changes one in force: %d %s", r.Status, r.Raw)
		}
		if r := call(t, "DELETE", dxBase+"/"+x.str("code"), nil, maker...); r.Status != 403 {
			t.Errorf("maker deletes one in force: %d", r.Status)
		}
		if r := call(t, "PUT", dxBase+"/"+x.str("code"), map[string]any{"reason": "Diubah penyetuju"}); r.Status != 200 || r.Obj["state"] != "approved" {
			t.Errorf("approver changes: %d %s", r.Status, r.Raw)
		}
	})

	t.Run("PD15 rejecting needs a note; a rejected emergency contact stays out; a plain contact needs no approval", func(t *testing.T) {
		em := must(t, call(t, "POST", scBase, map[string]any{"name": tag("Darurat"), "category": "emergency", "externalNumber": "112"}, maker...), 201)
		plain := must(t, call(t, "POST", scBase, map[string]any{"name": tag("Biasa"), "category": "general"}, maker...), 201)
		if em.Obj["state"] != "pending" || plain.Obj["state"] != "approved" {
			t.Fatalf("states %v %v", em.Obj["state"], plain.Obj["state"])
		}
		if r := call(t, "GET", pdBase+"/services/"+em.str("code"), nil); r.Status != 404 {
			t.Errorf("pending emergency shown: %d", r.Status)
		}
		if r := call(t, "POST", "/pm/phone-approvals/service/"+em.str("code")+"/reject", map[string]any{"note": " "}); r.Status != 422 {
			t.Errorf("reject without note: %d", r.Status)
		}
		rj := must(t, call(t, "POST", "/pm/phone-approvals/service/"+em.str("code")+"/reject", map[string]any{"note": "Nomor salah"}), 200)
		if rj.Obj["state"] != "rejected" {
			t.Errorf("reject %s", rj.Raw)
		}
		got := must(t, call(t, "GET", scBase+"/"+em.str("code"), nil), 200)
		if got.Obj["state"] != "rejected" || got.str("remark") != "Ditolak: Nomor salah" {
			t.Errorf("rejected record %s", got.Raw)
		}
		again := must(t, call(t, "PUT", scBase+"/"+em.str("code"), map[string]any{"externalNumber": "118"}, maker...), 200)
		if again.Obj["state"] != "pending" {
			t.Errorf("saved again: %v", again.Obj["state"])
		}
		if r := call(t, "POST", "/pm/phone-approvals/robot/X/approve", nil); r.Status != 404 {
			t.Errorf("bad kind %d", r.Status)
		}
	})

	t.Run("PD16 approval off in Pengaturan Persetujuan: a maker's save is in force at once", func(t *testing.T) {
		must(t, call(t, "PUT", "/pm/approval-settings/phone.directoryException", map[string]any{"mode": "final"}), 200)
		defer call(t, "PUT", "/pm/approval-settings/phone.directoryException", map[string]any{"mode": "approval"})
		e := dirPerson(t, "Langsung "+tag("Final"), newOrg(t).pHead)
		x := must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "hidden", "reason": "Keamanan"}, maker...), 201)
		if x.Obj["state"] != "approved" {
			t.Errorf("state %v", x.Obj["state"])
		}
		if r := call(t, "GET", pdBase+"/people/"+e, nil); r.Status != 404 {
			t.Errorf("not hidden: %d", r.Status)
		}
		if r := call(t, "PUT", dxBase+"/"+x.str("code"), map[string]any{"reason": "Ubah"}, maker...); r.Status != 200 {
			t.Errorf("maker change with approval off: %d", r.Status)
		}
	})

	t.Run("PD17 quality: coverage, buildings, units, people without a path, changes by source (report from LPT- reasons)", func(t *testing.T) {
		ob := newOrg(t)
		lone := dirPerson(t, "Sendiri "+tag("Tanpa"), ob.pAsst)
		x := newExt(t, bc, nil)
		must(t, call(t, "PUT", extBase+"/"+x.str("code"), map[string]any{"room": "R1", "changeReason": "LPT-2026-00001 dari Sari"}), 200)
		if h := history(t, x.str("code")); h[0]["source"] != "report" {
			t.Errorf("source %v", h[0]["source"])
		}
		q := must(t, call(t, "GET", pdBase+"/quality?days=30", nil), 200).Obj
		if q["people"].(float64) < 1 || q["reachable"].(float64) > q["people"].(float64) || q["own"].(float64) > q["reachable"].(float64) ||
			q["changes"].(map[string]any)["report"].(float64) < 1 || q["days"] != 30.0 {
			t.Errorf("totals %v %v %v %v", q["people"], q["reachable"], q["own"], q["changes"])
		}
		named := false
		for _, p := range q["noPath"].([]any) {
			named = named || p.(map[string]any)["code"] == lone
		}
		if !named {
			t.Error("a person without a path is not listed")
		}
		var b map[string]any
		for _, x := range q["buildings"].([]any) {
			if x.(map[string]any)["code"] == bc {
				b = x.(map[string]any)
			}
		}
		if b == nil || b["active"].(float64) < 1 || b["unheld"].(float64) < 1 {
			t.Errorf("building %v", b)
		}
		if r := call(t, "GET", pdBase+"/quality?days=0", nil); r.Status != 422 {
			t.Errorf("days 0: %d", r.Status)
		}
		if r := call(t, "GET", pdBase+"/quality", nil, "X-Act-Grants", "phone.directory=read"); r.Status != 403 {
			t.Errorf("without phone.report: %d", r.Status)
		}
		c := must(t, call(t, "GET", pdBase+"/context", nil), 200).Obj
		if c["verifyMonths"] != 6.0 {
			t.Errorf("verifyMonths %v", c["verifyMonths"])
		}
	})

	t.Run("PD18 a system's numbering: allowed leading digits; direct outside numbers (DID) on cards and hits", func(t *testing.T) {
		b1 := phBuilding(t, nil).str("code")
		sys := must(t, call(t, "POST", psysBase, map[string]any{"name": tag("PBX Makassar "), "buildingCodes": []string{b1}, "extPrefixes": "3; 3, 4",
			"didPrefix": "+62 411 55", "mainNumber": "+62 411 555200"}), 201)
		if sys.str("extPrefixes") != "3, 4" || sys.str("didPrefix") != "+62 411 55" {
			t.Errorf("system %s", trunc(sys.Raw))
		}
		if r := call(t, "POST", extBase, map[string]any{"number": "2999", "buildingCode": b1}); r.Status != 422 || !strings.Contains(r.problem("number"), "diawali 3 atau 4") {
			t.Errorf("wrong prefix %d %s", r.Status, r.Raw)
		}
		num := fmt.Sprintf("3%03d", phSeq.Add(1)%1000)
		x := newExt(t, b1, map[string]any{"number": num, "orgUnitCode": newOrg(t).b.u})
		c := must(t, call(t, "GET", pdBase+"/extensions/"+x.str("code"), nil), 200).Obj
		if c["outsideNumber"] != "+62 411 55"+num {
			t.Errorf("outside %v", c["outsideNumber"])
		}
		if h := hitOf(search(t, num, "kind=extension"), "extension", x.str("code")); h == nil || h["outsideNumber"] != "+62 411 55"+num {
			t.Errorf("hit %v", h)
		}
		for _, bad := range []map[string]any{{"extPrefixes": "a"}, {"extPrefixes": "1234"}, {"didPrefix": "abc"}} {
			if r := call(t, "PUT", psysBase+"/"+sys.str("code"), bad); r.Status != 422 {
				t.Errorf("%v: %d", bad, r.Status)
			}
		}
	})

	t.Run("PD19 a building administrator keeps the extensions and Kontak Layanan of their buildings only", func(t *testing.T) {
		mine, other := phBuilding(t, nil).str("code"), phBuilding(t, nil).str("code")
		emp := newEmployee(t)
		empID := must(t, call(t, "GET", emBase+"/"+emp, nil), 200).str("id")
		must(t, call(t, "POST", psysBase, map[string]any{"name": tag("PBX Gedung "), "buildingCodes": []string{mine, other},
			"admins": []map[string]any{{"employeeCode": emp, "buildingCode": mine}}}), 201)
		as := []string{"X-Employee-ID", empID, "X-Act-Grants", "pm.phoneExtension=read,create,update,delete;pm.serviceContact=read,create,update,delete;pm.directoryException=read"}
		sc := must(t, call(t, "GET", pdBase+"/my-scope", nil, as...), 200).Obj
		if sc["central"] != false || len(sc["buildings"].([]any)) != 1 || sc["buildings"].([]any)[0].(map[string]any)["code"] != mine {
			t.Fatalf("scope %v", sc)
		}
		ok := must(t, call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": mine}, as...), 201)
		if r := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": other}, as...); r.Status != 403 || r.str("code") != "OUT_OF_SCOPE" {
			t.Errorf("other building create %d %s", r.Status, r.Raw)
		}
		theirs := newExt(t, other, nil)
		if r := call(t, "PUT", extBase+"/"+theirs.str("code"), map[string]any{"room": "x"}, as...); r.Status != 403 {
			t.Errorf("other building update %d", r.Status)
		}
		if r := call(t, "PUT", extBase+"/"+ok.str("code"), map[string]any{"buildingCode": other}, as...); r.Status != 403 {
			t.Errorf("moving into another building %d", r.Status)
		}
		if r := call(t, "DELETE", extBase+"/"+theirs.str("code"), nil, as...); r.Status != 403 {
			t.Errorf("other building delete %d", r.Status)
		}
		must(t, call(t, "PUT", extBase+"/"+ok.str("code"), map[string]any{"room": "Ruang Admin"}, as...), 200)
		must(t, call(t, "POST", scBase, map[string]any{"name": tag("Helpdesk Gedung "), "category": "helpdesk", "buildingCode": mine}, as...), 201)
		if r := call(t, "POST", scBase, map[string]any{"name": tag("Helpdesk Semua "), "category": "helpdesk"}, as...); r.Status != 403 || !strings.Contains(r.str("message"), "semua gedung") {
			t.Errorf("every-building contact %d %s", r.Status, r.Raw)
		}
		rv := must(t, call(t, "GET", pdBase+"/review", nil, append(as[:2:2], "X-Act-Grants", "pm.phoneExtension=read,update")...), 200).Obj
		for _, it := range rv["items"].([]any) {
			if it.(map[string]any)["buildingCode"] != mine {
				t.Errorf("review item of another building: %v", it)
			}
		}
		c := must(t, call(t, "GET", pdBase+"/context", nil, append(as[:2:2], "X-Act-Grants", "phone.directory=read;pm.phoneExtension=read,update")...), 200).Obj
		if c["scope"].(map[string]any)["central"] != false {
			t.Errorf("context scope %v", c["scope"])
		}
	})

	t.Run("PD20 a Pengelola of the whole system keeps all its buildings; without an assignment nothing; central keeps all", func(t *testing.T) {
		b1, b2 := phBuilding(t, nil).str("code"), phBuilding(t, nil).str("code")
		emp := newEmployee(t)
		empID := must(t, call(t, "GET", emBase+"/"+emp, nil), 200).str("id")
		must(t, call(t, "POST", psysBase, map[string]any{"name": tag("PBX Wilayah "), "buildingCodes": []string{b1, b2},
			"admins": []map[string]any{{"employeeCode": emp}}}), 201)
		grants := "pm.phoneExtension=read,create,update"
		sc := must(t, call(t, "GET", pdBase+"/my-scope", nil, "X-Employee-ID", empID, "X-Act-Grants", grants), 200).Obj
		if len(sc["buildings"].([]any)) != 2 {
			t.Errorf("whole system %v", sc)
		}
		stranger := must(t, call(t, "GET", emBase+"/"+newEmployee(t), nil), 200).str("id")
		if r := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": b1}, "X-Employee-ID", stranger, "X-Act-Grants", grants); r.Status != 403 ||
			!strings.Contains(r.str("message"), "belum ditugaskan") {
			t.Errorf("unassigned %d %s", r.Status, r.Raw)
		}
		if sc := must(t, call(t, "GET", pdBase+"/my-scope", nil, "X-Act-Grants", grants+";pm.phoneSystem=read,update"), 200).Obj; sc["central"] != true {
			t.Errorf("central %v", sc)
		}
	})

	t.Run("PD21 other modules read the extension of a reception post (Buku Tamu) or a meeting room (Meeting Room)", func(t *testing.T) {
		pb := phBuilding(t, nil).str("code")
		post := newPost(t, pb, nil)
		x := newExt(t, pb, map[string]any{"receptionPostCode": post.str("code")})
		l := must(t, call(t, "GET", pdBase+"/places/post/"+strings.ToLower(post.str("code")), nil), 200).Obj
		if l["number"] != x.str("number") || len(l["reaches"].([]any)) != 1 {
			t.Errorf("post line %v", l)
		}
		if r := call(t, "GET", pdBase+"/places/room/"+post.str("code"), nil); r.Status != 404 {
			t.Errorf("a post as a room: %d", r.Status)
		}
		if r := call(t, "GET", pdBase+"/places/robot/X", nil); r.Status != 404 {
			t.Errorf("bad kind %d", r.Status)
		}
	})

	t.Run("PD22 PBX reconciliation: CSV or Excel; missing, unknown, spare in use; review items; registration on cards", func(t *testing.T) {
		b := phBuilding(t, nil).str("code")
		sys := must(t, call(t, "POST", psysBase, map[string]any{"name": tag("PBX Rekon "), "buildingCodes": []string{b}}), 201).str("code")
		u := newOrg(t).b.u
		inBoth := newExt(t, b, map[string]any{"orgUnitCode": u})
		onlyReg := newExt(t, b, map[string]any{"orgUnitCode": u})
		spare := newExt(t, b, map[string]any{"lineStatus": "spare"})
		unknown := nextExt()
		csv := "Extension;Display Name;Status\n" + inBoth.str("number") + ";Kebun;registered\n" + spare.str("number") + ";Ruang kosong;online\n" + unknown + ";Fax lama;offline\n"
		rep := must(t, call(t, "POST", "/pm/phone-pbx/"+sys+"?name=ekspor.csv", csv), 201).Obj
		num := func(k string) []string {
			var out []string
			for _, x := range rep[k].([]any) {
				out = append(out, x.(map[string]any)["number"].(string))
			}
			return out
		}
		if fmt.Sprint(num("missing")) != "["+onlyReg.str("number")+"]" || fmt.Sprint(num("unknown")) != "["+unknown+"]" ||
			fmt.Sprint(num("spare")) != "["+spare.str("number")+"]" || rep["matched"] != 2.0 || rep["rows"] != 3.0 || rep["fileName"] != "ekspor.csv" {
			t.Errorf("report %v", rep)
		}
		if l := must(t, call(t, "GET", pdBase+"/extensions/"+inBoth.str("code"), nil), 200).Obj; l["pbx"] == nil || l["pbx"].(map[string]any)["status"] != "registered" {
			t.Errorf("card pbx %v", l["pbx"])
		}
		if !reviewHas(t, "pbx_missing", onlyReg.str("code"), "") {
			t.Error("missing not in review")
		}
		found := false
		for _, it := range review(t)["items"].([]any) {
			m := it.(map[string]any)
			found = found || m["kind"] == "pbx_unknown" && m["number"] == unknown
		}
		if !found {
			t.Error("unknown not in review")
		}
		// Fixing the register clears it: the number unknown to the register is added.
		newExt(t, b, map[string]any{"number": unknown, "orgUnitCode": u})
		again := must(t, call(t, "GET", "/pm/phone-pbx/"+sys, nil), 200).Obj
		if len(again["unknown"].([]any)) != 0 {
			t.Errorf("unknown after fixing %v", again["unknown"])
		}
		// Excel works the same; Nomor heading.
		f := excelize.NewFile()
		f.SetSheetRow("Sheet1", "A1", &[]any{"Nomor", "Nama"})
		f.SetSheetRow("Sheet1", "A2", &[]any{inBoth.str("number"), "Kebun"})
		var buf bytes.Buffer
		_ = f.Write(&buf)
		x := must(t, call(t, "POST", "/pm/phone-pbx/"+sys+"?name=ekspor.xlsx", buf.Bytes()), 201).Obj
		if x["rows"] != 1.0 || len(x["missing"].([]any)) != 2 {
			t.Errorf("xlsx %v", x)
		}
		if l := must(t, call(t, "GET", pdBase+"/extensions/"+inBoth.str("code"), nil), 200).Obj; l["pbx"] != nil {
			t.Errorf("a file without status still shows one: %v", l["pbx"])
		}
	})

	t.Run("PD23 refused files and rights; an old file shows no registration status", func(t *testing.T) {
		b := phBuilding(t, nil).str("code")
		sys := must(t, call(t, "POST", psysBase, map[string]any{"name": tag("PBX Lama "), "buildingCodes": []string{b}}), 201).str("code")
		for body, want := range map[string]string{
			"Nama,Device\nA,B\n": "Kolom nomor", "Nomor\n12ab\n": "bukan nomor", "Nomor\n2001\n2001\n": "sudah ada", "Nomor\n": "kosong",
		} {
			r := call(t, "POST", "/pm/phone-pbx/"+sys, body)
			if r.Status != 422 || !strings.Contains(r.problem("file"), want) {
				t.Errorf("%q: %d %s", body, r.Status, r.Raw)
			}
		}
		if r := call(t, "POST", "/pm/phone-pbx/"+sys, "Nomor\n2001\n", "X-Act-Grants", "pm.phoneExtension=read,update,upload"); r.Status != 403 {
			t.Errorf("not central: %d", r.Status)
		}
		if r := call(t, "POST", "/pm/phone-pbx/NOPE", "Nomor\n2001\n"); r.Status != 404 {
			t.Errorf("unknown system: %d", r.Status)
		}
		x := newExt(t, b, map[string]any{"orgUnitCode": newOrg(t).b.u})
		must(t, call(t, "POST", "/pm/phone-pbx/"+sys, "Nomor,Status\n"+x.str("number")+",registered\n"), 201)
		if _, err := owner.Exec(context.Background(), `UPDATE pm.phone_pbx_upload SET uploaded_at = now() - interval '10 days'`); err != nil {
			t.Fatal(err)
		}
		if l := must(t, call(t, "GET", pdBase+"/extensions/"+x.str("code"), nil), 200).Obj; l["pbx"] != nil {
			t.Errorf("a 10-day-old file still shows a status: %v", l["pbx"])
		}
	})
}
