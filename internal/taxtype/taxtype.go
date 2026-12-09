// Package taxtype is the master "Jenis Pajak" (Keuangan & Pajak, menu pm.taxType): PPN and PPh kinds with their
// tariff and the share of the amount that is taxed (DPP), valid for a period (valid_from–valid_to, as tariffs change;
// a transaction uses the one valid on its date). PPN/PPnBM are added on top; PPh is withheld by the payer. ALIR keeps
// the rates the company's tax team sets; it does not decide them.
package taxtype

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Categories of tax.
var Categories = []string{"PPN", "PPNBM", "PPH21", "PPH22", "PPH23", "PPH4_2", "PPH15", "PPH26", "OTHER"}

type TaxType struct {
	record.Base
	Category     string  `json:"category"`
	RatePct      float64 `json:"ratePct"`
	BasePct      float64 `json:"basePct"`
	EffectivePct float64 `json:"effectivePct"` // rate × base share: what is charged on the full amount
	Method       string  `json:"method"`       // added | withheld
	TaxCode      *string `json:"taxCode"`
	// Inclusive: the price already holds the tax (PPN taken out of the amount, not added on top).
	Inclusive bool `json:"inclusive"`
}

type Input struct {
	record.Input
	Category  string
	RatePct   float64
	BasePct   float64
	Method    string
	TaxCode   *string
	Inclusive bool
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Category = strings.ToUpper(record.Choice(v, "category", "Kategori pajak", Categories, &p))
	if r := record.Decimal(v, "ratePct", "Tarif (%)", 0, 100, 4, true, &p); r != nil {
		in.RatePct = *r
	}
	in.BasePct = 100
	if b := record.Decimal(v, "basePct", "Dasar pengenaan (%)", 0.0001, 100, 4, false, &p); b != nil {
		in.BasePct = *b
	}
	def := "withheld"
	if in.Category == "PPN" || in.Category == "PPNBM" {
		def = "added"
	}
	in.Method = record.ChoiceOr(v, "method", "Cara", []string{"added", "withheld"}, def, &p)
	if !p.Has("method") && !p.Has("category") {
		switch {
		case (in.Category == "PPN" || in.Category == "PPNBM") && in.Method != "added":
			p.Add("method", "PPN dan PPnBM ditambahkan ke tagihan, bukan dipotong.")
		case strings.HasPrefix(in.Category, "PPH") && in.Method != "withheld":
			p.Add("method", "PPh dipotong oleh pembayar, bukan ditambahkan.")
		}
	}
	in.TaxCode = record.OptionalText(v, "taxCode", "Kode pajak", 20, &p)
	in.Inclusive = record.Bool(v, "inclusive", "Harga sudah termasuk pajak", false, &p)
	if in.Inclusive && in.Method != "added" && !p.Has("method") {
		p.Add("inclusive", "Harga termasuk pajak hanya untuk pajak yang ditambahkan ke tagihan (PPN).")
	}
	return in, p
}

func values(x TaxType) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["ratePct"], v["basePct"], v["method"], v["taxCode"] = x.Category, x.RatePct, x.BasePct, x.Method, nil
	v["inclusive"] = x.Inclusive
	if x.TaxCode != nil {
		v["taxCode"] = *x.TaxCode
	}
	return v
}

func New(db *database.DB) *master.Service[TaxType, Input] {
	return &master.Service[TaxType, Input]{
		Spec: master.Spec[TaxType, Input]{
			Menu: "pm.taxType", Table: "tax_type", Noun: "Jenis pajak", Import: importSpec(db),
			Base: func(x *TaxType) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var cols = record.Columns + `, category, rate_pct, base_pct, method, tax_code, is_inclusive`

func scan(row pgx.Row) (TaxType, error) {
	var x TaxType
	err := x.Scan(row, &x.Category, &x.RatePct, &x.BasePct, &x.Method, &x.TaxCode, &x.Inclusive)
	x.EffectivePct = math.Round(x.RatePct*x.BasePct/100*10000) / 10000
	return x, err
}

func (r repo) List(ctx context.Context) ([]TaxType, error) {
	return master.Rows(ctx, r.db, scan, `SELECT `+cols+` FROM pm.tax_type WHERE NOT is_deleted ORDER BY category, valid_from NULLS FIRST, code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (TaxType, error) {
	q := `SELECT ` + cols + ` FROM pm.tax_type WHERE lower(code) = lower($1) AND NOT is_deleted`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (TaxType, error) {
	return master.One(ctx, r.db, scan, `INSERT INTO pm.tax_type (code, name, description, is_active, valid_from, valid_to, created_by, category, rate_pct, base_pct, method, tax_code, is_inclusive)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13) RETURNING `+cols,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Category, in.RatePct, in.BasePct, in.Method, in.TaxCode, in.Inclusive)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (TaxType, error) {
	return master.One(ctx, r.db, scan, `UPDATE pm.tax_type SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		category = $7, rate_pct = $8, base_pct = $9, method = $10, tax_code = $11, is_inclusive = $13, updated_at = now(), updated_by = $12, version = version + 1
		WHERE id = $1 AND NOT is_deleted RETURNING `+cols, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Category, in.RatePct, in.BasePct, in.Method, in.TaxCode, actor, in.Inclusive)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "tax_type", id, actor)
}

// On is the tax of the same kind as code (the same Kode pajak, else name, and category) valid on date: tariffs change
// by period (PPN 1: 10% x DPP 10% until 31 Mar 2022, 11% x 10% from 1 Apr 2022), each period its own record with
// Berlaku dari/sampai. Without one valid then, the tax type of code itself.
func On(ctx context.Context, db *database.DB, code, date string) (TaxType, error) {
	r := repo{db}
	x, err := r.Get(ctx, code, false)
	if err != nil {
		return x, err
	}
	if (x.ValidFrom == nil || *x.ValidFrom <= date) && (x.ValidTo == nil || *x.ValidTo >= date) {
		return x, nil
	}
	kind := x.Name
	if x.TaxCode != nil && *x.TaxCode != "" {
		kind = *x.TaxCode
	}
	y, err := master.One(ctx, db, scan, `SELECT `+cols+` FROM pm.tax_type WHERE NOT is_deleted AND category = $1
		AND lower(coalesce(nullif(tax_code, ''), name)) = lower($2)
		AND (valid_from IS NULL OR valid_from <= $3::date) AND (valid_to IS NULL OR valid_to >= $3::date)
		ORDER BY valid_from DESC NULLS LAST, code LIMIT 1`, x.Category, kind, date)
	if errors.Is(err, master.ErrNotFound) {
		return x, nil
	}
	return y, err
}

// Routes registers the master and GET <base>/lookup?code=MPJ001&date=YYYY-MM-DD: the tax of code's kind valid on
// the date (date: today in UTC).
func Routes(mux *http.ServeMux, base string, db *database.DB) {
	mux.Handle("GET "+base+"/lookup", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), "pm.taxType", "read"); err != nil {
			return err
		}
		code, date := r.URL.Query().Get("code"), r.URL.Query().Get("date")
		if date == "" {
			date = time.Now().UTC().Format(time.DateOnly)
		}
		var p record.Problems
		if code == "" || !record.LookupKey(code) {
			p.Add("code", "Kode jenis pajak wajib diisi, mis. code=MPJ001.")
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			p.Add("date", "Tanggal berformat YYYY-MM-DD.")
		}
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		x, err := On(r.Context(), db, code, date)
		if errors.Is(err, master.ErrNotFound) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, x)
	}))
	master.Routes(mux, base, New(db))
}
