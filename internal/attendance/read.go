package attendance

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/workshift"
)

// live is the filter of a record in use today.
const live = `x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)`

// head is what every answer starts with. InUse is false for a record that is inactive, or out of its validity today: the
// attendance service still needs it for schedules and days of the past.
type head struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	InUse bool   `json:"inUse"`
}

type ShiftView struct {
	head
	Start string `json:"start"`
	End   string `json:"end"`
	workshift.Rules
}

type PatternView struct {
	head
	Anchor        string `json:"anchor"`
	Days          []Day  `json:"days"`
	FollowHoliday bool   `json:"followHoliday"`
}

type CodeView struct {
	head
	Symbol        string `json:"symbol"`
	Category      string `json:"category"`
	CountsWorkday bool   `json:"countsWorkday"`
	Paid          bool   `json:"paid"`
	CutsWage      bool   `json:"cutsWage"`
	Color         string `json:"color"`
}

type LeaveView struct {
	head
	Description *string `json:"description"`
	LeaveRules
}

// ReadRoutes serves the masters to every signed-in user (Employee Self Service, and the attendance service with its
// service token), whatever their rights on the masters themselves. ?all=true adds what is no longer in use (inUse false).
//
//	GET /pm/work-shifts        by start: [{code, name, inUse, start, end, breakStart, breakMinutes, lateTolerance, earlyTolerance,
//	                           windowBefore, windowAfter}]; an end not after the start is on the next day; minutes
//	GET /pm/work-patterns      in order: [{code, name, inUse, anchor, days: [{shiftCode}], followHoliday}]; shiftCode null = off
//	GET /pm/attendance-codes   in order: [{code, name, inUse, symbol, category, countsWorkday, paid, cutsWage, color}]; the
//	                           first of a category is the one the daily calculation uses
//	GET /pm/leave-types        in order: [{code, name, inUse, description, …the rules of the type}]
//	GET /pm/overtime-rules     the latest start first: [{code, name, inUse, active, validFrom, validTo, …the rule}]; the rule of
//	                           a date is the first active one in force on it
//	GET /pm/attendance-locations  by name: [{code, name, inUse, workLocationCode, workLocationName, latitude, longitude, radius}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	route(mux, db, "GET /pm/work-shifts", `SELECT x.code, x.name, `+live+`, to_char(x.start_time, 'HH24:MI'), to_char(x.end_time, 'HH24:MI'), to_char(x.break_start, 'HH24:MI'),
		x.break_minutes, x.late_tolerance, x.early_tolerance, x.window_before, x.window_after FROM pm.work_shift x`, `x.start_time, x.code`,
		func(rows pgx.Rows) (v ShiftView, err error) {
			return v, rows.Scan(&v.Code, &v.Name, &v.InUse, &v.Start, &v.End, &v.BreakStart, &v.BreakMinutes, &v.LateTolerance, &v.EarlyTolerance, &v.WindowBefore, &v.WindowAfter)
		})
	route(mux, db, "GET /pm/work-patterns", `SELECT x.code, x.name, `+live+`, x.anchor, x.days, x.follow_holiday FROM pm.work_pattern x`, byOrder("x."),
		func(rows pgx.Rows) (v PatternView, err error) {
			var days []byte
			if err := rows.Scan(&v.Code, &v.Name, &v.InUse, &v.Anchor, &days, &v.FollowHoliday); err != nil {
				return v, err
			}
			return v, json.Unmarshal(days, &v.Days)
		})
	route(mux, db, "GET /pm/attendance-codes", `SELECT x.code, x.name, `+live+`, x.symbol, x.category, x.counts_workday, x.paid, x.cuts_wage, x.color FROM pm.attendance_code x`, byOrder("x."),
		func(rows pgx.Rows) (v CodeView, err error) {
			return v, rows.Scan(&v.Code, &v.Name, &v.InUse, &v.Symbol, &v.Category, &v.CountsWorkday, &v.Paid, &v.CutsWage, &v.Color)
		})
	cols := ""
	for _, c := range leaveCols {
		cols += ", x." + c
	}
	route(mux, db, "GET /pm/leave-types", `SELECT x.code, x.name, `+live+`, x.description`+cols+` FROM pm.leave_type x`, byOrder("x."),
		func(rows pgx.Rows) (v LeaveView, err error) {
			return v, rows.Scan(append([]any{&v.Code, &v.Name, &v.InUse, &v.Description}, v.targets()...)...)
		})
	overtimeRead(mux, db)
	locationRead(mux, db)
}

func route[T any](mux *http.ServeMux, db *database.DB, pattern, sql, order string, scan func(pgx.Rows) (T, error)) {
	mux.Handle(pattern, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		where := live
		if r.URL.Query().Get("all") == "true" {
			where = `NOT x.is_deleted`
		}
		out, err := collect(r.Context(), db, sql+` WHERE `+where+` ORDER BY `+order, scan)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}

func collect[T any](ctx context.Context, db *database.DB, sql string, scan func(pgx.Rows) (T, error)) ([]T, error) {
	rows, err := db.Q(ctx).Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		x, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
