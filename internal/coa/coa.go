// Package coa is the master "Bagan Akun (COA)" (Keuangan & Pajak, menu pm.account): the accounts the Finance module
// journals to. As accounting applications (Accurate, Zahir) keep them: the company's own account number, a name, an
// account type that fixes the normal balance, header accounts grouping detail accounts of the same type, and an
// optional currency for a foreign-currency account. Kode Biaya points to a revenue and a cost account here.
package coa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Types are the account types, in the order of a balance sheet then an income statement.
var Types = []string{"cash_bank", "receivable", "inventory", "other_current_asset", "fixed_asset", "accumulated_depreciation", "other_asset",
	"payable", "other_current_liability", "long_term_liability", "equity", "revenue", "cogs", "expense", "other_income", "other_expense"}

// TypeLabels name the types as the forms and the Excel template show them.
var TypeLabels = map[string]string{
	"cash_bank": "Kas & Bank", "receivable": "Piutang Usaha", "inventory": "Persediaan", "other_current_asset": "Aset Lancar Lainnya",
	"fixed_asset": "Aset Tetap", "accumulated_depreciation": "Akumulasi Penyusutan", "other_asset": "Aset Lainnya", "payable": "Utang Usaha",
	"other_current_liability": "Utang Lancar Lainnya", "long_term_liability": "Utang Jangka Panjang", "equity": "Ekuitas", "revenue": "Pendapatan",
	"cogs": "Harga Pokok Penjualan", "expense": "Beban", "other_income": "Pendapatan Lain-lain", "other_expense": "Beban Lain-lain",
}

// NormalBalance is debit for assets, cost of sales and expenses; credit otherwise (accumulated depreciation too).
func NormalBalance(t string) string {
	switch t {
	case "cash_bank", "receivable", "inventory", "other_current_asset", "fixed_asset", "other_asset", "cogs", "expense", "other_expense":
		return "debit"
	}
	return "credit"
}

// ControlKinds mark the accounts only a module journals to (their subledger keeps the detail): a manual journal
// never posts to them, so the subledger and the general ledger always agree.
var (
	ControlKinds  = []string{"none", "receivable", "payable", "asset", "inventory", "bank"}
	ControlLabels = map[string]string{"none": "Bukan akun kontrol", "receivable": "Piutang", "payable": "Utang", "asset": "Aset tetap",
		"inventory": "Persediaan", "bank": "Kas & bank"}
	// CashFlowCategories group cash-flow lines (direct method) by the account a cash line is posted against.
	CashFlowCategories = []string{"none", "operating", "investing", "financing"}
	CashFlowLabels     = map[string]string{"none": "Tidak dikategorikan", "operating": "Operasi", "investing": "Investasi", "financing": "Pendanaan"}
	// DimensionRules: what a journal line on the account does with a dimension (others are optional).
	DimensionRules      = []string{"required", "forbidden"}
	DimensionRuleLabels = map[string]string{"required": "Wajib", "forbidden": "Dilarang"}
)

// DimensionRule is one dimension rule of an account.
type DimensionRule struct {
	DimensionCode  string `json:"dimensionCode"`
	DimensionAlias string `json:"dimensionAlias"`
	Rule           string `json:"rule"`
	dimensionID    string
}

const maxDimensionRules = 20

// Revenue / Cost are the types a Kode Biaya's revenue and cost accounts may have.
var (
	Revenue = []string{"revenue", "other_income"}
	Cost    = []string{"cogs", "expense", "other_expense"}
)

type Account struct {
	record.Base
	AccountNo        string          `json:"accountNo"`
	AccountType      string          `json:"accountType"`
	NormalBalance    string          `json:"normalBalance"`
	Header           bool            `json:"header"`
	ParentID         *string         `json:"parentId"`
	ParentCode       *string         `json:"parentCode"`
	CurrencyID       *string         `json:"currencyId"`
	CurrencyCode     *string         `json:"currencyCode"`
	ControlKind      string          `json:"controlKind"`
	CashFlowCategory string          `json:"cashFlowCategory"`
	AllowDetail      bool            `json:"allowDetail"`
	TemplateAccount  *string         `json:"templateAccountId"` // the Template COA account it follows; fixed by the group
	Dimensions       []DimensionRule `json:"dimensions"`
}

type Input struct {
	record.Input
	AccountNo, AccountType   string
	Header                   bool
	ParentCode, CurrencyCode *string
	ParentID, CurrencyID     *string
	ControlKind              string
	CashFlowCategory         string
	Dimensions               []DimensionRule
}

