// Package workcalendar is the master "Kalender Kerja" (Kalender Perusahaan, menu pm.workCalendar): the working days
// and hours of an Unit Organisasi on its own clock (WIB, WITA, WIT, …). A unit without a calendar follows its parent,
// up to the company default (the calendar without a unit). Shifts and local exceptions belong to other modules.
//
// GET /pm/work-days answers, for a unit and a range of dates, which days are working days: the unit's calendar minus
// the Hari Libur of the company. Every module that counts working days (leave, projects, the calendar) asks it.
package workcalendar

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // zones also on hosts without a zoneinfo database

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Days are the weekdays as the form names them, Monday first (ISO 8601: mon = 1 … sun = 7).
var Days = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// DayLabels name them as the form and the Excel template show them.
var DayLabels = map[string]string{"mon": "Senin", "tue": "Selasa", "wed": "Rabu", "thu": "Kamis", "fri": "Jumat", "sat": "Sabtu", "sun": "Minggu"}

// Defaults of a calendar whose form leaves them empty, and of a company without any calendar.
const (
	DefaultZone  = "Asia/Jakarta"
	DefaultStart = "08:00"
	DefaultEnd   = "17:00"
)

// DefaultDays are Monday to Friday.
var DefaultDays = []string{"mon", "tue", "wed", "thu", "fri"}

type WorkCalendar struct {
	record.Base
	UnitID    *string  `json:"unitId"`
	UnitCode  *string  `json:"unitCode"`
	UnitName  *string  `json:"unitName"` // read only
	WorkDays  []string `json:"workDays"`
	StartTime string   `json:"startTime"` // HH:MM on the calendar's clock
	EndTime   string   `json:"endTime"`
	TimeZone  string   `json:"timeZone"`
}

type Input struct {
	record.Input
	UnitCode  *string
	UnitID    *string
	WorkDays  []string
	StartTime string
	EndTime   string
	TimeZone  string
}

var (
	clock       = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	zonePattern = regexp.MustCompile(`^[A-Za-z_]+(/[A-Za-z0-9_+-]+){0,2}$`)
)

func minutes(hhmm string) int {
	var h, m int
	fmt.Sscanf(hhmm, "%d:%d", &h, &m)
	return h*60 + m
}

// isoDays turns day names into ISO weekday numbers, ascending.
func isoDays(days []string) []int16 {
	out := make([]int16, 0, len(days))
	for i, d := range Days {
		if slices.Contains(days, d) {
			out = append(out, int16(i+1))
		}
	}
	return out
}

func dayNames(iso []int16) []string {
	out := []string{}
	for _, n := range iso {
		if n >= 1 && n <= 7 {
			out = append(out, Days[n-1])
		}
	}
	return out
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.UnitCode = record.OptionalText(v, "unitCode", "Unit organisasi", record.MaxCode, &p)
	if _, sent := v["workDays"]; !sent || v["workDays"] == nil {
		in.WorkDays = append([]string(nil), DefaultDays...)
	} else {
		for _, d := range record.Codes(v, "workDays", "Hari kerja", &p) {
			d = strings.ToLower(d)
			if !slices.Contains(Days, d) {
				p.Add("workDays", fmt.Sprintf("Hari \"%s\" tidak dikenal; pakai mon, tue, wed, thu, fri, sat, sun.", d))
				continue
			}
			in.WorkDays = append(in.WorkDays, d)
		}
		if len(in.WorkDays) == 0 && !p.Has("workDays") {
			p.Add("workDays", "Pilih minimal satu hari kerja.")
		}
	}
	for _, f := range []struct {
		key, label, def string
		dst             *string
	}{{"startTime", "Jam masuk", DefaultStart, &in.StartTime}, {"endTime", "Jam pulang", DefaultEnd, &in.EndTime}} {
		*f.dst = f.def
		if s := record.OptionalText(v, f.key, f.label, 5, &p); s != nil && !p.Has(f.key) {
			if !clock.MatchString(*s) {
				p.Add(f.key, fmt.Sprintf("%s berformat HH:MM, mis. %s.", f.label, f.def))
				continue
			}
			*f.dst = *s
		}
	}
	if !p.Has("startTime") && !p.Has("endTime") && minutes(in.EndTime) <= minutes(in.StartTime) {
		p.Add("endTime", "Jam pulang harus setelah jam masuk.")
	}
	in.TimeZone = DefaultZone
	if z := record.OptionalText(v, "timeZone", "Zona waktu", 40, &p); z != nil && !p.Has("timeZone") {
		in.TimeZone = *z
		if _, err := time.LoadLocation(*z); err != nil || !zonePattern.MatchString(*z) {
			p.Add("timeZone", fmt.Sprintf("Zona waktu \"%s\" tidak dikenal; pakai nama IANA, mis. Asia/Jakarta (WIB).", *z))
		}
	}
	return in, p
}

