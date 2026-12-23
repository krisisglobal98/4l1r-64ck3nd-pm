// Package sysparam is the master "System Parameter" (Pengaturan Sistem, menu pm.systemParameter): named values the
// application modules read by key, e.g. INVOICE_DEFAULT_DUE_DAYS (Freight Forwarding). A module reads one through GET
// /pm/parameters/{key}, open to every signed-in user of the tenant.
package sysparam

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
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
)

type Parameter struct {
	record.Base
	Key    string `json:"key"`
	Value  string `json:"value"`
	Module string `json:"module"`
}

type Input struct {
	record.Input
	Key, Value, Module string
}

// Modules a parameter belongs to.
var Modules = []string{"umum", "freight-forwarding", "finance", "hr", "visitor", "accounting", "phone", "ticket-support"}

// isoCodes checks a comma-separated list of 1..max currency ISO codes (3 letters, e.g. IDR,USD).
func isoCodes(max int) func(string) string {
	return func(v string) string {
		parts := strings.Split(v, ",")
		if len(parts) > max {
			return fmt.Sprintf("Paling banyak %d kode mata uang.", max)
		}
		for _, x := range parts {
			if !isoCode.MatchString(strings.ToUpper(strings.TrimSpace(x))) {
				if max == 1 {
					return "Isi kode ISO mata uang 3 huruf, mis. IDR."
				}
				return "Isi kode ISO mata uang 3 huruf dipisah koma, mis. IDR,USD."
			}
		}
		return ""
	}
}

var isoCode = regexp.MustCompile(`^[A-Z]{3}$`)

// minutes checks a count of minutes in [lo, hi].
func minutes(lo, hi int) func(string) string {
	return func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < lo || n > hi {
			return fmt.Sprintf("Jumlah menit %d–%d.", lo, hi)
		}
		return ""
	}
}

// days checks a count of days in [lo, hi].
func days(lo, hi int) func(string) string {
	return func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < lo || n > hi {
			return fmt.Sprintf("Jumlah hari %d–%d.", lo, hi)
		}
		return ""
	}
}

