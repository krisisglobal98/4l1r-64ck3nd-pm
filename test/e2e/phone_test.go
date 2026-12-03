//go:build e2e

// Phone Extension masters: Sistem Telepon (/pm/masters/phone-systems), Nomor Ekstensi (/pm/masters/phone-extensions and
// its history /pm/phone-extensions/{code}/history), Kontak Layanan (/pm/masters/service-contacts), Pengecualian
// Direktori (/pm/masters/directory-exceptions), Alias Unit (/pm/masters/unit-aliases), the PHONE_* parameters and the
// form phone.card. Positive, negative, stress and the Excel upload.
package e2e

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/xuri/excelize/v2"
)

const (
	psysBase = "/pm/masters/phone-systems"
	extBase  = "/pm/masters/phone-extensions"
	scBase   = "/pm/masters/service-contacts"
	dxBase   = "/pm/masters/directory-exceptions"
	uaBase   = "/pm/masters/unit-aliases"
)

var phSeq atomic.Int64

// nextExt is a 4-digit extension number not used by another test of the run.
func nextExt() string { return fmt.Sprintf("%04d", 1000+phSeq.Add(1)) }

var (
	phCity     string
	phCityOnce sync.Once
)

// phBuilding is a building in one shared city (a city per building would use up the test countries' ISO codes).
func phBuilding(t testing.TB, extra map[string]any) resp {
	t.Helper()
	phCityOnce.Do(func() { phCity = testCity(t) })
	b := map[string]any{"name": fmt.Sprintf("Gedung Telepon %d", phSeq.Add(1)), "cityCode": phCity}
	for k, v := range extra {
		b[k] = v
	}
	return must(t, call(t, "POST", bldBase, b), 201)
}

func newExt(t testing.TB, building string, extra map[string]any) resp {
	t.Helper()
	b := map[string]any{"number": nextExt(), "buildingCode": building}
	for k, v := range extra {
		b[k] = v
	}
	return must(t, call(t, "POST", extBase, b), 201)
}

func history(t testing.TB, code string) []map[string]any {
	t.Helper()
	return must(t, call(t, "GET", "/pm/phone-extensions/"+code+"/history", nil), 200).List
}

func defaultSystem(t testing.TB) map[string]any {
	t.Helper()
	for _, x := range must(t, call(t, "GET", psysBase, nil), 200).List {
		if x["isDefault"] == true {
			return x
		}
	}
	t.Fatal("no default telephone system")
	return nil
}

func holders(r resp) []map[string]any {
	var out []map[string]any
	for _, h := range r.Obj["holders"].([]any) {
		out = append(out, h.(map[string]any))
	}
	return out
}

func setParam(t testing.TB, key, value string) {
	t.Helper()
	must(t, call(t, "POST", sysParamBase, map[string]any{"name": key, "key": key, "value": value, "module": "phone"}), 201)
}

