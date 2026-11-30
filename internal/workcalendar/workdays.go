package workcalendar

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/record"
)

// MaxRangeDays is the longest range /pm/work-days answers at once.
const MaxRangeDays = 400

// Resolved is the calendar that applies to a unit: its own, its nearest parent's, the company default, or the
// built-in one (Monday–Friday 08:00–17:00 WIB) when the company has none.
type Resolved struct {
	Code      *string  `json:"code"` // nil for the built-in calendar
	Name      string   `json:"name"`
	UnitCode  *string  `json:"unitCode"` // the unit the calendar belongs to (nil: company default or built-in)
	UnitName  *string  `json:"unitName"`
	Inherited bool     `json:"inherited"` // the asked unit has none of its own
	WorkDays  []string `json:"workDays"`
	StartTime string   `json:"startTime"`
	EndTime   string   `json:"endTime"`
	TimeZone  string   `json:"timeZone"`
}

type HolidayRef struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Day struct {
	Date    string      `json:"date"` // YYYY-MM-DD
	Working bool        `json:"working"`
	Holiday *HolidayRef `json:"holiday"`
}

type WorkDays struct {
	Calendar Resolved `json:"calendar"`
	Days     []Day    `json:"days"`
}

// Resolve finds the calendar of unit (a code; "" for the company default).
func Resolve(ctx context.Context, db *database.DB, unit string) (Resolved, error) {
	var unitID *string
	if unit != "" {
		var id string
		err := db.Q(ctx).QueryRow(ctx, `SELECT id FROM pm.org_unit WHERE lower(code) = lower($1) AND NOT is_deleted`, unit).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return Resolved{}, apperr.Validation([]apperr.Problem{{Field: "unit", Message: "Unit organisasi \"" + unit + "\" tidak ditemukan."}})
		}
		if err != nil {
			return Resolved{}, err
		}
		unitID = &id
	}
	// The unit, then its parents (depth 0, 1, …), then the company default (depth 1000).
	var r Resolved
	var days []int16
	var depth int
	err := db.Q(ctx).QueryRow(ctx, `WITH RECURSIVE up AS (
			SELECT id, parent_id, 0 AS depth FROM pm.org_unit WHERE id = $1::uuid
			UNION ALL SELECT u.id, u.parent_id, up.depth + 1 FROM pm.org_unit u JOIN up ON u.id = up.parent_id WHERE up.depth < 50)
		SELECT c.code, c.name, ou.code, ou.name, c.work_days, to_char(c.start_time, 'HH24:MI'), to_char(c.end_time, 'HH24:MI'), c.time_zone,
			coalesce(up.depth, 1000) AS d
		FROM pm.work_calendar c LEFT JOIN up ON up.id = c.org_unit_id LEFT JOIN pm.org_unit ou ON ou.id = c.org_unit_id
		WHERE c.is_active AND NOT c.is_deleted AND (c.valid_from IS NULL OR c.valid_from <= current_date) AND (c.valid_to IS NULL OR c.valid_to >= current_date)
			AND (up.id IS NOT NULL OR c.org_unit_id IS NULL)
		ORDER BY d LIMIT 1`, unitID).Scan(&r.Code, &r.Name, &r.UnitCode, &r.UnitName, &days, &r.StartTime, &r.EndTime, &r.TimeZone, &depth)
	if errors.Is(err, pgx.ErrNoRows) {
		return Resolved{Name: "Kalender kerja bawaan (Senin–Jumat)", Inherited: unit != "", WorkDays: append([]string(nil), DefaultDays...),
			StartTime: DefaultStart, EndTime: DefaultEnd, TimeZone: DefaultZone}, nil
	}
	if err != nil {
		return r, err
	}
	r.WorkDays, r.Inherited = dayNames(days), unit != "" && depth != 0
	return r, nil
}

// Between answers each date of [from, to] (inclusive) for unit.
func Between(ctx context.Context, db *database.DB, unit string, from, to time.Time) (WorkDays, error) {
	cal, err := Resolve(ctx, db, unit)
	if err != nil {
		return WorkDays{}, err
	}
	rows, err := db.Q(ctx).Query(ctx, `SELECT holiday_date::text, code, name, kind FROM pm.holiday WHERE is_active AND NOT is_deleted
		AND holiday_date BETWEEN $1::date AND $2::date`, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return WorkDays{}, err
	}
	defer rows.Close()
	hol := map[string]*HolidayRef{}
	for rows.Next() {
		var d string
		var h HolidayRef
		if err := rows.Scan(&d, &h.Code, &h.Name, &h.Kind); err != nil {
			return WorkDays{}, err
		}
		hol[d] = &h
	}
	if err := rows.Err(); err != nil {
		return WorkDays{}, err
	}
	out := WorkDays{Calendar: cal, Days: []Day{}}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		iso := (int(d.Weekday())+6)%7 + 1 // Monday = 1
		h := hol[key]
		out.Days = append(out.Days, Day{Date: key, Holiday: h, Working: h == nil && slices.Contains(cal.WorkDays, Days[iso-1])})
	}
	return out, nil
}

// ReadRoutes serves the working days to every signed-in user (whatever their rights on the masters):
//
//	GET /pm/work-days?unit=<org unit code>&from=YYYY-MM-DD&to=YYYY-MM-DD   unit optional (company default); ≤ 400 days
//	GET /pm/work-calendars                                                 the calendars in use: company default first, then by unit
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/work-calendars", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT c.code, c.name, ou.code, ou.name, c.work_days, to_char(c.start_time, 'HH24:MI'),
			to_char(c.end_time, 'HH24:MI'), c.time_zone FROM pm.work_calendar c LEFT JOIN pm.org_unit ou ON ou.id = c.org_unit_id
			WHERE c.is_active AND NOT c.is_deleted AND (c.valid_from IS NULL OR c.valid_from <= current_date) AND (c.valid_to IS NULL OR c.valid_to >= current_date)
			ORDER BY c.org_unit_id IS NOT NULL, lower(ou.name), c.code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Resolved{}
		for rows.Next() {
			var x Resolved
			var code string
			var days []int16
			if err := rows.Scan(&code, &x.Name, &x.UnitCode, &x.UnitName, &days, &x.StartTime, &x.EndTime, &x.TimeZone); err != nil {
				return err
			}
			x.Code, x.WorkDays = &code, dayNames(days)
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("GET /pm/work-days", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		q := r.URL.Query()
		var p []apperr.Problem
		day := func(key, label string) time.Time {
			t, err := time.Parse(time.DateOnly, q.Get(key))
			if err != nil {
				p = append(p, apperr.Problem{Field: key, Message: label + " berformat YYYY-MM-DD."})
			}
			return t
		}
		from, to := day("from", "Tanggal awal"), day("to", "Tanggal akhir")
		unit := strings.TrimSpace(q.Get("unit"))
		if len(unit) > record.MaxCode || !record.Clean(unit) {
			p = append(p, apperr.Problem{Field: "unit", Message: "Kode unit tidak sah."})
		}
		if len(p) == 0 && (to.Before(from) || to.Sub(from) > (MaxRangeDays-1)*24*time.Hour) {
			p = append(p, apperr.Problem{Field: "to", Message: "Rentang tanggal 1 sampai 400 hari, tanggal akhir tidak sebelum tanggal awal."})
		}
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		out, err := Between(r.Context(), db, unit, from, to)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
