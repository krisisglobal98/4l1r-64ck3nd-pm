// Package changereason is the master "Alasan Perubahan" (Employee Management, menu pm.changeReason): why an
// employee's assignment changes (mutasi, rotasi, promosi, demosi, penugasan sementara, reorganisasi), why the
// employment status changes (pengangkatan tetap, perpanjangan kontrak), why an employment ends (mengundurkan diri,
// akhir kontrak, PHK, pensiun, meninggal dunia) and why a record is corrected. A leaving reason says whether the
// leaving is voluntary (turnover reports); a reason may require a decree or letter to be attached.
package changereason

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Events a reason belongs to.
var Events = []string{"assignment", "status", "exit", "correction"}

// EventLabels name the events as the form and the Excel template show them.
var EventLabels = map[string]string{"assignment": "Perubahan penugasan", "status": "Perubahan status kepegawaian",
	"exit": "Berakhirnya hubungan kerja", "correction": "Koreksi data"}

type Reason struct {
	record.Base
	Event            string `json:"event"`
	Voluntary        *bool  `json:"voluntary"` // exit only
	RequiresDocument bool   `json:"requiresDocument"`
}

type Input struct {
	record.Input
	Event            string
	Voluntary        *bool
	RequiresDocument bool
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Event = record.ChoiceOr(v, "event", "Jenis kejadian", Events, "", &p)
	if in.Event == "" && !p.Has("event") {
		p.Add("event", "Pilih jenis kejadian.")
	}
	in.RequiresDocument = record.Bool(v, "requiresDocument", "Wajib dokumen", false, &p)
	vol := record.Bool(v, "voluntary", "Atas kemauan sendiri", false, &p)
	if in.Event == "exit" {
		in.Voluntary = &vol
	}
	return in, p
}

func values(x Reason) record.Values {
	v := record.ValuesOf(x.Base)
	v["event"], v["voluntary"], v["requiresDocument"] = x.Event, x.Voluntary != nil && *x.Voluntary, x.RequiresDocument
	return v
}

var cols = []string{"event", "voluntary", "requires_document"}

func scan(row pgx.Row) (Reason, error) {
	var x Reason
	return x, x.Scan(row, &x.Event, &x.Voluntary, &x.RequiresDocument)
}

func New(db *database.DB) *master.Service[Reason, Input] {
	return &master.Service[Reason, Input]{
		Spec: master.Spec[Reason, Input]{
			Menu: "pm.changeReason", Table: "change_reason", Noun: "Alasan perubahan", Import: importSpec(),
			Base: func(x *Reason) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Reason, p record.Problems) (record.Problems, error) {
				if stored != nil && stored.Event != in.Event && !p.Has("event") {
					// The modules keep the reason's code on their records: a mutation must not turn into a resignation.
					p.Add("event", "Jenis kejadian tidak dapat diubah; buat alasan baru untuk kejadian lain.")
				}
				if in.Name == "" || p.Has("name") || p.Has("event") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				var other string
				err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.change_reason WHERE event = $1 AND lower(name) = lower($2) AND NOT is_deleted
					AND id::text <> $3`, in.Event, in.Name, self).Scan(&other)
				switch {
				case err == nil:
					p.Add("name", fmt.Sprintf("Alasan %s untuk %s sudah ada (%s).", in.Name, EventLabels[in.Event], other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: master.TableRepo[Reason, Input]{DB: db, Table: "change_reason", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.Event, in.Voluntary, in.RequiresDocument} },
			Order: "array_position(ARRAY['assignment','status','exit','correction']::varchar[], event), lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