// Known are the parameters the modules read, with what their value must be.
var Known = map[string]struct {
	Module string
	Check  func(string) string // a problem, or ""
}{
	"INVOICE_DEFAULT_DUE_DAYS": {"freight-forwarding", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 0 || n > 365 {
			return "Jumlah hari 0–365."
		}
		return ""
	}},
	// The tax type (Jenis Pajak code) a Freight Forwarding selling charge takes when no PPN is chosen: a line always
	// has its PPN, e.g. NON PPN.
	"NON_PPN_TAX_CODE": {"freight-forwarding", func(v string) string {
		if t := strings.TrimSpace(v); t == "" || len(t) > 40 || strings.ContainsAny(t, " \t") {
			return "Isi kode Jenis Pajak, mis. MPJ005."
		}
		return ""
	}},
	// How an invoice's PPN is rounded by default (the invoice page may change it per invoice): BIASA (half up),
	// KE_BAWAH (down), KE_ATAS (up). The PPN of the tax invoice (e-Faktur) is always rounded down.
	"INVOICE_PPN_ROUNDING": {"freight-forwarding", func(v string) string {
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "BIASA", "KE_BAWAH", "KE_ATAS":
			return ""
		}
		return "Nilai: BIASA, KE_BAWAH, atau KE_ATAS."
	}},
	// The company's currencies (ISO codes of Mata Uang): BASE_CURRENCY is the bookkeeping one (profit in one currency,
	// "setara IDR"); ALLOWED_CURRENCIES the ones its documents use (a short list shows as buttons; empty: every active
	// currency); DEFAULT_CURRENCY the one a new line starts in.
	// Where a company's daily USD rate comes from, besides its users: TIDAK_AKTIF (default: entered by hand),
	// EXCHANGERATE_API (market rate; commercial conversion allowed with the attribution "Rates By Exchange Rate API"),
	// BI_JISDOR (Bank Indonesia's JISDOR page; only for a company that has made sure of its right to use it).
	"EXCHANGE_RATE_SOURCE": {"umum", func(v string) string {
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "TIDAK_AKTIF", "EXCHANGERATE_API", "BI_JISDOR", "ECB":
			return ""
		}
		return "Nilai: TIDAK_AKTIF, EXCHANGERATE_API, ECB, atau BI_JISDOR."
	}},
	// Accounting: the legal entity (Badan Hukum code or Singkatan) of module documents that name none; working days of
	// soft close after a month ends (only adjusting journals then); hours a reopened period stays open; the Kurs rate
	// type used to revalue foreign-currency balances.
	"ACCT_DEFAULT_LEGAL_ENTITY": {"accounting", func(v string) string {
		if t := strings.TrimSpace(v); t == "" || len(t) > 40 || strings.ContainsAny(t, " \t") {
			return "Isi kode atau singkatan Badan Hukum, mis. MBH001 atau GEX."
		}
		return ""
	}},
	"ACCT_SOFT_CLOSE_DAYS": {"accounting", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 0 || n > 20 {
			return "Jumlah hari kerja 0–20."
		}
		return ""
	}},
	"ACCT_REOPEN_HOURS": {"accounting", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 168 {
			return "Jumlah jam 1–168."
		}
		return ""
	}},
	"ACCT_FX_RATE_TYPE": {"accounting", func(v string) string {
		switch strings.TrimSpace(v) {
		case "bi_middle", "tax", "market", "bank_buy", "bank_sell", "internal":
			return ""
		}
		return "Nilai: bi_middle, tax, market, bank_buy, bank_sell, atau internal (jenis kurs di master Kurs)."
	}},
	"BASE_CURRENCY":      {"umum", isoCodes(1)},
	"ALLOWED_CURRENCIES": {"umum", isoCodes(20)},
	"DEFAULT_CURRENCY":   {"umum", isoCodes(1)},
	// Buku Tamu: minutes a checked-in visitor waits before the host is reminded, and before the unit's next receiver is
	// told (defaults 10 and 15); months a finished visit keeps the visitor's name and contact before it is anonymised
	// (default 12).
	"VISITOR_WAIT_REMIND_MINUTES":   {"visitor", minutes(1, 120)},
	"VISITOR_WAIT_ESCALATE_MINUTES": {"visitor", minutes(1, 240)},
	"VISITOR_DATA_RETENTION_MONTHS": {"visitor", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 120 {
			return "Jumlah bulan 1–120."
		}
		return ""
	}},
	// Phone Extension: months a unit's contacts stay verified (default 6); days a number given up waits before another
	// extension takes it (default 30); the link scheme of the Hubungi button (default tel; sip, callto or a softphone's).
	// Ticket Support: working days a resolved ticket waits for the reporter before it closes (default 3); days a closed
	// ticket may still be reopened (7); working days a ticket waits for the reporter before a reminder (2) and before it
	// closes unanswered (5); the largest attachment in MB (10).
	"TICKET_AUTO_CLOSE_DAYS":     {"ticket-support", days(1, 30)},
	"TICKET_REOPEN_DAYS":         {"ticket-support", days(0, 90)},
	"TICKET_PENDING_REMIND_DAYS": {"ticket-support", days(1, 30)},
	"TICKET_PENDING_CLOSE_DAYS":  {"ticket-support", days(1, 60)},
	"TICKET_ATTACH_MAX_MB": {"ticket-support", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 50 {
			return "Ukuran 1–50 MB."
		}
		return ""
	}},
	"PHONE_VERIFY_MONTHS": {"phone", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 36 {
			return "Jumlah bulan 1–36."
		}
		return ""
	}},
	"PHONE_REUSE_COOLDOWN_DAYS": {"phone", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 0 || n > 365 {
			return "Jumlah hari 0–365."
		}
		return ""
	}},
	// Days a PBX file's registration status stays shown on the extensions (default 7; older: not shown at all).
	"PHONE_PBX_STATUS_DAYS": {"phone", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 90 {
			return "Jumlah hari 1–90."
		}
		return ""
	}},
	// Employee Management: where the company keeps its employees (PM: Portal Master's Karyawan is edited directly; EM:
	// only Employee Management changes it); days a change may take effect in the past before only an HR manager may
	// make it (default 31); days before a contract, probation or document ends that HR is reminded (default 30); the
	// smallest group a report breaks down by gender or age (default 5).
	"EMPLOYEE_SOURCE": {"hr", func(v string) string {
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "PM", "EM":
			return ""
		}
		return "Nilai: PM (Karyawan diubah di Portal Master) atau EM (hanya lewat Employee Management)."
	}},
	"EM_RETRO_DAYS": {"hr", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 0 || n > 365 {
			return "Jumlah hari 0–365."
		}
		return ""
	}},
	"EM_CONTRACT_REMIND_DAYS": {"hr", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 180 {
			return "Jumlah hari 1–180."
		}
		return ""
	}},
	"EM_SMALL_GROUP": {"hr", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 1 || n > 50 {
			return "Jumlah orang 1–50."
		}
		return ""
	}},
	// Years after an employee left before their personal data (K3/K4) is erased (decision E12: set once the company's
	// JRA says so); 0 or absent keeps it.
	"EM_PRIVATE_RETENTION_YEARS": {"hr", func(v string) string {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n < 0 || n > 100 {
			return "Jumlah tahun 0–100 (0: tidak dihapus otomatis)."
		}
		return ""
	}},
	"PHONE_CALL_SCHEME": {"phone", func(v string) string {
		if !callScheme.MatchString(strings.TrimSpace(v)) {
			return "Skema tautan huruf kecil tanpa titik dua, mis. tel, sip, atau callto."
		}
		return ""
	}},
}

var callScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,19}$`)

var key = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Key = strings.ToUpper(strings.TrimSpace(record.RequiredText(v, "key", "Kunci", 60, &p)))
	if in.Key != "" && !key.MatchString(in.Key) {
		p.Add("key", "Kunci berisi huruf besar, angka, dan garis bawah, diawali huruf, mis. INVOICE_DEFAULT_DUE_DAYS.")
	}
	in.Value = record.RequiredText(v, "value", "Nilai", 500, &p)
	in.Module = record.ChoiceOr(v, "module", "Modul", Modules, "umum", &p)
	if k, ok := Known[in.Key]; ok && !p.Has("value") {
		if msg := k.Check(in.Value); msg != "" {
			p.Add("value", msg)
		}
	}
	return in, p
}

func values(x Parameter) record.Values {
	v := record.ValuesOf(x.Base)
	v["key"], v["value"], v["module"] = x.Key, x.Value, x.Module
	return v
}

func New(db *database.DB) *master.Service[Parameter, Input] {
	return &master.Service[Parameter, Input]{
		Spec: master.Spec[Parameter, Input]{
			Menu: "pm.systemParameter", Table: "system_parameter", Noun: "System parameter",
			Base: func(x *Parameter) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Parameter, p record.Problems) (record.Problems, error) {
				if stored != nil && stored.Key != in.Key {
					p.Add("key", "Kunci tidak dapat diubah; modul membacanya dengan kunci ini.")
					return p, nil
				}
				if p.Has("key") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				var other string
				switch err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.system_parameter WHERE param_key = $1 AND NOT is_deleted AND id::text <> $2`, in.Key, self).Scan(&other); {
				case err == nil:
					p.Add("key", fmt.Sprintf("Kunci %s sudah dipakai parameter %s.", in.Key, other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.param_key, x.param_value, x.module FROM pm.system_parameter x`

func scan(row pgx.Row) (Parameter, error) {
	var x Parameter
	return x, x.Scan(row, &x.Key, &x.Value, &x.Module)
}

func (r repo) List(ctx context.Context) ([]Parameter, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.module, x.param_key`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Parameter, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Parameter, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Parameter, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.system_parameter (code, name, description, is_active, valid_from, valid_to, created_by, param_key, param_value, module)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Key, in.Value, in.Module).Scan(&id); err != nil {
		return Parameter{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Parameter, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.system_parameter SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		param_value = $7, module = $8, updated_at = now(), updated_by = $9, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Value, in.Module, actor); err != nil {
		return Parameter{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "system_parameter", id, actor)
}

// ReadRoutes registers GET /pm/parameters/{key}: {key, value} of the active parameter (404 when none), for the modules.
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/parameters/{key}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		k := strings.ToUpper(r.PathValue("key"))
		var v string
		err := db.Q(r.Context()).QueryRow(r.Context(), `SELECT param_value FROM pm.system_parameter WHERE param_key = $1 AND is_active AND NOT is_deleted
			AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)`, k).Scan(&v)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, map[string]string{"key": k, "value": v})
	}))
}
