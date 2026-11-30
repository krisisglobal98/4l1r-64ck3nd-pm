//go:build e2e

// e-Arsip masters: Jadwal Retensi (/pm/masters/retention-schedules), Tingkat Kerahasiaan (/pm/masters/security-levels),
// Kategori Perlindungan (/pm/masters/protection-categories), Klasifikasi Arsip (/pm/masters/archive-classes), what
// applies to each class (/pm/archive-classes, every signed-in user), the ARS number format and the Excel import of
// the classification. Positive, negative and stress.
package e2e

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	jraBase = "/pm/masters/retention-schedules"
	tkBase  = "/pm/masters/security-levels"
	kpBase  = "/pm/masters/protection-categories"
	kaBase  = "/pm/masters/archive-classes"
)

var arsSeq atomic.Int64

func uniq(prefix string) string { return fmt.Sprintf("%s%03d", prefix, arsSeq.Add(1)) }

func schedule(t testing.TB, b map[string]any) resp {
	t.Helper()
	return must(t, call(t, "POST", jraBase, b), 201)
}

func class(t testing.TB, b map[string]any) resp {
	t.Helper()
	return must(t, call(t, "POST", kaBase, b), 201)
}

func effectiveOf(t testing.TB, classCode string) map[string]any {
	t.Helper()
	return must(t, call(t, "GET", "/pm/archive-classes/"+classCode, nil), 200).Obj
}

