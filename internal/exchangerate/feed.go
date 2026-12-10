package exchangerate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/record"
)

// Automatic USD rates, off unless a company turns them on (System Parameter EXCHANGE_RATE_SOURCE):
//
//	TIDAK_AKTIF       (default) rates are entered by the company's own users;
//	EXCHANGERATE_API  ExchangeRate-API's open endpoint, a market rate (type "market"); its terms allow commercial
//	                  currency conversion with the attribution "Rates By Exchange Rate API";
//	BI_JISDOR         Bank Indonesia's JISDOR page (type "bi_middle"), for a company that has made sure of its
//	                  right to use it;
//	ECB               the European Central Bank's euro reference rates, USD→IDR crossed (type "market"), through
//	                  Frankfurter (frankfurter.dev); reusable with the source acknowledged, and with history: the
//	                  only source that also fills past days (Backfill).
//
// A source is read at most once a day for every company (one shared copy), a failure waits 30 minutes before the next
// try, and a rate already there (entered by hand or fetched before) is never replaced: the source only fills days
// that have no rate. Rates come in like any other and follow the same rule: changeable on their own day, final after.
const (
	SourceOff    = "TIDAK_AKTIF"
	SourceERAPI  = "EXCHANGERATE_API"
	SourceBI     = "BI_JISDOR"
	SourceECB    = "ECB"
	ParamSource  = "EXCHANGE_RATE_SOURCE"
	retryAfter   = 30 * time.Minute
	biPublishedH = 15 // JISDOR is published at about 15:15 WIB
	biPublishedM = 30
)

var (
	erAPIURL = "https://open.er-api.com/v6/latest/USD"
	biURL    = "https://www.bi.go.id/id/statistik/informasi-kurs/jisdor/default.aspx"
	ecbURL   = "https://api.frankfurter.dev/v1"
)

// Point is a USD→IDR rate of a day.
type Point struct {
	Date string
	Rate float64
}

type cached struct {
	day      string // WIB day it was read
	at       time.Time
	points   []Point
	failedAt time.Time
	err      error
}

// Feed reads the sources, once a day each, for every company.
type Feed struct {
	HTTP  *http.Client
	mu    sync.Mutex
	cache map[string]*cached
	now   func() time.Time
}

// DefaultFeed is the installation's one reader of the sources.
var DefaultFeed = &Feed{HTTP: &http.Client{Timeout: 20 * time.Second}}

func (f *Feed) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

// fresh: a copy read today is enough, except Bank Indonesia's read before the day's JISDOR was published.
func (f *Feed) fresh(source string, c *cached) bool {
	now := f.clock().In(jakarta)
	if c == nil || c.err != nil || c.day != now.Format(time.DateOnly) {
		return false
	}
	if source == SourceBI {
		published := time.Date(now.Year(), now.Month(), now.Day(), biPublishedH, biPublishedM, 0, 0, jakarta)
		if now.After(published) && c.at.In(jakarta).Before(published) && now.Weekday() != time.Saturday && now.Weekday() != time.Sunday {
			return false
		}
	}
	return true
}

// Points is the source's rates (from the shared copy when fresh).
func (f *Feed) Points(ctx context.Context, source string) ([]Point, error) {
	f.mu.Lock()
	defer f.mu.Unlock() // one read at a time: companies asking at once share it
	if f.cache == nil {
		f.cache = map[string]*cached{}
	}
	c := f.cache[source]
	if f.fresh(source, c) {
		return c.points, nil
	}
	if c != nil && c.err != nil && f.clock().Sub(c.failedAt) < retryAfter {
		return nil, c.err
	}
	var points []Point
	var err error
	switch source {
	case SourceERAPI:
		points, err = f.readERAPI(ctx)
	case SourceBI:
		points, err = f.readBI(ctx)
	case SourceECB:
		today := f.clock().In(jakarta)
		points, err = f.readECB(ctx, today.AddDate(0, 0, -dailyReach).Format(time.DateOnly), today.Format(time.DateOnly))
	default:
		return nil, fmt.Errorf("sumber kurs %q tidak dikenal", source)
	}
	now := f.clock()
	if err != nil {
		slog.Warn("exchange rate source failed", "source", source, "err", err)
		f.cache[source] = &cached{failedAt: now, err: err}
		return nil, err
	}
	f.cache[source] = &cached{day: now.In(jakarta).Format(time.DateOnly), at: now, points: points}
	return points, nil
}

func (f *Feed) get(ctx context.Context, url string, header map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := f.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}

