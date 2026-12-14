// Package acctdetermination is the master "Penentuan Akun" (Keuangan & Pajak, menu pm.accountDetermination): which
// account a role of an accounting event posts to (Accounting & Finance concept, K9). A module sends an event whose
// lines name a role (RECEIVABLE, REVENUE, OUTPUT_VAT, ...) instead of an account; the Accounting service takes the most
// specific live rule here that matches the event (module, document type, legal entity, currency, Kode Biaya group),
// then the master's own default (a Kode Biaya's revenue account, a Jenis Pajak's PPN account, a bank account's GL
// account), else the event waits in the exception queue.
package acctdetermination

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/coa"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Roles are the account roles of the accounting event contract v1.
var Roles = []string{"RECEIVABLE", "PAYABLE", "REVENUE", "COST", "EXPENSE", "OUTPUT_VAT", "INPUT_VAT", "WHT_PAYABLE", "WHT_PREPAID",
	"BANK", "BANK_FEE", "CUSTOMER_DEPOSIT", "VENDOR_ADVANCE", "PASS_THROUGH", "FX_GAIN", "FX_LOSS", "ROUNDING", "SALARY_PAYABLE",
	"INVENTORY", "GRNI", "RETAINED_EARNINGS", "CURRENT_EARNINGS", "OPENING_EQUITY"}

// RoleLabels name the roles in forms.
var RoleLabels = map[string]string{
	"RECEIVABLE": "Piutang usaha", "PAYABLE": "Utang usaha", "REVENUE": "Pendapatan", "COST": "Harga pokok / biaya langsung", "EXPENSE": "Beban",
	"OUTPUT_VAT": "PPN Keluaran", "INPUT_VAT": "PPN Masukan", "WHT_PAYABLE": "Utang PPh (dipotong)", "WHT_PREPAID": "PPh dibayar dimuka",
	"BANK": "Kas / bank", "BANK_FEE": "Biaya administrasi bank", "CUSTOMER_DEPOSIT": "Uang muka / deposit pelanggan", "VENDOR_ADVANCE": "Uang muka pemasok",
	"PASS_THROUGH": "Talangan (reimbursement)", "FX_GAIN": "Laba selisih kurs", "FX_LOSS": "Rugi selisih kurs", "ROUNDING": "Selisih pembulatan",
	"SALARY_PAYABLE": "Utang gaji", "INVENTORY": "Persediaan", "GRNI": "Barang/jasa diterima belum ditagih", "RETAINED_EARNINGS": "Laba ditahan",
	"CURRENT_EARNINGS": "Laba tahun berjalan", "OPENING_EQUITY": "Ekuitas saldo awal",
}

// RoleTypes are the account types each role may post to. COST may also go to an other current asset: a bill line that
// is not a cost, e.g. the vendor's PPN billed as a charge (Kode Biaya group input_vat → PPN Masukan) or a prepaid cost.
var RoleTypes = map[string][]string{
	"RECEIVABLE": {"receivable"}, "PAYABLE": {"payable"}, "REVENUE": {"revenue", "other_income"}, "COST": {"cogs", "expense", "other_current_asset"},
	"EXPENSE": {"expense", "other_expense", "cogs"}, "OUTPUT_VAT": {"other_current_liability"}, "INPUT_VAT": {"other_current_asset"},
	"WHT_PAYABLE": {"other_current_liability"}, "WHT_PREPAID": {"other_current_asset"}, "BANK": {"cash_bank"}, "BANK_FEE": {"expense", "other_expense"},
	"CUSTOMER_DEPOSIT": {"other_current_liability", "payable"}, "VENDOR_ADVANCE": {"other_current_asset", "receivable"},
	"PASS_THROUGH": {"other_current_asset", "receivable"}, "FX_GAIN": {"other_income", "revenue"}, "FX_LOSS": {"other_expense", "expense"},
	"ROUNDING": {"other_income", "other_expense", "expense"}, "SALARY_PAYABLE": {"other_current_liability"}, "INVENTORY": {"inventory"},
	"GRNI": {"other_current_liability", "payable"}, "RETAINED_EARNINGS": {"equity"}, "CURRENT_EARNINGS": {"equity"}, "OPENING_EQUITY": {"equity"},
}

// ChargeGroups are the Kode Biaya groups a rule may be limited to.
var ChargeGroups = []string{"freight", "origin", "destination", "customs", "trucking", "warehouse", "document", "insurance", "surcharge", "input_vat", "other"}

