//go:build e2e

// Where a caller stands in the organisation (GET /pm/org/me, from the token's emp and ou claims, here the headers
// X-Employee-ID and X-Org-Scope), the unit tree for filters (GET /pm/org/units), and Grup Kalender
// (/pm/masters/calendar-groups). Positive, negative and stress.
package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const cgBase = "/pm/masters/calendar-groups"

// person is an employee with their id (the token's emp claim) and code.
type person struct{ id, code string }

func newPerson(t testing.TB) person {
	t.Helper()
	code := newEmployee(t)
	return person{must(t, call(t, "GET", emBase+"/"+code, nil), 200).str("id"), code}
}

func place(t testing.TB, emp, scope string) resp {
	t.Helper()
	return must(t, call(t, "GET", "/pm/org/me", nil, "X-Employee-ID", emp, "X-Org-Scope", scope), 200)
}

func orgCodes(r resp, k string) []string {
	var out []string
	for _, x := range r.Obj[k].([]any) {
		out = append(out, x.(string))
	}
	return out
}

func has(xs []string, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(xs, w) {
			return false
		}
	}
	return true
}

func TestOrgPlacePositive(t *testing.T) {
	o := newOrg(t)
	dir, head, asst, acting := newPerson(t), newPerson(t), newPerson(t), newPerson(t)
	must(t, call(t, "PUT", psBase+"/"+o.pDirector, map[string]any{"holderEmployeeCode": dir.code}), 200)
	must(t, call(t, "PUT", psBase+"/"+o.pHead, map[string]any{"holderEmployeeCode": head.code, "actingEmployeeCode": acting.code}), 200)
	must(t, call(t, "PUT", psBase+"/"+o.pAsst, map[string]any{"holderEmployeeCode": asst.code}), 200)
	b := o.b

	t.Run("OC01 a director heads the company and manages every unit below it", func(t *testing.T) {
		p := place(t, dir.id, "")
		if e := p.Obj["employee"].(map[string]any); e["code"] != dir.code {
			t.Errorf("employee %s", trunc(p.Raw))
		}
		if !slices.Equal(orgCodes(p, "units"), []string{b.c}) || !has(orgCodes(p, "memberOf"), b.c, b.w, b.r, b.g) || has(orgCodes(p, "memberOf"), b.u) {
			t.Errorf("member %s", trunc(p.Raw))
		}
		if !slices.Equal(orgCodes(p, "heads"), []string{b.c}) || !has(orgCodes(p, "manages"), b.c, b.u) || has(orgCodes(p, "manages"), b.w) {
			t.Errorf("heads %s", trunc(p.Raw))
		}
	})
	t.Run("OC02 an assistant works in the estate and heads nothing; an acting head heads it too", func(t *testing.T) {
		p := place(t, asst.id, "")
		if !slices.Equal(orgCodes(p, "units"), []string{b.u}) || !has(orgCodes(p, "memberOf"), b.u, b.c, b.g) || len(orgCodes(p, "heads")) != 0 || len(orgCodes(p, "manages")) != 0 {
			t.Errorf("assistant %s", trunc(p.Raw))
		}
		for _, x := range []person{head, acting} {
			if p := place(t, x.id, ""); !slices.Equal(orgCodes(p, "heads"), []string{b.u}) || !slices.Equal(orgCodes(p, "manages"), []string{b.u}) {
				t.Errorf("head %s", trunc(p.Raw))
			}
		}
	})
	t.Run("OC03 the organisation scope of the account adds its unit and every unit below", func(t *testing.T) {
		p := place(t, asst.id, b.w)
		if !has(orgCodes(p, "scope"), b.w, b.c, b.u) || has(orgCodes(p, "scope"), b.r) || p.Obj["scopeAll"] != false {
			t.Errorf("scope %s", trunc(p.Raw))
		}
		if p := place(t, "", "*"); p.Obj["scopeAll"] != true || p.Obj["employee"] != nil || len(orgCodes(p, "units")) != 0 {
			t.Errorf("all %s", trunc(p.Raw))
		}
		if p := place(t, "", "MUO999999"); len(orgCodes(p, "scope")) != 0 {
			t.Errorf("unknown scope %s", trunc(p.Raw))
		}
	})
	t.Run("OC04 groups: members see them in their place; the master keeps the members in order", func(t *testing.T) {
		g := must(t, call(t, "POST", cgBase, map[string]any{"name": fmt.Sprintf("Tim Proyek %s", b.u), "memberCodes": []string{asst.code, dir.code}}), 201)
		if !genCodeOf("MGK").MatchString(g.str("code")) || len(g.Obj["members"].([]any)) != 2 || g.Obj["memberCodes"].([]any)[0] != asst.code {
			t.Fatalf("group %s", trunc(g.Raw))
		}
		if gl := place(t, asst.id, "").Obj["groupList"].([]any); len(gl) != 1 || gl[0].(map[string]any)["name"] != g.str("name") {
			t.Errorf("group list %v", gl)
		}
		if !has(orgCodes(place(t, asst.id, ""), "groups"), g.str("code")) || !has(orgCodes(place(t, dir.id, ""), "groups"), g.str("code")) || has(orgCodes(place(t, head.id, ""), "groups"), g.str("code")) {
			t.Errorf("groups")
		}
		u := must(t, call(t, "PUT", cgBase+"/"+g.str("code"), map[string]any{"memberCodes": []string{dir.code}, "version": g.Obj["version"]}), 200)
		if len(u.Obj["members"].([]any)) != 1 || has(orgCodes(place(t, asst.id, ""), "groups"), g.str("code")) {
			t.Errorf("after change %s", trunc(u.Raw))
		}
		must(t, call(t, "PUT", cgBase+"/"+g.str("code"), map[string]any{"active": false}), 200)
		if has(orgCodes(place(t, dir.id, ""), "groups"), g.str("code")) {
			t.Errorf("inactive group still in place")
		}
	})
	t.Run("OC07 the people of a unit (and below) and of a group, to invite them at once", func(t *testing.T) {
		ppl := func(q string) []string {
			var out []string
			for _, x := range must(t, call(t, "GET", "/pm/org/people?"+q, nil), 200).List {
				out = append(out, x["code"].(string))
			}
			return out
		}
		if got := ppl("unit=" + b.c); !has(got, dir.code, head.code, acting.code, asst.code) {
			t.Errorf("company and below %v", got)
		}
		if got := ppl("unit=" + b.u); has(got, dir.code) || !has(got, asst.code) {
			t.Errorf("estate %v", got)
		}
		g := must(t, call(t, "POST", cgBase, map[string]any{"name": fmt.Sprintf("Undangan %s", b.u), "memberCodes": []string{head.code, asst.code}}), 201)
		if got := ppl("group=" + g.str("code")); len(got) != 2 || got[0] != head.code {
			t.Errorf("group %v", got)
		}
		for _, q := range []string{"", "unit=" + b.u + "&group=" + g.str("code")} {
			if x := call(t, "GET", "/pm/org/people?"+q, nil); x.Status != 422 {
				t.Errorf("%q: %d", q, x.Status)
			}
		}
	})
	t.Run("OC05 the unit tree for filters: every active unit with its parent and level", func(t *testing.T) {
		list := must(t, call(t, "GET", "/pm/org/units", nil), 200).List
		var est map[string]any
		for _, x := range list {
			if x["code"] == b.u {
				est = x
			}
		}
		if est == nil || est["parentCode"] != b.c || est["levelCode"] != "unit" || est["levelName"] == "" {
			t.Errorf("unit %v", est)
		}
	})
	t.Run("OC06 Excel: a group with members by code, NIK or name", func(t *testing.T) {
		nik := must(t, call(t, "GET", emBase+"/"+head.code, nil), 200).str("nik")
		x := upload(t, cgBase, true, []any{"Kode", "Nama Grup", "Anggota"}, []any{"", fmt.Sprintf("Panitia %s", b.u), dir.code + ", " + nik})
		if x.Obj["committed"] != true {
			t.Fatalf("upload %s", trunc(x.Raw))
		}
		g := must(t, call(t, "GET", cgBase+"/"+rowCode(x, 0), nil), 200)
		if c := g.Obj["memberCodes"].([]any); len(c) != 2 || c[1] != head.code {
			t.Errorf("members %s", trunc(g.Raw))
		}
	})
}