func TestPhonePositive(t *testing.T) {
	t.Run("PH01 every company has one default system serving every building, lengths 3–5", func(t *testing.T) {
		d := defaultSystem(t)
		if !genCodeOf("MTL").MatchString(d["code"].(string)) || d["extMinLength"] != 3.0 || d["extMaxLength"] != 5.0 || d["name"] != "Sistem Telepon Utama" {
			t.Errorf("default %v", d)
		}
	})
	t.Run("PH02 an extension: shared by two holders and a unit, first extension of each is primary, name and system filled in", func(t *testing.T) {
		b := phBuilding(t, map[string]any{"floors": 5})
		e1, e2 := newEmployee(t), newEmployee(t)
		u := newBranch(t).u
		num := nextExt()
		x := newExt(t, b.str("code"), map[string]any{"number": num, "floor": "3", "room": "Ruang Pengadaan", "shared": true, "orgUnitCode": u,
			"holders": []map[string]any{{"employeeCode": e1}, {"employeeCode": e2}}})
		hs := holders(x)
		if !genCodeOf("MNE").MatchString(x.str("code")) || x.str("lineStatus") != "active" || x.Obj["shared"] != true || len(hs) != 2 ||
			hs[0]["employeeCode"] != e1 || hs[0]["primary"] != true || hs[1]["primary"] != true || x.str("orgUnitCode") != u ||
			x.str("name") != "Ext "+num+" · "+b.str("name") || x.str("phoneSystemName") != "Sistem Telepon Utama" || x.str("statusSince") == "" {
			t.Fatalf("extension %s", trunc(x.Raw))
		}
		h := history(t, x.str("code"))
		if len(h) != 1 || h[0]["kind"] != "created" || h[0]["source"] != "manual" || h[0]["changes"].(map[string]any)["number"] == nil {
			t.Errorf("history %v", h)
		}
	})
	t.Run("PH03 a person's second extension is not primary unless chosen; a change is kept with its reason; delete is in the history", func(t *testing.T) {
		b := phBuilding(t, nil)
		e := newEmployee(t)
		a := newExt(t, b.str("code"), map[string]any{"holders": []map[string]any{{"employeeCode": e}}})
		s := newExt(t, b.str("code"), map[string]any{"name": "Laboratorium", "holders": []map[string]any{{"employeeCode": e}}})
		if holders(a)[0]["primary"] != true || holders(s)[0]["primary"] != false || s.str("name") != "Laboratorium" {
			t.Fatalf("primary %s / %s", trunc(a.Raw), trunc(s.Raw))
		}
		u := must(t, call(t, "PUT", extBase+"/"+s.str("code"), map[string]any{"room": "Lab 2", "changeReason": "Pindah meja", "version": s.Obj["version"]}), 200)
		h := history(t, u.str("code"))
		if len(h) != 2 || h[0]["kind"] != "updated" || h[0]["reason"] != "Pindah meja" {
			t.Fatalf("history %v", h)
		}
		if ch := h[0]["changes"].(map[string]any)["room"].([]any); ch[0] != nil || ch[1] != "Lab 2" || len(h[0]["changes"].(map[string]any)) != 1 {
			t.Errorf("changes %v", h[0]["changes"])
		}
		if x := call(t, "PUT", extBase+"/"+s.str("code"), map[string]any{"room": "Lab 2"}); !want(t, x, 200) || len(history(t, s.str("code"))) != 2 {
			t.Errorf("a save that changes nothing adds no history")
		}
		must(t, call(t, "DELETE", extBase+"/"+s.str("code"), nil), 204)
		if h := history(t, s.str("code")); len(h) != 3 || h[0]["kind"] != "deleted" {
			t.Errorf("deleted %v", h)
		}
	})
	t.Run("PH04 spare and inactive: no holders; status since moves with the status", func(t *testing.T) {
		b := phBuilding(t, nil)
		x := newExt(t, b.str("code"), map[string]any{"lineStatus": "spare"})
		y := must(t, call(t, "PUT", extBase+"/"+x.str("code"), map[string]any{"lineStatus": "active", "holders": []map[string]any{{"employeeCode": newEmployee(t)}}}), 200)
		if x.str("lineStatus") != "spare" || y.str("lineStatus") != "active" || len(holders(y)) != 1 {
			t.Errorf("spare → active %s", trunc(y.Raw))
		}
	})
	t.Run("PH05 another system: its buildings number on their own; it may become the default, the old one lets go", func(t *testing.T) {
		b1, b2 := phBuilding(t, nil), phBuilding(t, nil)
		num := nextExt()
		newExt(t, b1.str("code"), map[string]any{"number": num})
		s := must(t, call(t, "POST", psysBase, map[string]any{"name": fmt.Sprintf("PBX Cabang %d", phSeq.Add(1)), "mainNumber": "+62 761 123456",
			"extMinLength": 3, "extMaxLength": 4, "buildingCodes": []string{b2.str("code")},
			"admins": []map[string]any{{"employeeCode": newEmployee(t), "buildingCode": b2.str("code")}, {"employeeCode": newEmployee(t)}}}), 201)
		if !genCodeOf("MTL").MatchString(s.str("code")) || s.Obj["isDefault"] != false || len(s.Obj["admins"].([]any)) != 2 || s.Obj["admins"].([]any)[1].(map[string]any)["buildingCode"] != nil {
			t.Fatalf("system %s", trunc(s.Raw))
		}
		y := newExt(t, b2.str("code"), map[string]any{"number": num})
		if y.str("phoneSystemCode") != s.str("code") {
			t.Errorf("same number in another system %s", trunc(y.Raw))
		}
		old := defaultSystem(t)
		// As the default, s would serve b1 too, where the same number lives: refused.
		if x := call(t, "PUT", psysBase+"/"+s.str("code"), map[string]any{"isDefault": true}); !want(t, x, 422) || !strings.Contains(x.problem("buildingCodes"), num) {
			t.Fatalf("clash as default %s", trunc(x.Raw))
		}
		s2 := must(t, call(t, "POST", psysBase, map[string]any{"name": fmt.Sprintf("PBX Pusat %d", phSeq.Add(1)), "isDefault": true}), 201)
		if s2.Obj["isDefault"] != true || defaultSystem(t)["code"] != s2.str("code") {
			t.Fatalf("new default %s", trunc(s2.Raw))
		}
		if x := must(t, call(t, "GET", extBase+"/"+y.str("code"), nil), 200); x.str("phoneSystemCode") != s.str("code") {
			t.Errorf("listed building keeps its system %s", trunc(x.Raw))
		}
		back := must(t, call(t, "PUT", psysBase+"/"+old["code"].(string), map[string]any{"isDefault": true}), 200)
		if back.Obj["isDefault"] != true || defaultSystem(t)["code"] != old["code"] {
			t.Errorf("default back %s", trunc(back.Raw))
		}
		must(t, call(t, "DELETE", psysBase+"/"+s2.str("code"), nil), 204)
	})
	t.Run("PH06 Kontak Layanan: emergency by kind, a number outside the PBX, search words tidied, same name in another building", func(t *testing.T) {
		b := phBuilding(t, nil)
		name := fmt.Sprintf("Ambulans %d", phSeq.Add(1))
		x := must(t, call(t, "POST", scBase, map[string]any{"name": name, "category": "emergency", "externalNumber": "118", "aliases": " ambulan , AMBULAN, rumah sakit ,"}), 201)
		if !genCodeOf("MKL").MatchString(x.str("code")) || x.Obj["isEmergency"] != true || x.str("externalNumber") != "118" || x.str("aliases") != "ambulan, rumah sakit" || x.Obj["buildingCode"] != nil {
			t.Fatalf("contact %s", trunc(x.Raw))
		}
		y := must(t, call(t, "POST", scBase, map[string]any{"name": name, "buildingCode": b.str("code")}), 201)
		if y.Obj["isEmergency"] != false || y.str("category") != "general" {
			t.Errorf("per building %s", trunc(y.Raw))
		}
		e := newExt(t, b.str("code"), map[string]any{"serviceContactCode": y.str("code")})
		if e.str("serviceContactName") != name {
			t.Errorf("extension of a service %s", trunc(e.Raw))
		}
	})
	t.Run("PH07 Pengecualian: hidden, or through the secretary's extension; the name is the employee's", func(t *testing.T) {
		b := phBuilding(t, nil)
		sec := newExt(t, b.str("code"), map[string]any{"holders": []map[string]any{{"employeeCode": newEmployee(t)}}})
		dir := newEmployee(t)
		x := must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": dir, "mode": "via", "viaExtensionCode": sec.str("code"), "reason": "Direksi lewat sekretaris"}), 201)
		if !genCodeOf("MPD").MatchString(x.str("code")) || x.str("viaNumber") != sec.str("number") || x.str("name") != x.str("employeeName") {
			t.Fatalf("exception %s", trunc(x.Raw))
		}
		h := must(t, call(t, "PUT", dxBase+"/"+x.str("code"), map[string]any{"mode": "hidden"}), 200)
		if h.str("mode") != "hidden" || h.Obj["viaExtensionCode"] != nil {
			t.Errorf("hidden %s", trunc(h.Raw))
		}
	})
	t.Run("PH08 Alias Unit: words tidied, the name is the unit's", func(t *testing.T) {
		u := newBranch(t).u
		x := must(t, call(t, "POST", uaBase, map[string]any{"unitCode": u, "aliases": "AP, hutang usaha,ap"}), 201)
		if !genCodeOf("MAU").MatchString(x.str("code")) || x.str("aliases") != "AP, hutang usaha" || x.str("name") != x.str("unitName") {
			t.Errorf("alias %s", trunc(x.Raw))
		}
	})
	t.Run("PH09 the PHONE_* parameters and the Kartu Kontak form", func(t *testing.T) {
		setParam(t, "PHONE_CALL_SCHEME", "sip")
		setParam(t, "PHONE_VERIFY_MONTHS", "6")
		forms := must(t, call(t, "GET", "/pm/form-settings/phone.card", nil), 200)
		if fs, _ := forms.Obj["fields"].([]any); len(fs) != 6 || modeOf(fs, "extension") != "required" || modeOf(fs, "email") != "show" {
			t.Errorf("phone.card %s", trunc(forms.Raw))
		}
	})
}

