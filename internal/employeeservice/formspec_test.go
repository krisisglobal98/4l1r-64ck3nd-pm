package employeeservice

import (
	"strings"
	"testing"
)

func TestParseForm(t *testing.T) {
	fs, problem := ParseForm("Tujuan surat | pilihan | wajib | KPR; Visa\n\nCatatan | paragraf\nCatatan\nTanggal Mulai! | tanggal | ya")
	if problem != "" || len(fs) != 4 {
		t.Fatalf("%v %q", fs, problem)
	}
	if fs[0].Key != "tujuan_surat" || !fs[0].Required || len(fs[0].Choices) != 2 || fs[1].Type != "textarea" || fs[2].Key != "catatan_2" || fs[3].Key != "tanggal_mulai" {
		t.Errorf("%+v", fs)
	}
	back, p := ParseForm(FormatForm(fs))
	if p != "" || len(back) != 4 || back[0].Choices[1] != "Visa" || back[2].Type != "text" {
		t.Errorf("round trip: %+v %q", back, p)
	}
	for _, bad := range []string{"A | pilihan", "A | teks | x", "A | teks | | a; b", " | teks", strings.Repeat("A\n", MaxFields+1)} {
		if _, p := ParseForm(bad); p == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheckTemplate(t *testing.T) {
	fs, _ := ParseForm("Tujuan | teks")
	if p := CheckTemplate("{nama} {noInduk} {isian:tujuan} {tanggalSurat}", fs); p != "" {
		t.Error(p)
	}
	for _, bad := range []string{"{gaji}", "{isian:lain}", "{nama:x}"} {
		if CheckTemplate(bad, fs) == "" {
			t.Errorf("%s accepted", bad)
		}
	}
}
