// Package workshift is the master "Shift Kerja" (menu pm.workShift): the working hours of a shift, its break, the
// tolerance for coming late or leaving early, and how far from the shift a punch still belongs to it. Read by the
// attendance service at GET /pm/work-shifts (package attendance). Times are the wall clock of the work place (HH:MM), not
// instants.
package workshift

import (
	"context"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

type Shift struct {
	record.Base
	Start string `json:"start"` // HH:MM
	End   string `json:"end"`   // HH:MM; not after Start = the next day
	Night bool   `json:"night"`
	Rules
}

// Rules are what the daily calculation needs besides the hours, in minutes.
type Rules struct {
	BreakStart     *string `json:"breakStart"` // HH:MM; nil: the break is taken freely within the shift
	BreakMinutes   int     `json:"breakMinutes"`
	LateTolerance  int     `json:"lateTolerance"`
	EarlyTolerance int     `json:"earlyTolerance"`
	// WindowBefore and WindowAfter: a punch belongs to the shift from so long before its start until so long after its end.
	WindowBefore int `json:"windowBefore"`
	WindowAfter  int `json:"windowAfter"`
}

type Input struct {
	record.Input
	Start, End string
	Night      bool
	Rules
}

const (
	day          = 24 * 60
	maxBreak     = 480
	maxTolerance = 240
	windowBefore = 180 // the default windows of a shift that leaves room for them
	windowAfter  = 360
)

var clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func minutes(hhmm string) int {
	return (int(hhmm[0]-'0')*10+int(hhmm[1]-'0'))*60 + int(hhmm[3]-'0')*10 + int(hhmm[4]-'0')
}

// Length is the minutes from start to end; an end not after the start is on the next day.
func Length(start, end string) int {
	n := minutes(end) - minutes(start)
	if n <= 0 {
		n += day
	}
	return n
}

// windows are the default minutes around a shift: 3 hours before and 6 after, less when the shift leaves less of the day.
func windows(length int) (before, after int) {
	free := day - length
	before = min(windowBefore, free/3)
	return before, min(windowAfter, free-before)
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	for _, f := range []struct {
		key, label string
		to         *string
	}{{"start", "Jam masuk", &in.Start}, {"end", "Jam pulang", &in.End}} {
		*f.to = record.RequiredText(v, f.key, f.label, 5, &p)
		if *f.to != "" && !p.Has(f.key) && !clock.MatchString(*f.to) {
			p.Add(f.key, fmt.Sprintf("%s harus jam 24 jam HH:MM, mis. 07:00.", f.label))
		}
	}
	in.Night = record.Bool(v, "night", "Shift malam", false, &p)
	hours := !p.Has("start") && !p.Has("end")
	if hours && in.End <= in.Start && !in.Night {
		p.Add("night", "Shift yang berakhir di hari berikutnya harus ditandai shift malam.")
	}

	length := day
	if hours {
		length = Length(in.Start, in.End)
	}
	in.BreakMinutes = upTo(v, "breakMinutes", "Lama istirahat (menit)", 0, maxBreak, &p)
	in.BreakStart = record.OptionalText(v, "breakStart", "Mulai istirahat", 5, &p)
	if in.BreakStart != nil && !p.Has("breakStart") && !clock.MatchString(*in.BreakStart) {
		p.Add("breakStart", "Mulai istirahat harus jam 24 jam HH:MM, mis. 12:00.")
	}
	if hours && !p.Has("breakMinutes") && !p.Has("breakStart") {
		switch {
		case in.BreakMinutes >= length:
			p.Add("breakMinutes", "Istirahat harus lebih pendek daripada shift.")
		case in.BreakStart != nil && in.BreakMinutes == 0:
			p.Add("breakMinutes", "Isi lama istirahat, atau kosongkan jam mulainya.")
		case in.BreakStart != nil:
			from := minutes(*in.BreakStart) - minutes(in.Start)
			if from < 0 {
				from += day
			}
			if from+in.BreakMinutes > length {
				p.Add("breakStart", "Istirahat harus berada di dalam jam shift.")
			}
		}
	}
	in.LateTolerance = upTo(v, "lateTolerance", "Toleransi terlambat (menit)", 0, maxTolerance, &p)
	in.EarlyTolerance = upTo(v, "earlyTolerance", "Toleransi pulang cepat (menit)", 0, maxTolerance, &p)
	if hours {
		if !p.Has("lateTolerance") && in.LateTolerance >= length {
			p.Add("lateTolerance", "Toleransi harus lebih pendek daripada shift.")
		}
		if !p.Has("earlyTolerance") && in.EarlyTolerance >= length {
			p.Add("earlyTolerance", "Toleransi harus lebih pendek daripada shift.")
		}
	}
	before, after := windows(length)
	in.WindowBefore = upTo(v, "windowBefore", "Absen sah sebelum masuk (menit)", before, day, &p)
	in.WindowAfter = upTo(v, "windowAfter", "Absen sah sesudah pulang (menit)", after, day, &p)
	if hours && !p.Has("windowBefore") && !p.Has("windowAfter") && length+in.WindowBefore+in.WindowAfter > day {
		p.Add("windowAfter", fmt.Sprintf("Shift dan batas absennya paling lama 24 jam, supaya satu absen tidak dihitung di dua hari. Sisa untuk sebelum masuk dan sesudah pulang: %d menit.", day-length))
	}
	return in, p
}

// upTo reads a whole number of minutes in [0, hi]; blank is def.
func upTo(v record.Values, key, label string, def, hi int, p *record.Problems) int {
	n := record.OptionalInt(v, key, label, 0, p)
	switch {
	case n == nil:
		return def
	case *n > hi:
		p.Add(key, fmt.Sprintf("%s paling besar %d.", label, hi))
		return def
	}
	return *n
}

func values(x Shift) record.Values {
	v := record.ValuesOf(x.Base)
	v["start"], v["end"], v["night"] = x.Start, x.End, x.Night
	v["breakStart"], v["breakMinutes"] = record.Opt(x.BreakStart), x.BreakMinutes
	v["lateTolerance"], v["earlyTolerance"] = x.LateTolerance, x.EarlyTolerance
	v["windowBefore"], v["windowAfter"] = x.WindowBefore, x.WindowAfter
	return v
}

func New(db *database.DB) *master.Service[Shift, Input] {
	return &master.Service[Shift, Input]{
		Spec: master.Spec[Shift, Input]{
			Menu: "pm.workShift", Table: "work_shift", Noun: "Shift", Import: importSpec(),
			Base: func(x *Shift) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func importSpec() *master.Import {
	clockCol := func(header, key, hint, example string, required bool) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Required: required, Text: true, Convert: clockCell, Hint: hint, Example: example, Width: 14}
	}
	number := func(header, key, hint, example string) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Convert: master.Integer, Hint: hint, Example: example, Width: 16}
	}
	return &master.Import{
		// Older shifts may share a name, so the master itself does not refuse one; a file that repeats a name is a mistake.
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MSF001"),
			master.NameColumn("Nama Shift", "Jam Kantor"),
			clockCol("Jam Masuk", "start", "Jam 24 jam HH:MM.", "08:00", true),
			clockCol("Jam Pulang", "end", "Jam 24 jam HH:MM. Bila tidak sesudah jam masuk, shift berakhir di hari berikutnya.", "17:00", true),
			{Header: "Shift Malam", Key: "night", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya bila shift berakhir di hari berikutnya. Kosong berarti Tidak.", Example: "Tidak", Width: 12},
			clockCol("Mulai Istirahat", "breakStart", "Kosong: istirahat diambil bebas di dalam shift.", "12:00", false),
			number("Lama Istirahat (menit)", "breakMinutes", "Tidak dihitung jam kerja. Kosong berarti 0.", "60"),
			number("Toleransi Terlambat (menit)", "lateTolerance", "Absen masuk sampai sekian menit setelah jam masuk belum terlambat. Kosong berarti 0.", "10"),
			number("Toleransi Pulang Cepat (menit)", "earlyTolerance", "Kosong berarti 0.", "0"),
			number("Absen Sah Sebelum Masuk (menit)", "windowBefore", "Kosong: 180, atau lebih pendek untuk shift panjang.", "180"),
			number("Absen Sah Sesudah Pulang (menit)", "windowAfter", "Kosong: 360, atau lebih pendek untuk shift panjang.", "360"),
		}, master.TailColumns()),
	}
}

