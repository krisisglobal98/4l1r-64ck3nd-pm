// Package coatemplate holds the global masters "Template COA" (menu pm.coaTemplate) and "Akun Template COA" (menu
// pm.coaTemplateAccount) of Keuangan & Pajak: one standard chart of accounts per group or business type (Accounting &
// Finance concept, K3: one standard COA per group). The platform administrator keeps them; a company applies one
// (POST /pm/coa-templates/{code}/apply) and its Bagan Akun then holds the template's accounts as the group fixed them.
// The company may add detail accounts only under the headers the template allows (allow_detail), so every company of
// the group reports on the same chart.
package coatemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/coa"
	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

/* ---------------- Template COA ---------------- */

type Template struct {
	record.Base
	BusinessType *string `json:"businessType"`
}

type Input struct {
	record.Input
	BusinessType *string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.BusinessType = record.OptionalText(v, "businessType", "Jenis usaha", 60, &p)
	return in, p
}

func values(x Template) record.Values {
	v := record.ValuesOf(x.Base)
	v["businessType"] = record.Opt(x.BusinessType)
	return v
}

func New(db *database.DB) *master.Service[Template, Input] {
	return &master.Service[Template, Input]{
		Spec: master.Spec[Template, Input]{
			Menu: "pm.coaTemplate", Table: "coa_template", Noun: "Template COA", Global: true,
			Base: func(x *Template) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Import: &master.Import{Columns: master.Columns([]master.ImportColumn{
				master.CodeColumn("MTC001"),
				master.NameColumn("Nama Template", "COA Grup Agro Nusantara"),
				{Header: "Jenis Usaha", Key: "businessType", Hint: "Mis. Perkebunan, Freight Forwarding.", Example: "Freight Forwarding", Width: 20},
			}, master.TailColumns())},
		},
		Repo: master.TableRepo[Template, Input]{DB: db, Table: "coa_template",
			Cols: []string{"business_type"},
			Scan: func(row pgx.Row) (Template, error) {
				var x Template
				return x, x.Scan(row, &x.BusinessType)
			},
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.BusinessType} },
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

/* ---------------- Akun Template COA ---------------- */

type Account struct {
	record.Base
	TemplateID       string  `json:"templateId"`
	TemplateCode     string  `json:"templateCode"`
	AccountNo        string  `json:"accountNo"`
	AccountType      string  `json:"accountType"`
	NormalBalance    string  `json:"normalBalance"`
	Header           bool    `json:"header"`
	ParentAccountNo  *string `json:"parentAccountNo"`
	AllowDetail      bool    `json:"allowDetail"`
	ControlKind      string  `json:"controlKind"`
	CashFlowCategory string  `json:"cashFlowCategory"`
}

type AccountInput struct {
	record.Input
	TemplateCode, AccountNo, AccountType, ControlKind, CashFlowCategory string
	Header, AllowDetail                                                 bool
	ParentAccountNo                                                     *string
	TemplateID                                                          string
}

func ParseAccount(v record.Values) (AccountInput, record.Problems) {
	var p record.Problems
	in := AccountInput{Input: record.ParseInput(v, &p)}
	in.TemplateCode = record.RequiredText(v, "templateCode", "Template COA", record.MaxCode, &p)
	in.AccountNo = strings.TrimSpace(record.RequiredText(v, "accountNo", "No. akun", 30, &p))
	in.AccountType = record.Choice(v, "accountType", "Tipe akun", coa.Types, &p)
	in.Header = record.Bool(v, "header", "Akun induk", false, &p)
	in.ParentAccountNo = record.OptionalText(v, "parentAccountNo", "No. akun induk", 30, &p)
	in.AllowDetail = record.Bool(v, "allowDetail", "Perusahaan boleh menambah akun rinci", false, &p)
	in.ControlKind = record.ChoiceOr(v, "controlKind", "Akun kontrol", coa.ControlKinds, "none", &p)
	in.CashFlowCategory = record.ChoiceOr(v, "cashFlowCategory", "Kategori arus kas", coa.CashFlowCategories, "none", &p)
	if in.AllowDetail && !in.Header {
		p.Add("allowDetail", "Hanya akun induk (header) yang bisa diberi akun rinci oleh perusahaan.")
	}
	if in.Header && in.ControlKind != "none" {
		p.Add("controlKind", "Akun induk tidak dijurnal, jadi bukan akun kontrol.")
	}
	return in, p
}

func accountValues(x Account) record.Values {
	v := record.ValuesOf(x.Base)
	v["templateCode"], v["accountNo"], v["accountType"], v["header"] = x.TemplateCode, x.AccountNo, x.AccountType, x.Header
	v["parentAccountNo"], v["allowDetail"], v["controlKind"], v["cashFlowCategory"] = record.Opt(x.ParentAccountNo), x.AllowDetail, x.ControlKind, x.CashFlowCategory
	return v
}

func NewAccounts(db *database.DB) *master.Service[Account, AccountInput] {
	return &master.Service[Account, AccountInput]{
		Spec: master.Spec[Account, AccountInput]{
			Menu: "pm.coaTemplateAccount", Table: "coa_template_account", Noun: "Akun template", Global: true, Import: accountImport(db),
			Base: func(x *Account) *record.Base { return &x.Base }, Values: accountValues, Parse: ParseAccount,
			SetCode: func(in *AccountInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *AccountInput, stored *Account, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, &stored.TemplateID
				}
				var tc *string
				if strings.TrimSpace(in.TemplateCode) != "" {
					tc = &in.TemplateCode
				}
				t, err := refs.Pick(ctx, db, "coa_template", "templateCode", "Template COA", tc, kept, &p)
				if err != nil || t == nil {
					return p, err
				}
				in.TemplateID = t.ID
				if stored != nil && stored.TemplateID != t.ID {
					p.Add("templateCode", "Akun tidak dapat dipindah ke template lain.")
				}
				if in.AccountNo != "" && !p.Has("accountNo") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.coa_template_account WHERE coa_template_id = $1 AND lower(account_no) = lower($2)
						AND NOT is_deleted AND id::text <> $3`, t.ID, in.AccountNo, self).Scan(&other)
					if err == nil {
						p.Add("accountNo", fmt.Sprintf("No. akun %s sudah dipakai %s di template ini.", in.AccountNo, other))
					} else if !errors.Is(err, pgx.ErrNoRows) {
						return p, err
					}
				}
				if in.ParentAccountNo != nil && !p.Has("parentAccountNo") {
					var ptype string
					var header bool
					err := db.Q(ctx).QueryRow(ctx, `SELECT account_type, is_header FROM pm.coa_template_account WHERE coa_template_id = $1
						AND lower(account_no) = lower($2) AND NOT is_deleted`, t.ID, *in.ParentAccountNo).Scan(&ptype, &header)
					switch {
					case errors.Is(err, pgx.ErrNoRows):
						p.Add("parentAccountNo", fmt.Sprintf("No. akun induk %s belum ada di template ini (letakkan di baris atas).", *in.ParentAccountNo))
					case err != nil:
						return p, err
					case strings.EqualFold(*in.ParentAccountNo, in.AccountNo):
						p.Add("parentAccountNo", "Akun tidak dapat menjadi induk dirinya sendiri.")
					case !header:
						p.Add("parentAccountNo", fmt.Sprintf("%s bukan akun induk (header).", *in.ParentAccountNo))
					case ptype != in.AccountType && !p.Has("accountType"):
						p.Add("parentAccountNo", fmt.Sprintf("Akun induk bertipe %s; akun di bawahnya harus bertipe sama.", coa.TypeLabels[ptype]))
					}
				}
				return p, nil
			},
		},
		Repo: accountRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type accountRepo struct{ db *database.DB }

var accountSel = `SELECT ` + record.ColumnsAs("x") + `, x.coa_template_id, t.code, x.account_no, x.account_type, x.normal_balance, x.is_header,
	x.parent_account_no, x.allow_detail, x.control_kind, x.cash_flow_category
	FROM pm.coa_template_account x JOIN pm.coa_template t ON t.id = x.coa_template_id`

func scanAccount(row pgx.Row) (Account, error) {
	var x Account
	return x, x.Scan(row, &x.TemplateID, &x.TemplateCode, &x.AccountNo, &x.AccountType, &x.NormalBalance, &x.Header, &x.ParentAccountNo,
		&x.AllowDetail, &x.ControlKind, &x.CashFlowCategory)
}

func (r accountRepo) List(ctx context.Context) ([]Account, error) {
	return master.Rows(ctx, r.db, scanAccount, accountSel+` WHERE NOT x.is_deleted ORDER BY t.code, x.account_no`)
}

func (r accountRepo) Get(ctx context.Context, code string, forUpdate bool) (Account, error) {
	q := accountSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanAccount, q, code)
}

func (r accountRepo) byID(ctx context.Context, id string) (Account, error) {
	return master.One(ctx, r.db, scanAccount, accountSel+` WHERE x.id = $1`, id)
}

func (r accountRepo) Insert(ctx context.Context, in AccountInput, actor string) (Account, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.coa_template_account (code, name, description, is_active, valid_from, valid_to, created_by,
		coa_template_id, account_no, account_type, normal_balance, is_header, parent_account_no, allow_detail, control_kind, cash_flow_category)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.TemplateID, in.AccountNo, in.AccountType,
		coa.NormalBalance(in.AccountType), in.Header, in.ParentAccountNo, in.AllowDetail, in.ControlKind, in.CashFlowCategory).Scan(&id); err != nil {
		return Account{}, err
	}
	return r.byID(ctx, id)
}

func (r accountRepo) Update(ctx context.Context, id string, in AccountInput, actor string) (Account, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.coa_template_account SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		account_no = $7, account_type = $8, normal_balance = $9, is_header = $10, parent_account_no = $11, allow_detail = $12, control_kind = $13,
		cash_flow_category = $14, updated_at = now(), updated_by = $15, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.AccountNo, in.AccountType, coa.NormalBalance(in.AccountType), in.Header,
		in.ParentAccountNo, in.AllowDetail, in.ControlKind, in.CashFlowCategory, actor); err != nil {
		return Account{}, err
	}
	return r.byID(ctx, id)
}

func (r accountRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "coa_template_account", id, actor)
}

func accountImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTA00001"),
			{Header: "Template", Key: "templateCode", Required: true, Convert: master.Lookup(db, "coa_template", "Template COA", "code", "name"), Hint: "Kode atau nama template.", Example: "MTC001", Width: 12},
			{Header: "No. Akun", Key: "accountNo", Text: true, Required: true, Hint: "Unik di dalam template.", Example: "1-1100", Width: 12},
			master.NameColumn("Nama Akun", "Kas"),
			{Header: "Tipe Akun", Key: "accountType", Required: true, Choices: master.Labels(coa.Types, coa.TypeLabels), Convert: master.ByLabel(coa.TypeLabels), Example: "Kas & Bank", Width: 22},
			{Header: "Akun Induk", Key: "header", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya untuk header. Letakkan header di atas akun-akun di bawahnya.", Example: "Tidak", Width: 10},
			{Header: "No. Akun Induk", Key: "parentAccountNo", Text: true, Hint: "No. header di atasnya dalam template yang sama.", Example: "1-1000", Width: 14},
			{Header: "Boleh Akun Rinci", Key: "allowDetail", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Header saja: perusahaan boleh menambah akun rinci di bawahnya.", Example: "Tidak", Width: 12},
			{Header: "Akun Kontrol", Key: "controlKind", Choices: master.Labels(coa.ControlKinds, coa.ControlLabels), Convert: master.ByLabel(coa.ControlLabels), Hint: "Akun yang hanya diisi modul (piutang, utang, aset, persediaan, bank). Kosong = Bukan akun kontrol.", Example: "", Width: 16},
			{Header: "Kategori Arus Kas", Key: "cashFlowCategory", Choices: master.Labels(coa.CashFlowCategories, coa.CashFlowLabels), Convert: master.ByLabel(coa.CashFlowLabels), Hint: "Kosong = tidak dikategorikan.", Example: "", Width: 16},
		}, master.TailColumns()),
	}
}

/* ---------------- Terapkan template ---------------- */

// ApplyResult tells what applying a template did to the company's Bagan Akun.
type ApplyResult struct {
	Template string   `json:"template"`
	Added    int      `json:"added"`
	Linked   int      `json:"linked"`
	Own      []string `json:"own"` // the company's accounts outside the template (account numbers)
}

// Apply copies the template's accounts into the company's Bagan Akun: an account with the same number is linked
// (and takes the template's name, type, header, parent and flags), a missing one is added. Accounts already linked
// to another template refuse the apply (a company follows one group chart).
func Apply(ctx context.Context, db *database.DB, codes codeprefix.Generator, templateCode string) (ApplyResult, error) {
	u, err := access.Require(ctx, "pm.account", "create")
	if err != nil {
		return ApplyResult{}, err
	}
	var res ApplyResult
	err = db.InTx(ctx, func(ctx context.Context) error {
		var tid, tname string
		err := db.Q(ctx).QueryRow(ctx, `SELECT id, name FROM pm.coa_template WHERE lower(code) = lower($1) AND NOT is_deleted AND is_active`, templateCode).Scan(&tid, &tname)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		res.Template = tname
		var other string
		err = db.Q(ctx).QueryRow(ctx, `SELECT t.name FROM pm.account a JOIN pm.coa_template_account ta ON ta.id = a.coa_template_account_id
			JOIN pm.coa_template t ON t.id = ta.coa_template_id WHERE NOT a.is_deleted AND t.id <> $1 LIMIT 1`, tid).Scan(&other)
		if err == nil {
			return apperr.Conflict("OTHER_TEMPLATE", fmt.Sprintf("Bagan Akun perusahaan ini sudah mengikuti template %s; satu perusahaan mengikuti satu template.", other))
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		type row struct {
			id, no, name, typ, control, cash string
			parent                           *string
			header, allow                    bool
		}
		rows, err := db.Q(ctx).Query(ctx, `SELECT id, account_no, name, account_type, control_kind, cash_flow_category, parent_account_no, is_header, allow_detail
			FROM pm.coa_template_account WHERE coa_template_id = $1 AND NOT is_deleted AND is_active ORDER BY account_no`, tid)
		if err != nil {
			return err
		}
		var list []row
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.id, &x.no, &x.name, &x.typ, &x.control, &x.cash, &x.parent, &x.header, &x.allow); err != nil {
				rows.Close()
				return err
			}
			list = append(list, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(list) == 0 {
			return apperr.Conflict("EMPTY_TEMPLATE", fmt.Sprintf("Template %s belum punya akun aktif.", tname))
		}
		// Parents before children: repeat passes until every account whose parent is in place is done.
		done := map[string]string{} // account no (lower) → company account id
		left := list
		for len(left) > 0 {
			var next []row
			for _, x := range left {
				var parentID *string
				if x.parent != nil {
					id, ok := done[strings.ToLower(*x.parent)]
					if !ok {
						next = append(next, x)
						continue
					}
					parentID = &id
				}
				var id, typ string
				err := db.Q(ctx).QueryRow(ctx, `SELECT id, account_type FROM pm.account WHERE lower(account_no) = lower($1) AND NOT is_deleted FOR UPDATE`, x.no).Scan(&id, &typ)
				switch {
				case errors.Is(err, pgx.ErrNoRows):
					code, err := codeprefix.NextFree(ctx, codes, "account", func(ctx context.Context, c string) (bool, error) { return refs.CodeTaken(ctx, db, "account", c) })
					if err != nil {
						return err
					}
					if err := db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.account (code, name, is_active, created_by, account_no, account_type, normal_balance, is_header,
						parent_id, coa_template_account_id, control_kind, cash_flow_category, allow_detail) VALUES ($1, $2, true, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
						code, x.name, u.ID, x.no, x.typ, coa.NormalBalance(x.typ), x.header, parentID, x.id, x.control, x.cash, x.allow).Scan(&id); err != nil {
						return err
					}
					res.Added++
				case err != nil:
					return err
				default:
					if typ != x.typ {
						var used int
						if err := db.Q(ctx).QueryRow(ctx, `SELECT count(*) FROM pm.account WHERE parent_id = $1 AND NOT is_deleted`, id).Scan(&used); err != nil {
							return err
						}
						if used > 0 {
							return apperr.Conflict("TEMPLATE_TYPE", fmt.Sprintf("Akun %s di perusahaan bertipe %s, di template %s, dan sudah punya akun di bawahnya; samakan dulu.",
								x.no, coa.TypeLabels[typ], coa.TypeLabels[x.typ]))
						}
					}
					if _, err := db.Q(ctx).Exec(ctx, `UPDATE pm.account SET name = $2, account_type = $3, normal_balance = $4, is_header = $5, parent_id = $6,
						coa_template_account_id = $7, control_kind = $8, cash_flow_category = $9, allow_detail = $10, updated_at = now(), updated_by = $11,
						version = version + 1 WHERE id = $1`, id, x.name, x.typ, coa.NormalBalance(x.typ), x.header, parentID, x.id, x.control, x.cash, x.allow, u.ID); err != nil {
						return err
					}
					res.Linked++
				}
				done[strings.ToLower(x.no)] = id
			}
			if len(next) == len(left) {
				return apperr.Conflict("TEMPLATE_PARENT", fmt.Sprintf("Akun template %s menunjuk akun induk %s yang tidak ada di template.", next[0].no, *next[0].parent))
			}
			left = next
		}
		own, err := db.Q(ctx).Query(ctx, `SELECT account_no FROM pm.account WHERE NOT is_deleted AND coa_template_account_id IS NULL ORDER BY account_no`)
		if err != nil {
			return err
		}
		defer own.Close()
		for own.Next() {
			var n string
			if err := own.Scan(&n); err != nil {
				return err
			}
			res.Own = append(res.Own, n)
		}
		if err := own.Err(); err != nil {
			return err
		}
		return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: "coa_template", AggregateID: tid, AggregateCode: templateCode,
			Type: "pm.coa_template.applied", Payload: res, ActorID: u.ID})
	})
	return res, err
}

// ApplyRoutes registers POST /pm/coa-templates/{code}/apply.
func ApplyRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("POST /pm/coa-templates/{code}/apply", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		res, err := Apply(r.Context(), db, codeprefix.Postgres{DB: db}, r.PathValue("code"))
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, res)
	}))
}