func TestArchiveMastersPositive(t *testing.T) {
	t.Run("AR01 seeded security levels and protection categories; the ARS number format counts per class", func(t *testing.T) {
		l := must(t, call(t, "GET", tkBase, nil), 200).List
		if len(l) != 4 || l[0]["name"] != "Biasa" || l[3]["name"] != "Sangat Rahasia" || l[2]["allowDownload"] != false || l[1]["watermark"] != true {
			t.Fatalf("levels %v", l)
		}
		if c := must(t, call(t, "GET", kpBase, nil), 200).List; len(c) != 3 || c[0]["holderRoles"] != "" {
			t.Fatalf("categories %v", c)
		}
		n := must(t, call(t, "GET", "/pm/numbering/ARS?date=2026-11-27", nil), 200)
		if n.str("pattern") != "ARS/{KLAS}/{YYYY}/{SEQ:5}" || n.str("scope") != "class" || n.str("reset") != "yearly" {
			t.Fatalf("numbering %s", trunc(n.Raw))
		}
	})

	t.Run("AR02 a schedule: years, final action, an event trigger, legal basis", func(t *testing.T) {
		s := schedule(t, map[string]any{"name": uniq("Kontrak vendor "), "activeYears": 2, "inactiveYears": 8, "finalAction": "destroy",
			"trigger": "event", "triggerEvent": "contract_end", "legalBasis": "Kebijakan Arsip Perusahaan 2026"})
		if !genCodeOf("MJR").MatchString(s.str("code")) || s.Obj["activeYears"] != 2.0 || s.str("triggerEvent") != "contract_end" {
			t.Fatalf("schedule %s", trunc(s.Raw))
		}
		u := must(t, call(t, "PUT", jraBase+"/"+s.str("code"), map[string]any{"trigger": "year_end", "triggerEvent": nil, "version": s.Obj["version"]}), 200)
		if u.str("trigger") != "year_end" || u.Obj["triggerEvent"] != nil || u.Obj["inactiveYears"] != 8.0 {
			t.Fatalf("update %s", trunc(u.Raw))
		}
	})

	t.Run("AR03 a classification tree: settings apply down the tree unless a class sets its own", func(t *testing.T) {
		jra := schedule(t, map[string]any{"name": uniq("Keuangan umum "), "activeYears": 2, "inactiveYears": 8, "finalAction": "destroy"})
		perm := schedule(t, map[string]any{"name": uniq("Permanen "), "activeYears": 5, "inactiveYears": 0, "finalAction": "permanent"})
		levels := must(t, call(t, "GET", tkBase, nil), 200).List
		var keuangan any
		for _, c := range must(t, call(t, "GET", kpBase, nil), 200).List {
			if c["name"] == "Keuangan" {
				keuangan = c["code"]
			}
		}
		top := class(t, map[string]any{"name": "Keuangan", "classCode": "ku", "retentionCode": jra.str("code"), "securityLevelCode": levels[1]["code"], "protectionCode": keuangan})
		if !genCodeOf("MKA").MatchString(top.str("code")) || top.str("classCode") != "KU" {
			t.Fatalf("top %s", trunc(top.Raw))
		}
		mid := class(t, map[string]any{"name": "Pajak", "classCode": "KU.03", "parentCode": top.str("code")})
		leaf := class(t, map[string]any{"name": "Laporan Keuangan Tahunan", "classCode": "KU.03.01", "parentCode": mid.str("code"), "retentionCode": perm.str("code"), "vital": true})

		e := effectiveOf(t, "KU.03")
		if e["retention"].(map[string]any)["code"] != jra.str("code") || e["security"].(map[string]any)["name"] != "Terbatas" ||
			e["protection"].(map[string]any)["name"] != "Keuangan" || e["numbering"] != "ARS" || fmt.Sprint(e["path"]) != "[KU KU.03]" {
			t.Fatalf("effective mid %v", e)
		}
		if fmt.Sprint(e["inherited"]) != "[retention security protection numbering]" {
			t.Errorf("inherited %v", e["inherited"])
		}
		l := effectiveOf(t, leaf.str("code")) // by record code too
		if l["retention"].(map[string]any)["finalAction"] != "permanent" || l["vital"] != true || l["depth"] != 3.0 {
			t.Fatalf("effective leaf %v", l)
		}
		// A deactivated parent ends the chain: its children no longer inherit through it.
		must(t, call(t, "PUT", kaBase+"/"+mid.str("code"), map[string]any{"active": false, "version": mid.Obj["version"]}), 200)
		if x := call(t, "GET", "/pm/archive-classes/KU.03", nil); x.Status != 404 {
			t.Errorf("an inactive class is not offered: %d", x.Status)
		}
		must(t, call(t, "PUT", kaBase+"/"+mid.str("code"), map[string]any{"active": true, "version": mid.Obj["version"].(float64) + 1}), 200)

		// Every signed-in user reads the classes, whatever their rights on the master.
		r := call(t, "GET", "/pm/archive-classes", nil, "X-Act-As", "11111111-1111-7111-8111-111111111111|pembaca|ess.leave=read")
		if r.Status == 200 && len(r.List) < 3 {
			t.Errorf("read for everyone %s", trunc(r.Raw))
		}
	})

	t.Run("AR04 a security level and a protection category with holder roles", func(t *testing.T) {
		l := must(t, call(t, "POST", tkBase, map[string]any{"name": uniq("Internal "), "rank": 5, "allowDownload": true, "allowPrint": false, "watermark": true}), 201)
		if !genCodeOf("MTK").MatchString(l.str("code")) || l.Obj["allowPrint"] != false {
			t.Fatalf("level %s", trunc(l.Raw))
		}
		c := must(t, call(t, "POST", kpBase, map[string]any{"name": uniq("Audit "), "holderRoles": "Legal, audit_internal, legal"}), 201)
		if c.str("holderRoles") != "legal, audit_internal" {
			t.Fatalf("roles %s", trunc(c.Raw))
		}
	})
}