type repo struct{ db *database.DB }

var cols = record.Columns + `, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI'), is_night, to_char(break_start, 'HH24:MI'),
	break_minutes, late_tolerance, early_tolerance, window_before, window_after`

func scan(row pgx.Row) (Shift, error) {
	var x Shift
	return x, x.Scan(row, &x.Start, &x.End, &x.Night, &x.BreakStart, &x.BreakMinutes, &x.LateTolerance, &x.EarlyTolerance, &x.WindowBefore, &x.WindowAfter)
}

func (r repo) List(ctx context.Context) ([]Shift, error) {
	return master.Rows(ctx, r.db, scan, `SELECT `+cols+` FROM pm.work_shift WHERE NOT is_deleted ORDER BY start_time, code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Shift, error) {
	q := `SELECT ` + cols + ` FROM pm.work_shift WHERE lower(code) = lower($1) AND NOT is_deleted`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Shift, error) {
	return master.One(ctx, r.db, scan, `INSERT INTO pm.work_shift (code, name, description, is_active, valid_from, valid_to, created_by,
		start_time, end_time, is_night, break_start, break_minutes, late_tolerance, early_tolerance, window_before, window_after)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8::time, $9::time, $10, $11::time, $12, $13, $14, $15, $16) RETURNING `+cols,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Start, in.End, in.Night,
		in.BreakStart, in.BreakMinutes, in.LateTolerance, in.EarlyTolerance, in.WindowBefore, in.WindowAfter)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Shift, error) {
	return master.One(ctx, r.db, scan, `UPDATE pm.work_shift SET name = $2, description = $3, is_active = $4, valid_from = $5::date,
		valid_to = $6::date, start_time = $7::time, end_time = $8::time, is_night = $9, break_start = $11::time, break_minutes = $12,
		late_tolerance = $13, early_tolerance = $14, window_before = $15, window_after = $16,
		updated_at = now(), updated_by = $10, version = version + 1
		WHERE id = $1 AND NOT is_deleted RETURNING `+cols, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Start, in.End, in.Night, actor,
		in.BreakStart, in.BreakMinutes, in.LateTolerance, in.EarlyTolerance, in.WindowBefore, in.WindowAfter)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "work_shift", id, actor)
}