var accountNo = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.\-]*$`)

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.AccountNo = strings.TrimSpace(record.RequiredText(v, "accountNo", "No. akun", 30, &p))
	if in.AccountNo != "" && !accountNo.MatchString(in.AccountNo) {
		p.Add("accountNo", "No. akun berisi huruf, angka, titik, atau tanda hubung, mis. 4-1100 atau 410100.")
	}
	in.AccountType = record.Choice(v, "accountType", "Tipe akun", Types, &p)
	in.Header = record.Bool(v, "header", "Akun induk", false, &p)
	in.ParentCode = record.OptionalText(v, "parentCode", "Akun induk", record.MaxCode, &p)
	in.CurrencyCode = record.OptionalText(v, "currencyCode", "Mata uang", record.MaxCode, &p)
	in.ControlKind = record.ChoiceOr(v, "controlKind", "Akun kontrol", ControlKinds, "none", &p)
	in.CashFlowCategory = record.ChoiceOr(v, "cashFlowCategory", "Kategori arus kas", CashFlowCategories, "none", &p)
	if in.Header && in.ControlKind != "none" {
		p.Add("controlKind", "Akun induk tidak dijurnal, jadi bukan akun kontrol.")
	}
	seen := map[string]bool{}
	for i, r := range record.Rows(v, "dimensions", "Aturan dimensi", maxDimensionRules, &p) {
		var q record.Problems
		d := DimensionRule{DimensionCode: record.RequiredText(r, "dimensionCode", "Dimensi", record.MaxCode, &q), Rule: record.Choice(r, "rule", "Aturan", DimensionRules, &q)}
		if k := strings.ToLower(d.DimensionCode); k != "" && seen[k] {
			q.Add("dimensionCode", "Dimensi ini sudah diatur di baris lain.")
		} else {
			seen[k] = true
		}
		record.AddRow(&p, "dimensions", "Aturan dimensi", i, q)
		in.Dimensions = append(in.Dimensions, d)
	}
	return in, p
}

func values(x Account) record.Values {
	v := record.ValuesOf(x.Base)
	v["accountNo"], v["accountType"], v["header"] = x.AccountNo, x.AccountType, x.Header
	v["parentCode"], v["currencyCode"] = record.Opt(x.ParentCode), record.Opt(x.CurrencyCode)
	v["controlKind"], v["cashFlowCategory"] = x.ControlKind, x.CashFlowCategory
	rows := make([]any, len(x.Dimensions))
	for i, d := range x.Dimensions {
		rows[i] = map[string]any{"dimensionCode": d.DimensionCode, "rule": d.Rule}
	}
	v["dimensions"] = rows
	return v
}

func New(db *database.DB) *master.Service[Account, Input] {
	return &master.Service[Account, Input]{
		Spec: master.Spec[Account, Input]{
			Menu: "pm.account", Table: "account", Noun: "Akun", Import: importSpec(db),
			Base: func(x *Account) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Account, p record.Problems) (record.Problems, error) {
				self := ""
				var keptParent, keptCur *string
				if stored != nil {
					self, keptParent, keptCur = stored.ID, stored.ParentID, stored.CurrencyID
				}
				if in.AccountNo != "" && !p.Has("accountNo") {
					var other string
					switch err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.account WHERE lower(account_no) = lower($1) AND NOT is_deleted AND id::text <> $2`, in.AccountNo, self).Scan(&other); {
					case err == nil:
						p.Add("accountNo", fmt.Sprintf("No. akun %s sudah dipakai akun %s.", in.AccountNo, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				par, err := refs.Pick(ctx, db, "account", "parentCode", "Akun induk", in.ParentCode, keptParent, &p)
				if err != nil {
					return p, err
				}
				if par != nil {
					var ptype string
					var header bool
					if err := db.Q(ctx).QueryRow(ctx, `SELECT account_type, is_header FROM pm.account WHERE id = $1`, par.ID).Scan(&ptype, &header); err != nil {
						return p, err
					}
					switch {
					case par.ID == self:
						p.Add("parentCode", "Akun tidak dapat menjadi induk dirinya sendiri.")
					case !header:
						p.Add("parentCode", fmt.Sprintf("%s bukan akun induk (header).", par.Name))
					case ptype != in.AccountType && !p.Has("accountType"):
						p.Add("parentCode", fmt.Sprintf("Akun induk bertipe %s; akun di bawahnya harus bertipe sama.", TypeLabels[ptype]))
					default:
						in.ParentID = &par.ID
					}
				}
				// The account number is the identity; a name may repeat under other parents ("Beban Lain-lain" under
				// several headers) but not among the accounts under one parent, where a report could not tell them apart.
				if in.Name != "" && !p.Has("name") && !p.Has("parentCode") {
					var other, otherNo string
					switch err := db.Q(ctx).QueryRow(ctx, `SELECT code, account_no FROM pm.account WHERE lower(btrim(name)) = lower(btrim($1))
						AND parent_id IS NOT DISTINCT FROM $2::uuid AND NOT is_deleted AND id::text <> $3 ORDER BY account_no LIMIT 1`, in.Name, in.ParentID, self).Scan(&other, &otherNo); {
					case err == nil:
						where := "di tingkat teratas"
						if in.ParentID != nil {
							where = "di bawah akun induk yang sama"
						}
						p.Add("name", fmt.Sprintf("Nama akun %s sudah dipakai akun %s (No. %s) %s; beri nama yang berbeda.", in.Name, other, otherNo, where))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				if stored != nil && stored.Header && !in.Header {
					var n int
					if err := db.Q(ctx).QueryRow(ctx, `SELECT count(*) FROM pm.account WHERE parent_id = $1 AND NOT is_deleted`, stored.ID).Scan(&n); err != nil {
						return p, err
					}
					if n > 0 {
						p.Add("header", fmt.Sprintf("Masih ada %d akun di bawahnya; akun ini tetap akun induk.", n))
					}
				}
				if stored != nil && stored.AccountType != in.AccountType && !p.Has("accountType") {
					var n int
					if err := db.Q(ctx).QueryRow(ctx, `SELECT count(*) FROM pm.account WHERE parent_id = $1 AND NOT is_deleted`, stored.ID).Scan(&n); err != nil {
						return p, err
					}
					if n > 0 {
						p.Add("accountType", "Tipe akun induk yang sudah punya akun di bawahnya tidak dapat diubah.")
					}
				}
				cur, err := refs.Pick(ctx, db, "currency", "currencyCode", "Mata uang", in.CurrencyCode, keptCur, &p)
				if err != nil {
					return p, err
				}
				if cur != nil {
					in.CurrencyID = &cur.ID
				}
				for i := range in.Dimensions {
					d := &in.Dimensions[i]
					if d.DimensionCode == "" {
						continue
					}
					r, err := refs.Pick(ctx, db, "dimension", record.RowField("dimensions", i, "dimensionCode"), "Dimensi", &d.DimensionCode, nil, &p)
					if err != nil {
						return p, err
					}
					if r != nil {
						d.dimensionID = r.ID
					}
				}
				if in.Header && len(in.Dimensions) > 0 {
					p.Add("dimensions", "Akun induk tidak dijurnal; aturan dimensi diisi di akun detail.")
				}
				return checkTemplate(ctx, db, in, stored, p)
			},
			BeforeDelete: func(_ context.Context, stored Account) error {
				if stored.TemplateAccount != nil {
					return apperr.Conflict("TEMPLATE_ACCOUNT", fmt.Sprintf("Akun %s berasal dari Template COA grup; tidak dapat dihapus. Nonaktifkan saja.", stored.AccountNo))
				}
				return nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.account_no, x.account_type, x.normal_balance, x.is_header, x.parent_id, pa.code, x.currency_id, c.code,
	x.control_kind, x.cash_flow_category, x.allow_detail, x.coa_template_account_id,
	coalesce((SELECT json_agg(json_build_object('dimensionCode', d.code, 'dimensionAlias', d.alias, 'rule', ad.rule) ORDER BY d.sort_order, d.code)
		FROM pm.account_dimension ad JOIN pm.dimension d ON d.id = ad.dimension_id WHERE ad.account_id = x.id), '[]')
	FROM pm.account x LEFT JOIN pm.account pa ON pa.id = x.parent_id LEFT JOIN pm.currency c ON c.id = x.currency_id`

func scan(row pgx.Row) (Account, error) {
	var x Account
	var dims []byte
	if err := x.Scan(row, &x.AccountNo, &x.AccountType, &x.NormalBalance, &x.Header, &x.ParentID, &x.ParentCode, &x.CurrencyID, &x.CurrencyCode,
		&x.ControlKind, &x.CashFlowCategory, &x.AllowDetail, &x.TemplateAccount, &dims); err != nil {
		return x, err
	}
	x.Dimensions = []DimensionRule{}
	return x, json.Unmarshal(dims, &x.Dimensions)
}

func (r repo) List(ctx context.Context) ([]Account, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.account_no`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Account, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Account, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Account, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.account (code, name, description, is_active, valid_from, valid_to, created_by,
		account_no, account_type, normal_balance, is_header, parent_id, currency_id, control_kind, cash_flow_category)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.AccountNo, in.AccountType, NormalBalance(in.AccountType), in.Header,
		in.ParentID, in.CurrencyID, in.ControlKind, in.CashFlowCategory).Scan(&id); err != nil {
		return Account{}, err
	}
	if err := r.saveDimensions(ctx, id, in.Dimensions); err != nil {
		return Account{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Account, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.account SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		account_no = $7, account_type = $8, normal_balance = $9, is_header = $10, parent_id = $11, currency_id = $12, updated_at = now(), updated_by = $13,
		control_kind = $14, cash_flow_category = $15, version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom,
		in.ValidTo, in.AccountNo, in.AccountType, NormalBalance(in.AccountType), in.Header, in.ParentID, in.CurrencyID, actor, in.ControlKind, in.CashFlowCategory); err != nil {
		return Account{}, err
	}
	if err := r.saveDimensions(ctx, id, in.Dimensions); err != nil {
		return Account{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "account", id, actor)
}

func (r repo) saveDimensions(ctx context.Context, id string, rules []DimensionRule) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.account_dimension WHERE account_id = $1`, id); err != nil {
		return err
	}
	for _, d := range rules {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.account_dimension (account_id, dimension_id, rule) VALUES ($1, $2, $3)`, id, d.dimensionID, d.Rule); err != nil {
			return err
		}
	}
	return nil
}

// checkTemplate keeps the group chart (K3): an account that follows a Template COA account changes only its status,
// description, validity and dimension rules; once a company follows a template, a new account of its own is a detail
// account under a header the template allows.
func checkTemplate(ctx context.Context, db *database.DB, in *Input, stored *Account, p record.Problems) (record.Problems, error) {
	if stored != nil && stored.TemplateAccount != nil {
		same := func(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
		if in.Name != stored.Name || !strings.EqualFold(in.AccountNo, stored.AccountNo) || in.AccountType != stored.AccountType || in.Header != stored.Header ||
			!same(in.ParentID, stored.ParentID) || in.ControlKind != stored.ControlKind || in.CashFlowCategory != stored.CashFlowCategory {
			p.Add("name", "Akun ini berasal dari Template COA grup: nama, nomor, tipe, induk, akun kontrol, dan kategori arus kas mengikuti template. Yang dapat diubah: status, keterangan, masa berlaku, dan aturan dimensi.")
		}
		return p, nil
	}
	var follows bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.account WHERE coa_template_account_id IS NOT NULL AND NOT is_deleted)`).Scan(&follows); err != nil {
		return p, err
	}
	if !follows || p.Has("parentCode") {
		return p, nil
	}
	if in.Header {
		p.Add("header", "Bagan Akun mengikuti Template COA grup; perusahaan hanya menambah akun detail di bawah akun induk yang diizinkan template.")
		return p, nil
	}
	if in.ParentID == nil {
		p.Add("parentCode", "Bagan Akun mengikuti Template COA grup; pilih akun induk yang diizinkan template (Boleh akun rinci).")
		return p, nil
	}
	var allow bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT allow_detail FROM pm.account WHERE id = $1`, *in.ParentID).Scan(&allow); err != nil {
		return p, err
	}
	if !allow {
		p.Add("parentCode", "Template COA grup tidak mengizinkan akun rinci perusahaan di bawah akun induk ini.")
	}
	return p, nil
}

// Pick resolves an account reference of another master (a Kode Biaya's revenue or cost account): it must exist, be a
// detail account (not a header), and be of one of the types.
func Pick(ctx context.Context, db *database.DB, field, label string, code, kept *string, types []string, p *record.Problems) (*refs.Ref, error) {
	r, err := refs.Pick(ctx, db, "account", field, label, code, kept, p)
	if err != nil || r == nil {
		return r, err
	}
	var t string
	var header bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT account_type, is_header FROM pm.account WHERE id = $1`, r.ID).Scan(&t, &header); err != nil {
		return nil, err
	}
	ok := false
	for _, x := range types {
		ok = ok || x == t
	}
	names := make([]string, len(types))
	for i, x := range types {
		names[i] = TypeLabels[x]
	}
	switch {
	case header:
		p.Add(field, fmt.Sprintf("%s adalah akun induk; pilih akun di bawahnya.", r.Name))
		return nil, nil
	case !ok:
		p.Add(field, fmt.Sprintf("%s bertipe %s; %s harus bertipe %s.", r.Name, TypeLabels[t], strings.ToLower(label), strings.Join(names, " atau ")))
		return nil, nil
	}
	return r, nil
}