func TestArchiveMastersNegative(t *testing.T) {
	jra := schedule(t, map[string]any{"name": uniq("Neg "), "activeYears": 1, "inactiveYears": 1, "finalAction": "review"})

	t.Run("AN01 schedule problems", func(t *testing.T) {
		for field, b := range map[string]map[string]any{
			"activeYears":   {"name": uniq("x"), "inactiveYears": 1, "finalAction": "destroy"},
			"inactiveYears": {"name": uniq("x"), "activeYears": 1, "inactiveYears": 101, "finalAction": "destroy"},
			"finalAction":   {"name": uniq("x"), "activeYears": 1, "inactiveYears": 1, "finalAction": "bakar"},
			"triggerEvent":  {"name": uniq("x"), "activeYears": 1, "inactiveYears": 1, "finalAction": "destroy", "trigger": "event"},
			"name":          {"name": jra.str("name"), "activeYears": 1, "inactiveYears": 1, "finalAction": "destroy"},
		} {
			if x := call(t, "POST", jraBase, b); !want(t, x, 422) || x.problem(field) == "" {
				t.Errorf("%s: %s", field, trunc(x.Raw))
			}
		}
	})

	t.Run("AN02 class problems: duplicate code, bad code, top without schedule, cycle, unknown format", func(t *testing.T) {
		a := class(t, map[string]any{"name": "Umum", "classCode": uniq("UM"), "retentionCode": jra.str("code")})
		b := class(t, map[string]any{"name": "Rumah Tangga", "classCode": a.str("classCode") + ".01", "parentCode": a.str("code")})
		for field, body := range map[string]map[string]any{
			"classCode":         {"name": "x", "classCode": strings.ToLower(a.str("classCode")), "retentionCode": jra.str("code")},
			"retentionCode":     {"name": "x", "classCode": uniq("ZZ")},
			"numberingDocType":  {"name": "x", "classCode": uniq("ZZ"), "retentionCode": jra.str("code"), "numberingDocType": "ARS.TIDAKADA"},
			"parentCode":        {"name": "x", "classCode": uniq("ZZ"), "parentCode": "MKA9999"},
			"securityLevelCode": {"name": "x", "classCode": uniq("ZZ"), "retentionCode": jra.str("code"), "securityLevelCode": "MTK999"},
		} {
			if x := call(t, "POST", kaBase, body); !want(t, x, 422) || x.problem(field) == "" {
				t.Errorf("%s: %s", field, trunc(x.Raw))
			}
		}
		if x := call(t, "POST", kaBase, map[string]any{"name": "x", "classCode": "KU 03", "retentionCode": jra.str("code")}); !want(t, x, 422) || x.problem("classCode") == "" {
			t.Errorf("space in code: %s", trunc(x.Raw))
		}
		// A class cannot go under itself or a class below it.
		if x := call(t, "PUT", kaBase+"/"+a.str("code"), map[string]any{"parentCode": b.str("code"), "version": a.Obj["version"]}); !want(t, x, 422) || x.problem("parentCode") == "" {
			t.Errorf("cycle: %s", trunc(x.Raw))
		}
		// In use: a class with classes under it, a schedule or a level a class uses.
		if x := call(t, "DELETE", kaBase+"/"+a.str("code"), nil); x.Status != 409 {
			t.Errorf("delete parent: %d", x.Status)
		}
		if x := call(t, "DELETE", jraBase+"/"+jra.str("code"), nil); x.Status != 409 {
			t.Errorf("delete schedule in use: %d", x.Status)
		}
	})

	t.Run("AN03 security level rank is unique; holder roles must be role codes; numbering {KLAS} needs the class scope", func(t *testing.T) {
		if x := call(t, "POST", tkBase, map[string]any{"name": uniq("Dobel "), "rank": 1}); !want(t, x, 422) || x.problem("rank") == "" {
			t.Errorf("rank: %s", trunc(x.Raw))
		}
		if x := call(t, "POST", kpBase, map[string]any{"name": uniq("Salah "), "holderRoles": "hr d!"}); !want(t, x, 422) || x.problem("holderRoles") == "" {
			t.Errorf("roles: %s", trunc(x.Raw))
		}
		if x := call(t, "POST", "/pm/masters/numbering", map[string]any{"name": "Arsip kontrak", "docType": "ARS.KTR", "pattern": "KTR/{YYYY}/{SEQ:4}", "reset": "yearly", "scope": "class", "validFrom": "2026-01-01"}); !want(t, x, 422) || !strings.Contains(x.problem("pattern"), "{KLAS}") {
			t.Errorf("class scope without KLAS: %s", trunc(x.Raw))
		}
		must(t, call(t, "POST", "/pm/masters/numbering", map[string]any{"name": "Arsip kontrak", "docType": "ARS.KTR", "pattern": "KTR/{KLAS}/{YYYY}/{SEQ:4}", "reset": "yearly", "scope": "class", "validFrom": "2026-01-01"}), 201)
		c := class(t, map[string]any{"name": "Kontrak", "classCode": uniq("HK"), "retentionCode": jra.str("code"), "numberingDocType": "ars.ktr"})
		if c.str("numberingDocType") != "ARS.KTR" || effectiveOf(t, c.str("classCode"))["numbering"] != "ARS.KTR" {
			t.Errorf("format %s", trunc(c.Raw))
		}
	})
}

