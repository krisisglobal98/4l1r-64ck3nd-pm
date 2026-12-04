// Package employmentstatus is the master "Jenis Hubungan Kerja" (Employee Management, menu pm.employmentStatus; called
// Status Kepegawaian until stage 0 of Employee Management): the kinds of employment — permanent (PKWTT), fixed-term
// (PKWT), daily, internship, outsourced. A probation period is a date of the employment, not a kind; the lifecycle
// (candidate, active, leaving, left) is Employee Management's.
package employmentstatus

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Categories of employment.
var Categories = []string{"permanent", "contract", "daily", "intern", "outsourced"}

// CategoryLabels name the categories as the form shows them.
var CategoryLabels = map[string]string{"permanent": "Tetap (PKWTT)", "contract": "Kontrak (PKWT)", "daily": "Harian lepas",
	"intern": "Magang", "outsourced": "Alih daya"}

type Status struct {
	record.Base
	Category        string `json:"category"`
	Permanent       bool   `json:"permanent"`      // read only: category permanent
	ContractMonths  int    `json:"contractMonths"` // 0 = no fixed term
	RequiresEndDate bool   `json:"requiresEndDate"`
}

type Input struct {
	record.Input
	Category        string
	ContractMonths  int
	RequiresEndDate bool
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	// Older clients send only "permanent": it still picks the category.
	def := "contract"
	if record.Bool(v, "permanent", "Karyawan tetap", false, &p) {
		def = "permanent"
	}
	in.Category = record.ChoiceOr(v, "category", "Kategori", Categories, def, &p)
	if n := record.OptionalInt(v, "contractMonths", "Lama kontrak (bulan)", 0, &p); n != nil {
		in.ContractMonths = *n
	}
	in.RequiresEndDate = record.Bool(v, "requiresEndDate", "Wajib tanggal akhir", in.Category == "contract", &p)
	switch {
	case p.Has("contractMonths"):
	case in.ContractMonths > 120:
		p.Add("contractMonths", "Lama kontrak (bulan) paling banyak 120.")
	case in.Category == "permanent" && in.ContractMonths > 0:
		p.Add("contractMonths", "Karyawan tetap tidak punya lama kontrak; isi 0.")
	}
	if in.Category == "permanent" && in.RequiresEndDate && !p.Has("requiresEndDate") {
		p.Add("requiresEndDate", fmt.Sprintf("Hubungan kerja %s tidak punya tanggal akhir.", CategoryLabels["permanent"]))
	}
	return in, p
}

func values(x Status) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["contractMonths"], v["requiresEndDate"] = x.Category, x.ContractMonths, x.RequiresEndDate
	return v
}

func New(db *database.DB) *master.Service[Status, Input] {
	return &master.Service[Status, Input]{
		Spec: master.Spec[Status, Input]{
			Menu: "pm.employmentStatus", Table: "employment_status", Noun: "Jenis hubungan kerja",
			Base: func(x *Status) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var cols = record.Columns + `, category, is_permanent, contract_months, requires_end_date`

func scan(row pgx.Row) (Status, error) {
	var x Status
	return x, x.Scan(row, &x.Category, &x.Permanent, &x.ContractMonths, &x.RequiresEndDate)
}

func (r repo) List(ctx context.Context) ([]Status, error) {
	return master.Rows(ctx, r.db, scan, `SELECT `+cols+` FROM pm.employment_status WHERE NOT is_deleted ORDER BY code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Status, error) {
	q := `SELECT ` + cols + ` FROM pm.employment_status WHERE lower(code) = lower($1) AND NOT is_deleted`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Status, error) {
	return master.One(ctx, r.db, scan, `INSERT INTO pm.employment_status (code, name, description, is_active, valid_from, valid_to, created_by,
		category, is_permanent, contract_months, requires_end_date) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $11, $9, $10) RETURNING `+cols,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Category, in.ContractMonths, in.RequiresEndDate, in.Category == "permanent")
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Status, error) {
	return master.One(ctx, r.db, scan, `UPDATE pm.employment_status SET name = $2, description = $3, is_active = $4, valid_from = $5::date,
		valid_to = $6::date, category = $7, is_permanent = $11, contract_months = $8, requires_end_date = $10, updated_at = now(),
		updated_by = $9, version = version + 1
		WHERE id = $1 AND NOT is_deleted RETURNING `+cols, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Category, in.ContractMonths, actor,
		in.RequiresEndDate, in.Category == "permanent")
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "employment_status", id, actor)
}
