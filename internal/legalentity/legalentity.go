// Package legalentity is the master "Badan Hukum" (Keuangan & Pajak, menu pm.legalEntity): a PT that owns a set of
// books in the Accounting module (Accounting & Finance concept, decision K2). A legal entity is tied to one company
// unit (level Perusahaan) of the organisation tree, so a tenant may hold one or several of them and the users' unit
// scope covers its books. It carries what the books need: NPWP, functional currency, fiscal year, reporting standard
// (K11) and the first day of the books in ALIR (K16).
package legalentity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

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

// Standards are the financial accounting standards a legal entity reports under (K11).
var Standards = []string{"sak_indonesia", "sak_ep", "sak_emkm"}

// StandardLabels name the standards as forms and the Excel template show them.
var StandardLabels = map[string]string{"sak_indonesia": "SAK Indonesia (PSAK)", "sak_ep": "SAK Entitas Privat", "sak_emkm": "SAK EMKM"}

type Entity struct {
	record.Base
	UnitID               string  `json:"unitId"`
	UnitCode             string  `json:"unitCode"`
	UnitName             string  `json:"unitName"`
	Abbreviation         string  `json:"abbreviation"`
	NPWP                 *string `json:"npwp"`
	CurrencyID           string  `json:"currencyId"`
	CurrencyCode         string  `json:"currencyCode"`
	CurrencyISO          string  `json:"currencyIso"`
	FiscalYearStartMonth int     `json:"fiscalYearStartMonth"`
	ReportingStandard    string  `json:"reportingStandard"`
	BookStartDate        *string `json:"bookStartDate"`
	ProfileID            *string `json:"profileId"`
	ProfileCode          *string `json:"profileCode"`
}

type Input struct {
	record.Input
	UnitCode, Abbreviation, CurrencyCode, ReportingStandard string
	NPWP, BookStartDate, ProfileCode                        *string
	FiscalYearStartMonth                                    int
	UnitID, CurrencyID                                      string
	ProfileID                                               *string
}