func TestArchiveClassImport(t *testing.T) {
	jra := schedule(t, map[string]any{"name": uniq("Impor "), "activeYears": 1, "inactiveYears": 4, "finalAction": "destroy"})
	head := []any{"Kode", "Kode Klasifikasi *", "Nama Klasifikasi *", "Kode Klasifikasi Induk", "Jadwal Retensi", "Tingkat Kerahasiaan", "Kategori Perlindungan", "Format Nomor Arsip", "Arsip Vital", "Deskripsi", "Aktif"}
	top := uniq("SD")

	t.Run("AI01 parents above children in one file; names of schedules and levels; one bad row stops the save", func(t *testing.T) {
		bad := upload(t, kaBase, true, head,
			[]any{"", top, "Kepegawaian", "", jra.str("name"), "Rahasia", "Personalia"},
			[]any{"", top + ".01", "Kontrak Kerja", top, "", "", "", "", "Ya"},
			[]any{"", top + ".02", "Tanpa Induk Sah", "XX.99"},
		)
		if bad.Obj["committed"] != false || !strings.Contains(rowProblems(bad, 2), "Induk") {
			t.Fatalf("bad file %s", trunc(bad.Raw))
		}
		good := upload(t, kaBase, true, head,
			[]any{"", top, "Kepegawaian", "", jra.str("name"), "Rahasia", "Personalia"},
			[]any{"", top + ".01", "Kontrak Kerja", top, "", "", "", "", "Ya"},
		)
		if good.Obj["committed"] != true || good.Obj["added"] != 2.0 {
			t.Fatalf("good file %s", trunc(good.Raw))
		}
		e := effectiveOf(t, top+".01")
		if e["protection"].(map[string]any)["name"] != "Personalia" || e["security"].(map[string]any)["name"] != "Rahasia" || e["vital"] != true {
			t.Fatalf("imported %v", e)
		}
		again := upload(t, kaBase, false, head, []any{"", strings.ToLower(top), "Lagi", "", jra.str("name")})
		if !strings.Contains(rowProblems(again, 0), "sudah") {
			t.Errorf("duplicate class code in a file: %s", rowProblems(again, 0))
		}
	})
}

func TestArchiveStress(t *testing.T) {
	jra := schedule(t, map[string]any{"name": uniq("Stres "), "activeYears": 1, "inactiveYears": 1, "finalAction": "destroy"})
	root := class(t, map[string]any{"name": "Akar Stres", "classCode": uniq("ST"), "retentionCode": jra.str("code")})
	// 40 classes saved at once under one parent, half with the same class code twice: one of each pair wins.
	var ok atomic.Int64
	parallel(40, 8, func(i int) {
		x := call(t, "POST", kaBase, map[string]any{"name": fmt.Sprintf("Anak %d", i), "classCode": fmt.Sprintf("%s.%02d", root.str("classCode"), i%20), "parentCode": root.str("code")})
		if x.Status == 201 {
			ok.Add(1)
		} else if x.Status != 422 && x.Status != 409 {
			t.Errorf("status %d %s", x.Status, trunc(x.Raw))
		}
	})
	if ok.Load() != 20 {
		t.Fatalf("saved %d classes, want 20", ok.Load())
	}
	all := must(t, call(t, "GET", "/pm/archive-classes", nil), 200).List
	n := 0
	for _, x := range all {
		if x["parentCode"] == root.str("code") {
			n++
		}
	}
	if n != 20 {
		t.Errorf("listed %d", n)
	}
}
