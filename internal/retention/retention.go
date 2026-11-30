// Package retention is the master "Jadwal Retensi Arsip" (JRA; e-Arsip, menu pm.retentionSchedule): how long records
// stay active with their unit and inactive with the records centre, what happens at the end (destroyed after an
// evaluation, kept permanently, or reviewed again), from what the count starts, and the regulation or policy behind
// it. Klasifikasi Arsip points to it; e-Arsip copies it onto a record when the record is registered. Nothing is ever
// destroyed by the date alone: e-Arsip only lists the records that are due.
package retention

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// FinalActions, Triggers and Events in form order, with the labels the form and the Excel template show.
var (
	FinalActions = []string{"destroy", "permanent", "review"}
	Triggers     = []string{"document_date", "year_end", "event"}
	Events       = []string{"contract_end", "employee_exit", "project_closed", "asset_disposed", "case_closed", "license_expired", "other"}

	FinalLabels   = map[string]string{"destroy": "Musnah", "permanent": "Permanen", "review": "Dinilai kembali"}
	TriggerLabels = map[string]string{"document_date": "Tanggal dokumen", "year_end": "Akhir tahun dokumen", "event": "Peristiwa"}
	EventLabels   = map[string]string{"contract_end": "Kontrak berakhir", "employee_exit": "Karyawan berhenti", "project_closed": "Proyek ditutup",
		"asset_disposed": "Aset dilepas", "case_closed": "Perkara selesai", "license_expired": "Izin berakhir", "other": "Peristiwa lain"}
)

type Schedule struct {
	record.Base
	ActiveYears   int     `json:"activeYears"`
	InactiveYears int     `json:"inactiveYears"`
	FinalAction   string  `json:"finalAction"`
	Trigger       string  `json:"trigger"`
	TriggerEvent  *string `json:"triggerEvent"`
	LegalBasis    *string `json:"legalBasis"`
}

type Input struct {
	record.Input
	ActiveYears, InactiveYears int
	FinalAction, Trigger       string
	TriggerEvent, LegalBasis   *string
}

func years(v record.Values, key, label string, p *record.Problems) int {
	n := record.OptionalInt(v, key, label, 0, p)
	switch {
	case p.Has(key):
		return 0
	case n == nil:
		p.Add(key, label+" wajib diisi (0 bila tidak ada).")
		return 0
	case *n > 100:
		p.Add(key, label+" paling lama 100 tahun.")
	}
	return *n
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.ActiveYears = years(v, "activeYears", "Masa aktif (tahun)", &p)
	in.InactiveYears = years(v, "inactiveYears", "Masa inaktif (tahun)", &p)
	in.FinalAction = record.Choice(v, "finalAction", "Keterangan akhir", FinalActions, &p)
	in.Trigger = record.ChoiceOr(v, "trigger", "Mulai dihitung dari", Triggers, "document_date", &p)
	if in.Trigger == "event" {
		e := record.Choice(v, "triggerEvent", "Peristiwa pemicu", Events, &p)
		if e != "" {
			in.TriggerEvent = &e
		}
	}
	in.LegalBasis = record.OptionalText(v, "legalBasis", "Dasar penetapan", 500, &p)
	return in, p
}

func values(x Schedule) record.Values {
	v := record.ValuesOf(x.Base)
	v["activeYears"], v["inactiveYears"], v["finalAction"], v["trigger"] = x.ActiveYears, x.InactiveYears, x.FinalAction, x.Trigger
	v["triggerEvent"], v["legalBasis"] = record.Opt(x.TriggerEvent), record.Opt(x.LegalBasis)
	return v
}

var cols = []string{"active_years::int", "inactive_years::int", "final_action", "trigger_kind", "trigger_event", "legal_basis"}

func scan(row pgx.Row) (Schedule, error) {
	var x Schedule
	return x, x.Scan(row, &x.ActiveYears, &x.InactiveYears, &x.FinalAction, &x.Trigger, &x.TriggerEvent, &x.LegalBasis)
}

func New(db *database.DB) *master.Service[Schedule, Input] {
	return &master.Service[Schedule, Input]{
		Spec: master.Spec[Schedule, Input]{
			Menu: "pm.retentionSchedule", Table: "retention_schedule", Noun: "Jadwal retensi", Import: importSpec(),
			Base: func(x *Schedule) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Schedule, p record.Problems) (record.Problems, error) {
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "retention_schedule", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Jadwal retensi %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Schedule, Input]{DB: db, Table: "retention_schedule", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				return []any{in.ActiveYears, in.InactiveYears, in.FinalAction, in.Trigger, in.TriggerEvent, in.LegalBasis}
			},
			Order: "lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