func TestOrgPlaceNegative(t *testing.T) {
	t.Run("OC20 a group needs members that exist, and a name of its own", func(t *testing.T) {
		p := newPerson(t)
		n := fmt.Sprintf("Unik %d", calSeq.Add(1))
		must(t, call(t, "POST", cgBase, map[string]any{"name": n, "memberCodes": []string{p.code}}), 201)
		for _, c := range []struct {
			body  map[string]any
			field string
		}{
			{map[string]any{"name": "Kosong"}, "memberCodes"},
			{map[string]any{"name": "Kosong", "memberCodes": []string{}}, "memberCodes"},
			{map[string]any{"name": "Asing", "memberCodes": []string{"MKY9999"}}, "memberCodes"},
			{map[string]any{"name": strings.ToUpper(n), "memberCodes": []string{p.code}}, "name"},
			{map[string]any{"name": "Format", "memberCodes": "MKY0001"}, "memberCodes"},
		} {
			if x := call(t, "POST", cgBase, c.body); !want(t, x, 422) || x.problem(c.field) == "" {
				t.Errorf("%v: %s", c.body, trunc(x.Raw))
			}
		}
		// A member of a group cannot be deleted (take them out first, or deactivate them).
		if x := call(t, "DELETE", emBase+"/"+p.code, nil); x.Status != 409 || !strings.Contains(x.str("message"), "grup kalender") {
			t.Errorf("delete member %d %s", x.Status, trunc(x.Raw))
		}
	})
	t.Run("OC21 a place for an id that is no employee is empty, not an error", func(t *testing.T) {
		if p := place(t, "00000000-0000-7000-8000-00000000dead", ""); p.Obj["employee"] != nil || len(orgCodes(p, "units")) != 0 {
			t.Errorf("unknown employee %s", trunc(p.Raw))
		}
	})
}

func TestOrgPlaceStress(t *testing.T) {
	t.Run("OC40 the place of 40 callers at once", func(t *testing.T) {
		o := newOrg(t)
		e := newPerson(t)
		must(t, call(t, "PUT", psBase+"/"+o.pDirector, map[string]any{"holderEmployeeCode": e.code}), 200)
		parallel(40, 10, func(i int) {
			x := call(t, "GET", "/pm/org/me", nil, "X-Employee-ID", e.id)
			if x.Status != 200 || len(x.Obj["manages"].([]any)) < 2 {
				t.Errorf("status %d %s", x.Status, trunc(x.Raw))
			}
		})
	})
}