var (
	moduleRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	docRe    = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

type Rule struct {
	record.Base
	SourceModule *string `json:"sourceModule"`
	DocType      *string `json:"docType"`
	AccountRole  string  `json:"accountRole"`
	EntityID     *string `json:"legalEntityId"`
	EntityCode   *string `json:"legalEntityCode"`
	CurrencyID   *string `json:"currencyId"`
	CurrencyCode *string `json:"currencyCode"`
	CurrencyISO  *string `json:"currencyIso"`
	ChargeGroup  *string `json:"chargeGroup"`
	AccountID    string  `json:"accountId"`
	AccountCode  string  `json:"accountCode"`
	AccountNo    string  `json:"accountNo"`
	AccountName  string  `json:"accountName"`
}

type Input struct {
	record.Input
	SourceModule, DocType, EntityCode, CurrencyCode, ChargeGroup *string
	AccountRole, AccountCode                                     string
	EntityID, CurrencyID                                         *string
	AccountID                                                    string
}

func lower(s *string) *string {
	if s == nil {
		return nil
	}
	x := strings.ToLower(strings.TrimSpace(*s))
	return &x
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.SourceModule = lower(record.OptionalText(v, "sourceModule", "Modul sumber", 40, &p))
	if in.SourceModule != nil && !moduleRe.MatchString(*in.SourceModule) {
		p.Add("sourceModule", "Modul sumber berupa kode modul, mis. ff.")
	}
	in.DocType = lower(record.OptionalText(v, "docType", "Jenis dokumen", 40, &p))
	if in.DocType != nil && !docRe.MatchString(*in.DocType) {
		p.Add("docType", "Jenis dokumen berupa kode, mis. invoice atau vendor_bill.")
	}
	in.AccountRole = record.Choice(v, "accountRole", "Peran akun", Roles, &p)
	in.EntityCode = record.OptionalText(v, "legalEntityCode", "Badan hukum", record.MaxCode, &p)
	in.CurrencyCode = record.OptionalText(v, "currencyCode", "Mata uang", record.MaxCode, &p)
	if g := record.OptionalText(v, "chargeGroup", "Kelompok kode biaya", 20, &p); g != nil {
		ok := false
		for _, x := range ChargeGroups {
			ok = ok || x == *g
		}
		if !ok {
			p.Add("chargeGroup", "Kelompok kode biaya tidak dikenal.")
		} else {
			in.ChargeGroup = g
		}
	}
	in.AccountCode = record.RequiredText(v, "accountCode", "Akun", record.MaxCode, &p)
	return in, p
}

func values(x Rule) record.Values {
	v := record.ValuesOf(x.Base)
	v["sourceModule"], v["docType"], v["accountRole"], v["legalEntityCode"] = record.Opt(x.SourceModule), record.Opt(x.DocType), x.AccountRole, record.Opt(x.EntityCode)
	v["currencyCode"], v["chargeGroup"], v["accountCode"] = record.Opt(x.CurrencyCode), record.Opt(x.ChargeGroup), x.AccountCode
	return v
}

func New(db *database.DB) *master.Service[Rule, Input] {
	return &master.Service[Rule, Input]{
		Spec: master.Spec[Rule, Input]{
			Menu: "pm.accountDetermination", Table: "account_determination", Noun: "Aturan penentuan akun", Import: importSpec(db),
			Base: func(x *Rule) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Rule, p record.Problems) (record.Problems, error) {
				self := ""
				var keptEntity, keptCur, keptAcc *string
				if stored != nil {
					self, keptEntity, keptCur, keptAcc = stored.ID, stored.EntityID, stored.CurrencyID, &stored.AccountID
				}
				e, err := refs.Pick(ctx, db, "legal_entity", "legalEntityCode", "Badan hukum", in.EntityCode, keptEntity, &p)
				if err != nil {
					return p, err
				}
				if e != nil {
					in.EntityID = &e.ID
				}
				c, err := refs.Pick(ctx, db, "currency", "currencyCode", "Mata uang", in.CurrencyCode, keptCur, &p)
				if err != nil {
					return p, err
				}
				if c != nil {
					in.CurrencyID = &c.ID
				}
				var ac *string
				if strings.TrimSpace(in.AccountCode) != "" {
					ac = &in.AccountCode
				}
				types := RoleTypes[in.AccountRole]
				if types == nil {
					types = coa.Types
				}
				a, err := coa.Pick(ctx, db, "accountCode", "Akun", ac, keptAcc, types, &p)
				if err != nil {
					return p, err
				}
				if a != nil {
					in.AccountID = a.ID
				}
				if len(p) == 0 {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.account_determination WHERE NOT is_deleted AND account_role = $1
						AND coalesce(source_module, '') = coalesce($2, '') AND coalesce(doc_type, '') = coalesce($3, '')
						AND legal_entity_id IS NOT DISTINCT FROM $4::uuid AND currency_id IS NOT DISTINCT FROM $5::uuid
						AND coalesce(charge_group, '') = coalesce($6, '') AND id::text <> $7`,
						in.AccountRole, in.SourceModule, in.DocType, in.EntityID, in.CurrencyID, in.ChargeGroup, self).Scan(&other)
					if err == nil {
						p.Add("accountRole", fmt.Sprintf("Aturan %s sudah mengatur peran ini dengan kondisi yang sama.", other))
					} else if err != pgx.ErrNoRows {
						return p, err
					}
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.source_module, x.doc_type, x.account_role, x.legal_entity_id, e.code, x.currency_id, c.code, c.iso_code,
	x.charge_group, x.account_id, a.code, a.account_no, a.name
	FROM pm.account_determination x JOIN pm.account a ON a.id = x.account_id LEFT JOIN pm.legal_entity e ON e.id = x.legal_entity_id
	LEFT JOIN pm.currency c ON c.id = x.currency_id`

func scan(row pgx.Row) (Rule, error) {
	var x Rule
	return x, x.Scan(row, &x.SourceModule, &x.DocType, &x.AccountRole, &x.EntityID, &x.EntityCode, &x.CurrencyID, &x.CurrencyCode, &x.CurrencyISO,
		&x.ChargeGroup, &x.AccountID, &x.AccountCode, &x.AccountNo, &x.AccountName)
}

func (r repo) List(ctx context.Context) ([]Rule, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.account_role, x.source_module NULLS LAST, x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Rule, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Rule, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Rule, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.account_determination (code, name, description, is_active, valid_from, valid_to, created_by,
		source_module, doc_type, account_role, legal_entity_id, currency_id, charge_group, account_id)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.SourceModule, in.DocType, in.AccountRole, in.EntityID,
		in.CurrencyID, in.ChargeGroup, in.AccountID).Scan(&id); err != nil {
		return Rule{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Rule, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.account_determination SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		source_module = $7, doc_type = $8, account_role = $9, legal_entity_id = $10, currency_id = $11, charge_group = $12, account_id = $13,
		updated_at = now(), updated_by = $14, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.SourceModule, in.DocType, in.AccountRole, in.EntityID, in.CurrencyID,
		in.ChargeGroup, in.AccountID, actor); err != nil {
		return Rule{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "account_determination", id, actor)
}

func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPK0001"),
			master.NameColumn("Nama Aturan", "Piutang usaha FF"),
			{Header: "Peran Akun", Key: "accountRole", Required: true, Choices: master.Labels(Roles, RoleLabels), Convert: master.ByLabel(RoleLabels), Hint: "Peran baris peristiwa yang diarahkan ke akun ini.", Example: "Piutang usaha", Width: 26},
			{Header: "No. Akun", Key: "accountCode", Required: true, Convert: master.Lookup(db, "account", "Akun", "account_no", "code"), Hint: "No. akun detail (bukan header) dengan tipe yang cocok dengan perannya.", Example: "1-1300", Width: 12},
			{Header: "Modul Sumber", Key: "sourceModule", Text: true, Hint: "Kosong = semua modul. Mis. ff.", Example: "ff", Width: 10},
			{Header: "Jenis Dokumen", Key: "docType", Text: true, Hint: "Kosong = semua dokumen modul. Mis. invoice, vendor_bill, payment.", Example: "", Width: 14},
			{Header: "Badan Hukum", Key: "legalEntityCode", Convert: master.Lookup(db, "legal_entity", "Badan hukum", "abbreviation", "code"), Hint: "Kosong = semua badan hukum.", Example: "", Width: 12},
			{Header: "Mata Uang", Key: "currencyCode", Convert: master.Lookup(db, "currency", "Mata uang", "iso_code", "code"), Hint: "Kosong = semua mata uang. Mis. USD untuk piutang valas.", Example: "", Width: 10},
			{Header: "Kelompok Kode Biaya", Key: "chargeGroup", Choices: ChargeGroups, Hint: "Kosong = semua kelompok.", Example: "", Width: 14},
		}, master.TailColumns()),
	}
}