var (
	abbr = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]*$`)
	npwp = regexp.MustCompile(`^[0-9]{16}$`)
)

// Digits keeps the digits of an NPWP as typed with dots and dashes ("01.234.567.8-901.000" → digits).
func Digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.UnitCode = record.RequiredText(v, "unitCode", "Perusahaan (unit)", record.MaxCode, &p)
	in.Abbreviation = strings.ToUpper(strings.TrimSpace(record.RequiredText(v, "abbreviation", "Singkatan", 10, &p)))
	if in.Abbreviation != "" && !abbr.MatchString(in.Abbreviation) {
		p.Add("abbreviation", "Singkatan berisi huruf besar, angka, atau tanda hubung, mis. GEX. Dipakai di nomor dokumen.")
	}
	if n := record.OptionalText(v, "npwp", "NPWP", 30, &p); n != nil {
		d := Digits(*n)
		if !npwp.MatchString(d) {
			p.Add("npwp", "NPWP 16 angka (format sejak 2024).")
		} else {
			in.NPWP = &d
		}
	}
	in.CurrencyCode = record.RequiredText(v, "currencyCode", "Mata uang fungsional", record.MaxCode, &p)
	in.FiscalYearStartMonth = 1
	if m := record.OptionalInt(v, "fiscalYearStartMonth", "Bulan awal tahun fiskal", 1, &p); m != nil {
		if *m > 12 {
			p.Add("fiscalYearStartMonth", "Bulan 1–12.")
		} else {
			in.FiscalYearStartMonth = *m
		}
	}
	in.ReportingStandard = record.ChoiceOr(v, "reportingStandard", "Standar pelaporan", Standards, "sak_ep", &p)
	in.BookStartDate = record.OptionalDate(v, "bookStartDate", "Tanggal mulai buku", &p)
	in.ProfileCode = record.OptionalText(v, "profileCode", "Profil perusahaan", record.MaxCode, &p)
	return in, p
}

func values(x Entity) record.Values {
	v := record.ValuesOf(x.Base)
	v["unitCode"], v["abbreviation"], v["npwp"], v["currencyCode"] = x.UnitCode, x.Abbreviation, record.Opt(x.NPWP), x.CurrencyCode
	v["fiscalYearStartMonth"], v["reportingStandard"], v["bookStartDate"], v["profileCode"] = x.FiscalYearStartMonth, x.ReportingStandard, record.Opt(x.BookStartDate), record.Opt(x.ProfileCode)
	return v
}

// BookLocked reports whether the books of a legal entity already started (the Accounting module posted to them): its
// start date, currency and fiscal year then stay as they are. Portal Master cannot see the books; the Accounting
// service marks a legal entity with status "books_open" when it posts the first journal.
func bookLocked(x *Entity) bool { return x != nil && x.Status != nil && *x.Status == "books_open" }

func New(db *database.DB) *master.Service[Entity, Input] {
	return &master.Service[Entity, Input]{
		Spec: master.Spec[Entity, Input]{
			Menu: "pm.legalEntity", Table: "legal_entity", Noun: "Badan hukum", Import: importSpec(db),
			Base: func(x *Entity) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Entity, p record.Problems) (record.Problems, error) {
				self := ""
				var keptUnit, keptCur, keptProfile *string
				if stored != nil {
					self, keptUnit, keptCur, keptProfile = stored.ID, &stored.UnitID, &stored.CurrencyID, stored.ProfileID
				}
				unitCode := nonEmpty(in.UnitCode)
				u, err := refs.Pick(ctx, db, "org_unit", "unitCode", "Unit", unitCode, keptUnit, &p)
				if err != nil {
					return p, err
				}
				if u != nil {
					var level string
					if err := db.Q(ctx).QueryRow(ctx, `SELECT l.code FROM pm.org_unit x JOIN pm.org_level l ON l.id = x.org_level_id WHERE x.id = $1`, u.ID).Scan(&level); err != nil {
						return p, err
					}
					if !strings.EqualFold(level, "company") {
						p.Add("unitCode", fmt.Sprintf("%s bukan unit level Perusahaan; badan hukum dikaitkan ke unit Perusahaan di pohon organisasi.", u.Name))
					} else {
						var other string
						switch err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.legal_entity WHERE org_unit_id = $1 AND NOT is_deleted AND id::text <> $2`, u.ID, self).Scan(&other); {
						case err == nil:
							p.Add("unitCode", fmt.Sprintf("%s sudah punya badan hukum %s.", u.Name, other))
						case !errors.Is(err, pgx.ErrNoRows):
							return p, err
						default:
							in.UnitID = u.ID
						}
					}
				}
				if in.Abbreviation != "" && !p.Has("abbreviation") {
					other, err := refs.Duplicate(ctx, db, "legal_entity", "abbreviation", in.Abbreviation, self, false)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("abbreviation", fmt.Sprintf("Singkatan %s sudah dipakai badan hukum %s.", in.Abbreviation, other))
					}
				}
				if in.NPWP != nil && !p.Has("npwp") {
					other, err := refs.Duplicate(ctx, db, "legal_entity", "npwp", *in.NPWP, self, false)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("npwp", fmt.Sprintf("NPWP ini sudah dipakai badan hukum %s.", other))
					}
				}
				cur, err := refs.Pick(ctx, db, "currency", "currencyCode", "Mata uang", nonEmpty(in.CurrencyCode), keptCur, &p)
				if err != nil {
					return p, err
				}
				if cur != nil {
					in.CurrencyID = cur.ID
				}
				prof, err := refs.Pick(ctx, db, "company_profile", "profileCode", "Profil perusahaan", in.ProfileCode, keptProfile, &p)
				if err != nil {
					return p, err
				}
				if prof != nil {
					in.ProfileID = &prof.ID
				}
				if bookLocked(stored) {
					if in.CurrencyID != "" && in.CurrencyID != stored.CurrencyID {
						p.Add("currencyCode", "Buku sudah berjalan; mata uang fungsional tidak dapat diubah.")
					}
					if in.FiscalYearStartMonth != stored.FiscalYearStartMonth {
						p.Add("fiscalYearStartMonth", "Buku sudah berjalan; bulan awal tahun fiskal tidak dapat diubah.")
					}
					if !sameDate(in.BookStartDate, stored.BookStartDate) {
						p.Add("bookStartDate", "Buku sudah berjalan; tanggal mulai buku tidak dapat diubah.")
					}
				}
				return p, nil
			},
			BeforeDelete: func(ctx context.Context, stored Entity) error {
				if bookLocked(&stored) {
					return apperr.Conflict("BOOKS_OPEN", fmt.Sprintf("Badan hukum %s sudah punya buku berjalan di modul Accounting; tidak dapat dihapus. Nonaktifkan saja.", stored.Name))
				}
				return nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func nonEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func sameDate(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.org_unit_id, u.code, u.name, x.abbreviation, x.npwp, x.functional_currency_id, c.code, c.iso_code,
	x.fiscal_year_start_month, x.reporting_standard, to_char(x.book_start_date, 'YYYY-MM-DD'), x.company_profile_id, pf.code
	FROM pm.legal_entity x JOIN pm.org_unit u ON u.id = x.org_unit_id JOIN pm.currency c ON c.id = x.functional_currency_id
	LEFT JOIN pm.company_profile pf ON pf.id = x.company_profile_id`

func scan(row pgx.Row) (Entity, error) {
	var x Entity
	return x, x.Scan(row, &x.UnitID, &x.UnitCode, &x.UnitName, &x.Abbreviation, &x.NPWP, &x.CurrencyID, &x.CurrencyCode, &x.CurrencyISO,
		&x.FiscalYearStartMonth, &x.ReportingStandard, &x.BookStartDate, &x.ProfileID, &x.ProfileCode)
}

func (r repo) List(ctx context.Context) ([]Entity, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Entity, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Entity, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Entity, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.legal_entity (code, name, description, is_active, valid_from, valid_to, created_by,
		org_unit_id, abbreviation, npwp, functional_currency_id, fiscal_year_start_month, reporting_standard, book_start_date, company_profile_id)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14::date, $15) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.UnitID, in.Abbreviation, in.NPWP, in.CurrencyID,
		in.FiscalYearStartMonth, in.ReportingStandard, in.BookStartDate, in.ProfileID).Scan(&id); err != nil {
		return Entity{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Entity, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.legal_entity SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		org_unit_id = $7, abbreviation = $8, npwp = $9, functional_currency_id = $10, fiscal_year_start_month = $11, reporting_standard = $12,
		book_start_date = $13::date, company_profile_id = $14, updated_at = now(), updated_by = $15, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.UnitID, in.Abbreviation, in.NPWP, in.CurrencyID, in.FiscalYearStartMonth,
		in.ReportingStandard, in.BookStartDate, in.ProfileID, actor); err != nil {
		return Entity{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "legal_entity", id, actor)
}

func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "abbreviation", Column: "abbreviation"}, {Key: "npwp", Column: "npwp"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MBH001"),
			master.NameColumn("Nama Badan Hukum", "PT Global Ekspres Indonesia"),
			{Header: "Kode Unit Perusahaan", Key: "unitCode", Required: true, Convert: master.Lookup(db, "org_unit", "Unit", "code"), Hint: "Kode unit level Perusahaan di Unit Organisasi (sheet Unit Perusahaan).", Example: "MUO002", Width: 16},
			{Header: "Singkatan", Key: "abbreviation", Required: true, Text: true, Hint: "Huruf besar/angka, dipakai di nomor dokumen ({PT}).", Example: "GEX", Width: 10},
			{Header: "NPWP", Key: "npwp", Text: true, Hint: "16 angka; titik dan tanda hubung diabaikan.", Example: "0123456789012345", Width: 20},
			{Header: "Mata Uang Fungsional", Key: "currencyCode", Required: true, Convert: master.Lookup(db, "currency", "Mata uang", "iso_code", "code"), Hint: "Kode ISO, mis. IDR.", Example: "IDR", Width: 12},
			{Header: "Bulan Awal Tahun Fiskal", Key: "fiscalYearStartMonth", Convert: master.Integer, Hint: "1–12; kosong = 1 (Januari).", Example: "1", Width: 12},
			{Header: "Standar Pelaporan", Key: "reportingStandard", Choices: master.Labels(Standards, StandardLabels), Convert: master.ByLabel(StandardLabels), Hint: "Kosong = SAK Entitas Privat.", Example: "SAK Entitas Privat", Width: 22},
			{Header: "Tanggal Mulai Buku", Key: "bookStartDate", Date: true, Hint: "Hari pertama buku di ALIR; boleh diisi menyusul.", Example: "2027-01-01", Width: 14},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			u, err := master.ListRows(ctx, db, `SELECT x.code, x.name FROM pm.org_unit x JOIN pm.org_level l ON l.id = x.org_level_id
				WHERE l.code = 'company' AND x.is_active AND NOT x.is_deleted ORDER BY x.name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Unit Perusahaan", Header: []string{"Kode", "Nama"}, Rows: u}}, nil
		},
	}
}

