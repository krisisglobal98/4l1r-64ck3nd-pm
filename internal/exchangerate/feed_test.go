package exchangerate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"alir.local/pm-service/internal/platform/record"
)

func TestParseBI(t *testing.T) {
	html := `<tbody> <tr class='table-body-om'> <td class="text-center">9 Desember 2026</td> <td class="text-center">Rp 18.391,00</td> </tr>
	<tr class='table-body-om'> <td class="text-center">26 November 2026</td> <td class="text-center">Rp 18.390,00</td> </tr></tbody>`
	got, err := parseBI(html)
	if err != nil {
		t.Fatal(err)
	}
	want := []Point{{"2026-12-09", 18391}, {"2026-11-26", 18390}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := parseBI("<html>maintenance</html>"); err == nil {
		t.Error("a page without the table is an error, not zero rates")
	}
}

// ExchangeRate-API is read once a day for every company; a failure waits before the next try.
func TestFeedOncePerDay(t *testing.T) {
	var hits atomic.Int32
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if fail {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, `{"result":"success","time_last_update_unix":1796774401,"rates":{"USD":1,"IDR":18395.4567}}`)
	}))
	defer srv.Close()
	old := erAPIURL
	erAPIURL = srv.URL
	defer func() { erAPIURL = old }()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, jakarta)
	f := &Feed{HTTP: srv.Client(), now: func() time.Time { return now }}
	for i := 0; i < 5; i++ {
		pts, err := f.Points(context.Background(), SourceERAPI)
		if err != nil || len(pts) != 1 || pts[0].Rate != 18395.46 {
			t.Fatalf("points %v err %v", pts, err)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("source read %d times in a day, want 1", hits.Load())
	}
	now = now.Add(24 * time.Hour) // the next day: read again, and it fails
	fail = true
	for i := 0; i < 3; i++ {
		if _, err := f.Points(context.Background(), SourceERAPI); err == nil {
			t.Fatal("want the failure")
		}
	}
	if hits.Load() != 2 {
		t.Errorf("after a failure the source was read %d times, want 2 (no retry within 30 minutes)", hits.Load())
	}
	now = now.Add(31 * time.Minute)
	fail = false
	if _, err := f.Points(context.Background(), SourceERAPI); err != nil || hits.Load() != 3 {
		t.Errorf("retry after 30 minutes: err %v, hits %d", err, hits.Load())
	}
}

func TestRateFinalAfterItsDay(t *testing.T) {
	d := func(days int) *string {
		s := time.Now().In(jakarta).AddDate(0, 0, days).Format(time.DateOnly)
		return &s
	}
	for _, c := range []struct {
		from  *string
		final bool
	}{{d(-1), true}, {d(-400), true}, {d(0), false}, {d(1), false}} {
		err := final(Rate{Base: record.Base{Code: "MKR1", ValidFrom: c.from}})
		if (err != nil) != c.final {
			t.Errorf("rate of %s: final %v, want %v", *c.from, err != nil, c.final)
		}
	}
}

func TestReadECB(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.String()
		fmt.Fprint(w, `{"amount":1.0,"base":"USD","start_date":"2025-12-31","end_date":"2026-01-06","rates":{"2026-01-06":{"IDR":16770},"2025-12-31":{"IDR":16716},"2026-01-02":{"IDR":16716.456}}}`)
	}))
	defer srv.Close()
	old := ecbURL
	ecbURL = srv.URL
	defer func() { ecbURL = old }()
	f := &Feed{HTTP: srv.Client()}
	pts, err := f.readECB(context.Background(), "2026-01-01", "2026-01-06")
	if err != nil {
		t.Fatal(err)
	}
	want := []Point{{"2026-01-02", 16716.46}, {"2026-01-06", 16770}} // the day before the range is left out
	if fmt.Sprint(pts) != fmt.Sprint(want) || asked != "/2026-01-01..2026-01-06?from=USD&to=IDR" {
		t.Errorf("points %v (asked %s), want %v", pts, asked, want)
	}
}
