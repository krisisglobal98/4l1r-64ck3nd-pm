package phone

import "testing"

func TestNorm(t *testing.T) {
	got := norm("Dr. Andi Gunawan, S.Kom")
	if len(got) != 2 || got[0] != "andi" || got[1] != "gunawan" {
		t.Fatalf("norm titles: %v", got)
	}
	if w := norm("Soekarno Djojo"); w[0] != "sukarno" || w[1] != "jojo" {
		t.Fatalf("old spelling: %v", w)
	}
	if w := norm("Andy"); w[0] != "andi" {
		t.Fatalf("y as i: %v", w)
	}
}

func TestScore(t *testing.T) {
	andi := entry{name: words("Andi Gunawan"), other: words("Kepala Seksi Pengadaan", "Pengadaan", "Kantor Pusat")}
	for _, q := range []string{"andi", "gunawan andi", "andi g", "andy", "gunawn", "pengadaan"} {
		if andi.score(norm(q)) == 0 {
			t.Errorf("%q should find Andi Gunawan", q)
		}
	}
	for _, q := range []string{"budi", "andi x", "zz"} {
		if s := andi.score(norm(q)); s != 0 {
			t.Errorf("%q should not find Andi Gunawan (score %d)", q, s)
		}
	}
	// A name match outranks a job-title match; the name starting with the word most of all.
	byName := entry{name: words("Pengadaan Setiawan")}
	if byName.score(norm("pengadaan")) <= andi.score(norm("pengadaan")) {
		t.Error("a match in the name should rank above one in the job title")
	}
	if (entry{name: words("Andi Gunawan")}).score(norm("andi")) <= (entry{name: words("Rudi Andiko")}).score(norm("andi")) {
		t.Error("a name starting with the word should rank first")
	}
}
