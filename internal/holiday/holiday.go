// Package holiday is the master "Hari Libur" (Kalender Perusahaan, menu pm.holiday): national holidays, collective
// leave (cuti bersama) and company holidays, for the whole company, one per date. A holiday is a calendar day without
// time or zone. Local holidays of part of a unit (a regional election) are owned by another module; the calendar only
// shows them.
package holiday

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Kinds of a holiday, in form order.
var Kinds = []string{"national", "joint", "company"}

// KindLabels name the kinds as the form and the Excel template show them.
var KindLabels = map[string]string{"national": "Libur nasional", "joint": "Cuti bersama", "company": "Libur perusahaan"}

type Holiday struct {
	record.Base
	Date string `json:"date"` // YYYY-MM-DD
	Kind string `json:"kind"`
}

type Input struct {
	record.Input
	Date string
	Kind string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	if d := record.OptionalDate(v, "date", "Tanggal", &p); d != nil {
		in.Date = *d
		if t, _ := time.Parse(time.DateOnly, *d); t.Year() < 2000 || t.Year() > 2100 {
			p.Add("date", "Tanggal di antara tahun 2000 dan 2100.")
		}
	} else if !p.Has("date") {
		p.Add("date", "Tanggal wajib diisi.")
	}
	in.Kind = record.Choice(v, "kind", "Jenis", Kinds, &p)
	return in, p
}

func values(x Holiday) record.Values {
	v := record.ValuesOf(x.Base)
	v["date"], v["kind"] = x.Date, x.Kind
	return v
}

func New(db *database.DB) *master.Service[Holiday, Input] {
	return &master.Service[Holiday, Input]{
		Spec: master.Spec[Holiday, Input]{
			Menu: "pm.holiday", Table: "holiday", Noun: "Hari libur", Import: importSpec(),
			Base: func(x *Holiday) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Holiday, p record.Problems) (record.Problems, error) {
				if in.Date == "" || p.Has("date") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				var code, name string
				err := db.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.holiday WHERE holiday_date = $1::date AND NOT is_deleted AND id::text <> $2`,
					in.Date, self).Scan(&code, &name)
				switch {
				case err == nil:
					p.Add("date", fmt.Sprintf("Tanggal %s sudah tercatat sebagai %s (%s).", in.Date, name, code))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: master.TableRepo[Holiday, Input]{DB: db, Table: "holiday", Cols: []string{"holiday_date::text", "kind"},
			Scan: func(row pgx.Row) (Holiday, error) {
				var x Holiday
				return x, x.Scan(row, &x.Date, &x.Kind)
			},
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.Date, in.Kind} },
			Order: "holiday_date DESC, code",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