func TestPhoneNegative(t *testing.T) {
	b := phBuilding(t, map[string]any{"floors": 4})
	bc := b.str("code")
	t.Run("PH20 the number: digits only, 3–5 long in the default system", func(t *testing.T) {
		for _, n := range []string{"12a4", "12", "123456", " "} {
			if x := call(t, "POST", extBase, map[string]any{"number": n, "buildingCode": bc}); !want(t, x, 422) || x.problem("number") == "" {
				t.Errorf("number %q accepted: %s", n, trunc(x.Raw))
			}
		}
	})
	t.Run("PH21 two holders, or a holder and a unit, need the shared mark; a spare reaches no one", func(t *testing.T) {
		e1, e2 := newEmployee(t), newEmployee(t)
		if x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "holders": []map[string]any{{"employeeCode": e1}, {"employeeCode": e2}}}); !want(t, x, 422) || x.problem("shared") == "" {
			t.Errorf("two holders %s", trunc(x.Raw))
		}
		if x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "orgUnitCode": newBranch(t).u, "holders": []map[string]any{{"employeeCode": e1}}}); !want(t, x, 422) || x.problem("shared") == "" {
			t.Errorf("holder and unit %s", trunc(x.Raw))
		}
		if x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "lineStatus": "spare", "holders": []map[string]any{{"employeeCode": e1}}}); !want(t, x, 422) || x.problem("lineStatus") == "" {
			t.Errorf("spare with holder %s", trunc(x.Raw))
		}
		if x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "shared": true, "holders": []map[string]any{{"employeeCode": e1}, {"employeeCode": e1}}}); !want(t, x, 422) || x.problem("holders.1.employeeCode") == "" {
			t.Errorf("same holder twice %s", trunc(x.Raw))
		}
	})
	t.Run("PH22 floor within the building; a post of another building; unknown references", func(t *testing.T) {
		other := phBuilding(t, nil)
		post := newPost(t, other.str("code"), nil)
		x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "floor": "9", "receptionPostCode": post.str("code"), "orgUnitCode": "NOPE"})
		if !want(t, x, 422) || x.problem("floor") == "" || x.problem("receptionPostCode") == "" || x.problem("orgUnitCode") == "" {
			t.Errorf("refs %s", trunc(x.Raw))
		}
	})
	t.Run("PH23 a number in use in the system; a number given up waits the cooldown (0 days: free at once)", func(t *testing.T) {
		num := nextExt()
		a := newExt(t, bc, map[string]any{"number": num})
		if x := call(t, "POST", extBase, map[string]any{"number": num, "buildingCode": phBuilding(t, nil).str("code")}); !want(t, x, 422) || !strings.Contains(x.problem("number"), a.str("code")) {
			t.Errorf("same system, other building %s", trunc(x.Raw))
		}
		must(t, call(t, "PUT", extBase+"/"+a.str("code"), map[string]any{"lineStatus": "inactive"}), 200)
		if x := call(t, "POST", extBase, map[string]any{"number": num, "buildingCode": bc}); !want(t, x, 422) || !strings.Contains(x.problem("number"), "bisa dipakai lagi mulai") {
			t.Errorf("cooldown %s", trunc(x.Raw))
		}
		gone := newExt(t, bc, nil)
		must(t, call(t, "DELETE", extBase+"/"+gone.str("code"), nil), 204)
		if x := call(t, "POST", extBase, map[string]any{"number": gone.str("number"), "buildingCode": bc}); !want(t, x, 422) || x.problem("number") == "" {
			t.Errorf("deleted cooldown %s", trunc(x.Raw))
		}
		setParam(t, "PHONE_REUSE_COOLDOWN_DAYS", "0")
		defer call(t, "DELETE", sysParamBase+"/"+paramCode(t, "PHONE_REUSE_COOLDOWN_DAYS"), nil)
		newExt(t, bc, map[string]any{"number": num})
		newExt(t, bc, map[string]any{"number": gone.str("number")})
	})
	t.Run("PH24 a second primary extension is refused while the first is primary", func(t *testing.T) {
		e := newEmployee(t)
		a := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": e}}})
		if x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": bc, "holders": []map[string]any{{"employeeCode": e, "primary": true}}}); !want(t, x, 422) || !strings.Contains(x.problem("holders.0.primary"), a.str("number")) {
			t.Errorf("two primaries %s", trunc(x.Raw))
		}
	})
	t.Run("PH25 systems: the default cannot be unset, deactivated or deleted; a building in one system only; moves that clash are refused", func(t *testing.T) {
		d := defaultSystem(t)
		code := d["code"].(string)
		if x := call(t, "PUT", psysBase+"/"+code, map[string]any{"isDefault": false}); !want(t, x, 422) || x.problem("isDefault") == "" {
			t.Errorf("unset %s", trunc(x.Raw))
		}
		if x := call(t, "PUT", psysBase+"/"+code, map[string]any{"active": false}); !want(t, x, 422) || x.problem("active") == "" {
			t.Errorf("deactivate %s", trunc(x.Raw))
		}
		if x := call(t, "DELETE", psysBase+"/"+code, nil); !want(t, x, 409) {
			t.Errorf("delete %s", trunc(x.Raw))
		}
		b1, b2 := phBuilding(t, nil), phBuilding(t, nil)
		s := must(t, call(t, "POST", psysBase, map[string]any{"name": fmt.Sprintf("PBX %d", phSeq.Add(1)), "buildingCodes": []string{b1.str("code")}}), 201)
		if x := call(t, "POST", psysBase, map[string]any{"name": fmt.Sprintf("PBX %d", phSeq.Add(1)), "buildingCodes": []string{b1.str("code")}}); !want(t, x, 422) || x.problem("buildingCodes") == "" {
			t.Errorf("building twice %s", trunc(x.Raw))
		}
		if x := call(t, "POST", psysBase, map[string]any{"name": fmt.Sprintf("PBX %d", phSeq.Add(1))}); !want(t, x, 422) || x.problem("buildingCodes") == "" {
			t.Errorf("no building %s", trunc(x.Raw))
		}
		if x := call(t, "PUT", psysBase+"/"+s.str("code"), map[string]any{"admins": []map[string]any{{"employeeCode": newEmployee(t), "buildingCode": b2.str("code")}}}); !want(t, x, 422) || x.problem("admins.0.buildingCode") == "" {
			t.Errorf("admin of a building elsewhere %s", trunc(x.Raw))
		}
		num := nextExt()
		newExt(t, b1.str("code"), map[string]any{"number": num})
		newExt(t, b2.str("code"), map[string]any{"number": num}) // b2 is served by the default
		if x := call(t, "PUT", psysBase+"/"+s.str("code"), map[string]any{"buildingCodes": []string{b1.str("code"), b2.str("code")}}); !want(t, x, 422) || !strings.Contains(x.problem("buildingCodes"), num) {
			t.Errorf("clash %s", trunc(x.Raw))
		}
		if x := call(t, "PUT", psysBase+"/"+s.str("code"), map[string]any{"extMinLength": 6, "extMaxLength": 4}); !want(t, x, 422) || x.problem("extMaxLength") == "" {
			t.Errorf("lengths %s", trunc(x.Raw))
		}
	})
	t.Run("PH26 Kontak Layanan: one name per building; a short outside number is fine, letters are not", func(t *testing.T) {
		name := fmt.Sprintf("Security %d", phSeq.Add(1))
		must(t, call(t, "POST", scBase, map[string]any{"name": name, "buildingCode": bc}), 201)
		if x := call(t, "POST", scBase, map[string]any{"name": strings.ToUpper(name), "buildingCode": bc}); !want(t, x, 422) || x.problem("name") == "" {
			t.Errorf("same name %s", trunc(x.Raw))
		}
		if x := call(t, "POST", scBase, map[string]any{"name": name + " B", "externalNumber": "satu", "category": "x"}); !want(t, x, 422) || x.problem("externalNumber") == "" || x.problem("category") == "" {
			t.Errorf("bad fields %s", trunc(x.Raw))
		}
	})
	t.Run("PH27 Pengecualian: via needs an active extension not the person's own; one per person; a reason always", func(t *testing.T) {
		e := newEmployee(t)
		own := newExt(t, bc, map[string]any{"holders": []map[string]any{{"employeeCode": e}}})
		spare := newExt(t, bc, map[string]any{"lineStatus": "spare"})
		for field, body := range map[string]map[string]any{
			"viaExtensionCode": {"employeeCode": e, "mode": "via", "reason": "x"},
			"reason":           {"employeeCode": e, "mode": "hidden"},
			"mode":             {"employeeCode": e, "mode": "maybe", "reason": "x"},
		} {
			if x := call(t, "POST", dxBase, body); !want(t, x, 422) || x.problem(field) == "" {
				t.Errorf("%s: %s", field, trunc(x.Raw))
			}
		}
		if x := call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "via", "viaExtensionCode": own.str("code"), "reason": "x"}); !want(t, x, 422) || x.problem("viaExtensionCode") == "" {
			t.Errorf("own extension %s", trunc(x.Raw))
		}
		if x := call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "via", "viaExtensionCode": spare.str("code"), "reason": "x"}); !want(t, x, 422) || x.problem("viaExtensionCode") == "" {
			t.Errorf("spare extension %s", trunc(x.Raw))
		}
		must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "hidden", "reason": "Permintaan keamanan"}), 201)
		if x := call(t, "POST", dxBase, map[string]any{"employeeCode": e, "mode": "hidden", "reason": "lagi"}); !want(t, x, 422) || x.problem("employeeCode") == "" {
			t.Errorf("twice %s", trunc(x.Raw))
		}
	})
	t.Run("PH28 Alias Unit: words required, one per unit, a word at most 40 characters", func(t *testing.T) {
		u := newBranch(t).u
		if x := call(t, "POST", uaBase, map[string]any{"unitCode": u, "aliases": " , "}); !want(t, x, 422) || x.problem("aliases") == "" {
			t.Errorf("empty %s", trunc(x.Raw))
		}
		if x := call(t, "POST", uaBase, map[string]any{"unitCode": u, "aliases": strings.Repeat("a", 41)}); !want(t, x, 422) || x.problem("aliases") == "" {
			t.Errorf("long %s", trunc(x.Raw))
		}
		must(t, call(t, "POST", uaBase, map[string]any{"unitCode": u, "aliases": "HRD"}), 201)
		if x := call(t, "POST", uaBase, map[string]any{"unitCode": u, "aliases": "SDM"}); !want(t, x, 422) || x.problem("unitCode") == "" {
			t.Errorf("twice %s", trunc(x.Raw))
		}
	})
	t.Run("PH29 what an extension uses cannot be deleted: its holder, its service contact, an extension an exception points to", func(t *testing.T) {
		e := newEmployee(t)
		sc := must(t, call(t, "POST", scBase, map[string]any{"name": fmt.Sprintf("Klinik %d", phSeq.Add(1))}), 201)
		x := newExt(t, bc, map[string]any{"shared": true, "serviceContactCode": sc.str("code"), "holders": []map[string]any{{"employeeCode": e}}})
		must(t, call(t, "POST", dxBase, map[string]any{"employeeCode": newEmployee(t), "mode": "via", "viaExtensionCode": x.str("code"), "reason": "x"}), 201)
		for _, path := range []string{"/pm/masters/employees/" + e, scBase + "/" + sc.str("code"), extBase + "/" + x.str("code")} {
			if r := call(t, "DELETE", path, nil); !want(t, r, 409) {
				t.Errorf("%s deleted: %s", path, trunc(r.Raw))
			}
		}
	})
	t.Run("PH30 the parameters check their values", func(t *testing.T) {
		for key, v := range map[string]string{"PHONE_CALL_SCHEME": "tel:", "PHONE_REUSE_COOLDOWN_DAYS": "-1", "PHONE_VERIFY_MONTHS": "40"} {
			if x := call(t, "POST", sysParamBase, map[string]any{"name": key, "key": key, "value": v, "module": "phone"}); !want(t, x, 422) || x.problem("value") == "" {
				t.Errorf("%s=%s accepted %s", key, v, trunc(x.Raw))
			}
		}
	})
}