// readERAPI: {"result":"success","time_last_update_unix":…,"rates":{"IDR":…}}; the day is the update's day in WIB.
func (f *Feed) readERAPI(ctx context.Context) ([]Point, error) {
	b, err := f.get(ctx, erAPIURL, map[string]string{"Accept": "application/json", "User-Agent": "ALIR-Kurs/1.0"})
	if err != nil {
		return nil, err
	}
	var r struct {
		Result string             `json:"result"`
		Unix   int64              `json:"time_last_update_unix"`
		Rates  map[string]float64 `json:"rates"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	idr := r.Rates["IDR"]
	if r.Result != "success" || idr <= 0 || r.Unix == 0 {
		return nil, errors.New("ExchangeRate-API: jawaban tanpa kurs IDR")
	}
	day := time.Unix(r.Unix, 0).In(jakarta).Format(time.DateOnly)
	return []Point{{Date: day, Rate: round2(idr)}}, nil
}

var (
	biRow    = regexp.MustCompile(`<td[^>]*>\s*(\d{1,2}) ([A-Za-z]+) (\d{4})\s*</td>\s*<td[^>]*>\s*Rp\s*([\d.]+,\d{2})\s*</td>`)
	idMonths = map[string]time.Month{"januari": 1, "februari": 2, "maret": 3, "april": 4, "mei": 5, "juni": 6, "juli": 7, "agustus": 8, "september": 9, "oktober": 10, "november": 11, "desember": 12}
)

// readBI: the JISDOR page's table of the latest working days ("9 Desember 2026 | Rp 18.391,00").
func (f *Feed) readBI(ctx context.Context) ([]Point, error) {
	b, err := f.get(ctx, biURL, map[string]string{
		"User-Agent":      "Mozilla/5.0 (compatible; ALIR-Kurs/1.0)",
		"Accept":          "text/html,application/xhtml+xml",
		"Accept-Language": "id-ID,id;q=0.9",
	})
	if err != nil {
		return nil, err
	}
	return parseBI(string(b))
}

func parseBI(html string) ([]Point, error) {
	var out []Point
	for _, m := range biRow.FindAllStringSubmatch(html, -1) {
		mon, ok := idMonths[strings.ToLower(m[2])]
		d, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[3])
		v, err := strconv.ParseFloat(strings.ReplaceAll(strings.ReplaceAll(m[4], ".", ""), ",", "."), 64)
		if !ok || err != nil || v <= 0 {
			continue
		}
		out = append(out, Point{Date: time.Date(y, mon, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), Rate: v})
	}
	if len(out) == 0 {
		return nil, errors.New("halaman JISDOR Bank Indonesia tidak berisi tabel kurs yang dikenal")
	}
	return out, nil
}

// readECB: Frankfurter's time series {"rates":{"2026-01-02":{"IDR":16716},…}} of USD→IDR between two days (its
// first day may be the working day before from).
func (f *Feed) readECB(ctx context.Context, from, to string) ([]Point, error) {
	b, err := f.get(ctx, fmt.Sprintf("%s/%s..%s?from=USD&to=IDR", ecbURL, from, to), map[string]string{"Accept": "application/json", "User-Agent": "ALIR-Kurs/1.0"})
	if err != nil {
		return nil, err
	}
	var r struct {
		Rates map[string]map[string]float64 `json:"rates"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []Point
	for day, v := range r.Rates {
		if idr := v["IDR"]; idr > 0 && day >= from && day <= to {
			out = append(out, Point{Date: day, Rate: round2(idr)})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Date < out[b].Date })
	return out, nil
}

func round2(x float64) float64 { return float64(int64(x*100+0.5)) / 100 }

// sourceOf is the company's EXCHANGE_RATE_SOURCE (TIDAK_AKTIF without it).
func sourceOf(ctx context.Context, db *database.DB) (string, error) {
	var v string
	err := db.Q(ctx).QueryRow(ctx, `SELECT param_value FROM pm.system_parameter WHERE param_key = $1 AND is_active AND NOT is_deleted
		AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)`, ParamSource).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceOff, nil
	}
	if err != nil {
		return "", err
	}
	v = strings.ToUpper(strings.TrimSpace(v))
	if v != SourceERAPI && v != SourceBI && v != SourceECB {
		return SourceOff, nil
	}
	return v, nil
}

func typeOf(source string) string {
	if source == SourceBI {
		return "bi_middle"
	}
	return "market"
}

func labelOf(source string) string {
	switch source {
	case SourceBI:
		return "JISDOR Bank Indonesia (otomatis)"
	case SourceECB:
		return "Kurs referensi ECB (USD/IDR silang EUR) via Frankfurter - sumber: European Central Bank (otomatis)"
	}
	return "Rates By Exchange Rate API - https://www.exchangerate-api.com (otomatis)"
}