// BooksRoutes registers POST /pm/legal-entities/{code}/books-open: the Accounting service marks a legal entity whose
// books took their first journal (status books_open); its start date, functional currency and fiscal year then stay.
// Once open, books stay open (a legal entity is deactivated, never reopened as new).
func BooksRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("POST /pm/legal-entities/{code}/books-open", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), "pm.legalEntity", "update")
		if err != nil {
			return err
		}
		var out Entity
		err = db.InTx(r.Context(), func(ctx context.Context) error {
			x, err := repo{db}.Get(ctx, r.PathValue("code"), true)
			if errors.Is(err, master.ErrNotFound) {
				return apperr.NotFound()
			}
			if err != nil {
				return err
			}
			if x.BookStartDate == nil {
				return apperr.Conflict("NO_BOOK_START", fmt.Sprintf("Badan hukum %s belum punya Tanggal mulai buku; isi dulu di Portal Master.", x.Name))
			}
			if !bookLocked(&x) {
				if _, err := db.Q(ctx).Exec(ctx, `UPDATE pm.legal_entity SET status = 'books_open', updated_at = now(), updated_by = $2, version = version + 1 WHERE id = $1`, x.ID, u.ID); err != nil {
					return err
				}
				if err := (outbox.Writer{DB: db}).Write(ctx, outbox.Event{AggregateType: "legal_entity", AggregateID: x.ID, AggregateCode: x.Code,
					Type: "pm.legal_entity.books_opened", Payload: map[string]any{"bookStartDate": x.BookStartDate}, ActorID: u.ID}); err != nil {
					return err
				}
			}
			out, err = repo{db}.byID(ctx, x.ID)
			return err
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