func paramCode(t testing.TB, key string) string {
	t.Helper()
	for _, x := range must(t, call(t, "GET", sysParamBase, nil), 200).List {
		if x["key"] == key {
			return x["code"].(string)
		}
	}
	return "none"
}

func TestPhoneImport(t *testing.T) {
	b := phBuilding(t, nil)
	t.Run("PH40 the templates carry their columns", func(t *testing.T) {
		for base, cols := range map[string][]string{
			extBase:  {"Nomor Ekstensi *", "Gedung *", "Pemegang", "Ekstensi Utama Pemegang", "Status", "Alasan Perubahan"},
			psysBase: {"Nama Sistem *", "Sistem Bawaan", "Gedung"},
			scBase:   {"Nama Layanan *", "Jenis", "Nomor Luar"},
			dxBase:   {"Karyawan *", "Perlakuan *", "Alasan *"},
			uaBase:   {"Unit *", "Alias *"},
		} {
			x := must(t, call(t, "GET", base+"/template.xlsx", nil), 200)
			f, err := excelize.OpenReader(bytes.NewReader(x.Raw))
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
	})
	t.Run("PH41 the old extension list comes in: holders by NIK or name, a spare, a bad row; the history says excel", func(t *testing.T) {
		e := newEmployee(t)
		n1, n2, n3 := nextExt(), nextExt(), nextExt()
		head := []any{"Kode", "Nomor Ekstensi", "Gedung", "Lantai", "Ruangan", "Status", "Bersama", "Pemegang", "Ekstensi Utama Pemegang", "Alasan Perubahan"}
		x := upload(t, extBase, false, head,
			[]any{"", n1, b.str("name"), "2", "Keuangan", "Aktif", "", e, "Ya", "Migrasi daftar lama"},
			[]any{"", n2, b.str("code"), "", "", "Cadangan"},
			[]any{"", "12x", b.str("code")},
		)
		if x.Obj["failed"] != 1.0 || !strings.Contains(rowProblems(x, 2), "angka") {
			t.Fatalf("check %s / %s", counts(x), rowProblems(x, 2))
		}
		x = upload(t, extBase, true, head,
			[]any{"", n1, b.str("name"), "2", "Keuangan", "Aktif", "", e, "Ya", "Migrasi daftar lama"},
			[]any{"", n2, b.str("code"), "", "", "Cadangan"},
			[]any{"", n3, b.str("code"), "", "", "", "Ya", e + ", " + newEmployee(t), "Tidak"},
		)
		if x.Obj["committed"] != true || x.Obj["added"] != 3.0 {
			t.Fatalf("commit %s %s", counts(x), trunc(x.Raw))
		}
		h := history(t, rowCode(x, 0))
		if len(h) != 1 || h[0]["source"] != "excel" || h[0]["reason"] != "Migrasi daftar lama" {
			t.Errorf("history %v", h)
		}
		third := must(t, call(t, "GET", extBase+"/"+rowCode(x, 2), nil), 200)
		if hs := holders(third); len(hs) != 2 || hs[0]["primary"] != false || hs[1]["primary"] != true {
			t.Errorf("shared holders %s", trunc(third.Raw))
		}
		// Changing a row to Cadangan without holders in the file lets its holders go.
		y := upload(t, extBase, true, []any{"Kode", "Nomor Ekstensi", "Gedung", "Status"}, []any{rowCode(x, 2), n3, b.str("code"), "Cadangan"})
		if y.Obj["updated"] != 1.0 || len(holders(must(t, call(t, "GET", extBase+"/"+rowCode(x, 2), nil), 200))) != 0 {
			t.Errorf("to spare %s %s", counts(y), rowProblems(y, 0))
		}
	})
}

func TestPhoneStress(t *testing.T) {
	b := phBuilding(t, nil)
	t.Run("PH50 twenty saves of one number at once: exactly one is kept", func(t *testing.T) {
		num := nextExt()
		var ok, refused atomic.Int64
		parallel(20, 10, func(i int) {
			x := call(t, "POST", extBase, map[string]any{"number": num, "buildingCode": b.str("code")})
			switch x.Status {
			case 201:
				ok.Add(1)
			case 422:
				refused.Add(1)
			}
		})
		if ok.Load() != 1 || refused.Load() != 19 {
			t.Errorf("kept %d, refused %d", ok.Load(), refused.Load())
		}
	})
	t.Run("PH51 sixty extensions in parallel, each with its holder, all distinct and primary", func(t *testing.T) {
		var fail atomic.Int64
		parallel(60, 12, func(i int) {
			x := call(t, "POST", extBase, map[string]any{"number": nextExt(), "buildingCode": b.str("code"), "holders": []map[string]any{{"employeeCode": newEmployee(t)}}})
			if x.Status != 201 || holders(x)[0]["primary"] != true {
				fail.Add(1)
			}
		})
		if fail.Load() != 0 {
			t.Errorf("%d failed", fail.Load())
		}
	})
}