func values(x WorkCalendar) record.Values {
	v := record.ValuesOf(x.Base)
	days := make([]any, len(x.WorkDays))
	for i, d := range x.WorkDays {
		days[i] = d
	}
	v["unitCode"], v["workDays"], v["startTime"], v["endTime"], v["timeZone"] = record.Opt(x.UnitCode), days, x.StartTime, x.EndTime, x.TimeZone
	return v
}

func New(db *database.DB) *master.Service[WorkCalendar, Input] {
	return &master.Service[WorkCalendar, Input]{
		Spec: master.Spec[WorkCalendar, Input]{
			Menu: "pm.workCalendar", Table: "work_calendar", Noun: "Kalender kerja", Import: importSpec(db),
			Base: func(x *WorkCalendar) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *WorkCalendar, p record.Problems) (record.Problems, error) {
				self := ""
				var keptUnit *string
				if stored != nil {
					self, keptUnit = stored.ID, stored.UnitID
				}
				u, err := refs.Pick(ctx, db, "org_unit", "unitCode", "Unit organisasi", in.UnitCode, keptUnit, &p)
				if err != nil {
					return p, err
				}
				in.UnitID = nil
				if u != nil {
					in.UnitID = &u.ID
				}
				if p.Has("unitCode") {
					return p, nil
				}
				var code, name string
				err = db.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.work_calendar WHERE org_unit_id IS NOT DISTINCT FROM $1::uuid AND NOT is_deleted
					AND id::text <> $2`, in.UnitID, self).Scan(&code, &name)
				switch {
				case err == nil && u == nil:
					p.Add("unitCode", fmt.Sprintf("Kalender bawaan perusahaan sudah ada (%s %s); pilih unit, atau ubah kalender itu.", code, name))
				case err == nil:
					p.Add("unitCode", fmt.Sprintf("Unit %s sudah punya kalender kerja (%s %s).", u.Name, code, name))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.org_unit_id, u.code, u.name, x.work_days, to_char(x.start_time, 'HH24:MI'),
	to_char(x.end_time, 'HH24:MI'), x.time_zone FROM pm.work_calendar x LEFT JOIN pm.org_unit u ON u.id = x.org_unit_id`

func scan(row pgx.Row) (WorkCalendar, error) {
	var x WorkCalendar
	var days []int16
	err := x.Scan(row, &x.UnitID, &x.UnitCode, &x.UnitName, &days, &x.StartTime, &x.EndTime, &x.TimeZone)
	x.WorkDays = dayNames(days)
	return x, err
}

func (r repo) List(ctx context.Context) ([]WorkCalendar, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.org_unit_id IS NOT NULL, lower(u.name), x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (WorkCalendar, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (WorkCalendar, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (WorkCalendar, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.work_calendar (code, name, description, is_active, valid_from, valid_to, created_by,
		org_unit_id, work_days, start_time, end_time, time_zone) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10::time, $11::time, $12) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.UnitID, isoDays(in.WorkDays), in.StartTime, in.EndTime, in.TimeZone).Scan(&id); err != nil {
		return WorkCalendar{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (WorkCalendar, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.work_calendar SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		org_unit_id = $7, work_days = $8, start_time = $9::time, end_time = $10::time, time_zone = $11, updated_at = now(), updated_by = $12,
		version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.UnitID,
		isoDays(in.WorkDays), in.StartTime, in.EndTime, in.TimeZone, actor); err != nil {
		return WorkCalendar{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "work_calendar", id, actor)
}