// Sync fills the company's USD→IDR rates of the days its source has and it has none (up to today), as actor u.
func Sync(ctx context.Context, db *database.DB, svc *master.Service[Rate, Input], feed *Feed, u access.User) (source string, added []Point, err error) {
	if source, err = sourceOf(ctx, db); err != nil || source == SourceOff {
		return source, nil, err
	}
	points, err := feed.Points(ctx, source)
	if err != nil {
		return source, nil, err
	}
	added, err = insertMissing(ctx, db, svc, u, points, typeOf(source), labelOf(source))
	return source, added, err
}

// insertMissing adds the points of days up to today that have no USD→IDR rate of the type yet, as actor u; a rate
// already there (by hand or before) is kept.
func insertMissing(ctx context.Context, db *database.DB, svc *master.Service[Rate, Input], u access.User, points []Point, typ, label string) (added []Point, err error) {
	var usd, idr string
	if err := db.Q(ctx).QueryRow(ctx, `SELECT (SELECT code FROM pm.currency WHERE iso_code = 'USD' AND NOT is_deleted LIMIT 1),
		(SELECT code FROM pm.currency WHERE iso_code = 'IDR' AND NOT is_deleted LIMIT 1)`).Scan(&usd, &idr); err != nil {
		return nil, err
	}
	today := Today()
	sys := access.WithUser(ctx, access.User{ID: u.ID, TenantID: u.TenantID, Username: u.Username, Full: true})
	for _, pt := range points {
		if pt.Date > today {
			continue
		}
		var n int
		if err := db.Q(ctx).QueryRow(ctx, `SELECT count(*) FROM pm.exchange_rate x JOIN pm.currency f ON f.id = x.from_currency_id JOIN pm.currency t ON t.id = x.to_currency_id
			WHERE NOT x.is_deleted AND x.rate_type = $1 AND f.iso_code = 'USD' AND t.iso_code = 'IDR' AND x.valid_from = $2::date`, typ, pt.Date).Scan(&n); err != nil {
			return added, err
		}
		if n > 0 {
			continue
		}
		if _, err := svc.Create(sys, record.Values{"fromCurrencyCode": usd, "toCurrencyCode": idr, "rateType": typ, "rate": pt.Rate,
			"validFrom": pt.Date, "source": label, "active": true}); err != nil {
			return added, err
		}
		added = append(added, pt)
	}
	return added, nil
}

// maxBackfillYears bounds one request; each year is one read of the source.
const maxBackfillYears = 10

// Backfill fills past days' USD→IDR rates from the ECB reference rates (the free source with history), one read of
// the source per year of the range; days with a rate are kept.
func Backfill(ctx context.Context, db *database.DB, svc *master.Service[Rate, Input], feed *Feed, u access.User, from, to string) ([]Point, error) {
	start, err1 := time.Parse(time.DateOnly, from)
	end, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || end.Before(start) || to > Today() || end.Sub(start) > maxBackfillYears*366*24*time.Hour {
		return nil, fmt.Errorf("rentang tanggal tidak sah (paling lama %d tahun, sampai hari ini)", maxBackfillYears)
	}
	var all []Point
	for s := start; !s.After(end); s = s.AddDate(1, 0, 0) {
		e := s.AddDate(1, 0, -1)
		if e.After(end) {
			e = end
		}
		pts, err := feed.readECB(ctx, s.Format(time.DateOnly), e.Format(time.DateOnly))
		if err != nil {
			return nil, err
		}
		all = append(all, pts...)
	}
	return insertMissing(ctx, db, svc, u, all, typeOf(SourceECB), labelOf(SourceECB))
}

// synced remembers the companies already filled today, so a lookup reads the parameter once a day per company.
var synced sync.Map // tenant → WIB day

// ensure fills today's automatic rates on the company's first USD lookup of the day; failures only log (the lookup
// then takes the last rate there is).
func ensure(ctx context.Context, db *database.DB, svc *master.Service[Rate, Input], u access.User) {
	today := Today()
	if d, ok := synced.Load(u.TenantID); ok && d == today {
		return
	}
	synced.Store(u.TenantID, today)
	if _, _, err := Sync(ctx, db, svc, DefaultFeed, u); err != nil {
		slog.Warn("automatic exchange rates", "tenant", u.TenantID, "err", err)
		synced.Delete(u.TenantID) // try again on a later lookup (the feed itself waits 30 minutes after a failure)
	}
}
