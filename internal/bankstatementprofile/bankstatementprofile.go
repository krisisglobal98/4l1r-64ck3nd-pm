// Package bankstatementprofile is the master "Profil Mutasi Bank" (Keuangan & Pajak, menu pm.bankStatementProfile):
// how Accounting reads a bank's statement file (csv, xlsx or MT940) without code per bank: the row where the table
// starts, the column of each field, the date and number formats and the rows to skip (Accounting spec, sections 10
// and 12). A profile marked as an assumption was drafted from the bank's usual format, not from a real file.
package bankstatementprofile

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

var Formats = []string{"csv", "xlsx", "mt940"}

var FormatLabels = map[string]string{"csv": "CSV", "xlsx": "Excel (xlsx)", "mt940": "MT940"}

type Profile struct {
	record.Base
	BankID            *string `json:"bankId"`
	BankCode          *string `json:"bankCode"`
	Format            string  `json:"fileFormat"`
	CSVDelimiter      *string `json:"csvDelimiter"`
	HeaderMarker      *string `json:"headerMarker"`
	ColDate           *string `json:"colDate"`
	ColDescription    *string `json:"colDescription"`
	ColReference      *string `json:"colReference"`
	ColDebit          *string `json:"colDebit"`
	ColCredit         *string `json:"colCredit"`
	ColAmount         *string `json:"colAmount"`
	ColDirection      *string `json:"colDirection"`
	DebitMarker       *string `json:"debitMarker"`
	ColBalance        *string `json:"colBalance"`
	DateFormats       *string `json:"dateFormats"`
	ThousandSeparator *string `json:"thousandSeparator"`
	DecimalSeparator  string  `json:"decimalSeparator"`
	IgnorePrefixes    *string `json:"ignorePrefixes"`
	Assumption        bool    `json:"assumption"`
}

type Input struct {
	record.Input
	BankCode, CSVDelimiter, HeaderMarker                          *string
	ColDate, ColDescription, ColReference, ColDebit, ColCredit    *string
	ColAmount, ColDirection, DebitMarker, ColBalance, DateFormats *string
	ThousandSeparator, IgnorePrefixes                             *string
	Format, DecimalSeparator                                      string
	Assumption                                                    bool
	BankID                                                        *string
}

// separator reads a separator field where a space is a value: "space" / "spasi" / " " → " ", "tab" → "\t".
func separator(v record.Values, key string) *string {
	raw, ok := v[key]
	if !ok || raw == nil {
		return nil
	}
	s, _ := raw.(string)
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		if s == " " {
			sp := " "
			return &sp
		}
		return nil
	case "space", "spasi":
		sp := " "
		return &sp
	case "tab":
		t := "\t"
		return &t
	}
	t := strings.TrimSpace(s)
	return &t
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.BankCode = record.OptionalText(v, "bankCode", "Bank", record.MaxCode, &p)
	in.Format = record.Choice(v, "fileFormat", "Format file", Formats, &p)
	in.CSVDelimiter = separator(v, "csvDelimiter")
	if in.CSVDelimiter != nil && !strings.Contains(",;|\t", *in.CSVDelimiter) {
		p.Add("csvDelimiter", "Pemisah kolom CSV: koma, titik koma, | atau tab.")
	}
	text := func(key, label string, max int) *string { return record.OptionalText(v, key, label, max, &p) }
	in.HeaderMarker = text("headerMarker", "Penanda baris judul", 100)
	in.ColDate, in.ColDescription, in.ColReference = text("colDate", "Kolom tanggal", 100), text("colDescription", "Kolom keterangan", 100), text("colReference", "Kolom referensi", 100)
	in.ColDebit, in.ColCredit, in.ColAmount = text("colDebit", "Kolom debit", 100), text("colCredit", "Kolom kredit", 100), text("colAmount", "Kolom nilai", 100)
	in.ColDirection, in.DebitMarker, in.ColBalance = text("colDirection", "Kolom D/K", 100), text("debitMarker", "Tanda uang keluar", 10), text("colBalance", "Kolom saldo", 100)
	in.DateFormats = text("dateFormats", "Format tanggal", 200)
	in.ThousandSeparator = separator(v, "thousandSeparator")
	if in.ThousandSeparator != nil && !strings.Contains(",. '", *in.ThousandSeparator) {
		p.Add("thousandSeparator", "Pemisah ribuan: koma, titik, spasi, atau kosong.")
	}
	in.DecimalSeparator = record.ChoiceOr(v, "decimalSeparator", "Pemisah desimal", []string{".", ","}, ".", &p)
	if in.ThousandSeparator != nil && *in.ThousandSeparator == in.DecimalSeparator && !p.Has("thousandSeparator") {
		p.Add("thousandSeparator", "Pemisah ribuan dan desimal tidak boleh sama.")
	}
	in.IgnorePrefixes = text("ignorePrefixes", "Baris diabaikan", 300)
	in.Assumption = record.Bool(v, "assumption", "Asumsi (belum diuji dengan file nyata)", false, &p)
	if in.Format == "csv" || in.Format == "xlsx" {
		need := func(x *string, key, msg string) {
			if x == nil && !p.Has(key) {
				p.Add(key, msg)
			}
		}
		need(in.HeaderMarker, "headerMarker", "Wajib untuk CSV/Excel: teks salah satu judul kolom, baris itu menjadi awal tabel.")
		need(in.ColDate, "colDate", "Wajib untuk CSV/Excel: judul kolom tanggal.")
		need(in.ColDescription, "colDescription", "Wajib untuk CSV/Excel: judul kolom keterangan.")
		switch {
		case in.ColDebit != nil || in.ColCredit != nil:
			need(in.ColDebit, "colDebit", "Kolom debit dan kredit diisi berpasangan.")
			need(in.ColCredit, "colCredit", "Kolom debit dan kredit diisi berpasangan.")
			if in.ColAmount != nil {
				p.Add("colAmount", "Pilih salah satu: kolom debit + kredit, atau satu kolom nilai.")
			}
		case in.ColAmount == nil:
			p.Add("colDebit", "Isi kolom debit + kredit, atau satu kolom nilai.")
		}
		if in.ColDirection != nil && in.DebitMarker == nil {
			p.Add("debitMarker", "Kolom D/K butuh tanda uang keluar, mis. D atau DB.")
		}
		if in.ColDirection != nil && in.ColAmount == nil && !p.Has("colAmount") {
			p.Add("colDirection", "Kolom D/K hanya dipakai bersama satu kolom nilai.")
		}
		need(in.DateFormats, "dateFormats", "Wajib untuk CSV/Excel, mis. dd/MM/yyyy; dd/MM/yy HH:mm:ss.")
	}
	if in.DateFormats != nil {
		for _, f := range strings.Split(*in.DateFormats, ";") {
			f = strings.TrimSpace(f)
			if f != "" && (!strings.Contains(f, "dd") || !strings.Contains(f, "MM") || !strings.Contains(f, "yy")) {
				p.Add("dateFormats", "Setiap pola memuat dd, MM, dan yy atau yyyy (dipisah titik koma).")
				break
			}
		}
	}
	return in, p
}

func values(x Profile) record.Values {
	v := record.ValuesOf(x.Base)
	o := record.Opt[string]
	v["bankCode"], v["fileFormat"], v["csvDelimiter"], v["headerMarker"] = o(x.BankCode), x.Format, o(x.CSVDelimiter), o(x.HeaderMarker)
	v["colDate"], v["colDescription"], v["colReference"], v["colDebit"], v["colCredit"] = o(x.ColDate), o(x.ColDescription), o(x.ColReference), o(x.ColDebit), o(x.ColCredit)
	v["colAmount"], v["colDirection"], v["debitMarker"], v["colBalance"] = o(x.ColAmount), o(x.ColDirection), o(x.DebitMarker), o(x.ColBalance)
	v["dateFormats"], v["thousandSeparator"], v["decimalSeparator"] = o(x.DateFormats), o(x.ThousandSeparator), x.DecimalSeparator
	v["ignorePrefixes"], v["assumption"] = o(x.IgnorePrefixes), x.Assumption
	return v
}

func New(db *database.DB) *master.Service[Profile, Input] {
	return &master.Service[Profile, Input]{
		Spec: master.Spec[Profile, Input]{
			Menu: "pm.bankStatementProfile", Table: "bank_statement_profile", Noun: "Profil mutasi bank", Import: importSpec(db),
			Base: func(x *Profile) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Profile, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, stored.BankID
				}
				b, err := refs.Pick(ctx, db, "bank", "bankCode", "Bank", in.BankCode, kept, &p)
				if err != nil {
					return p, err
				}
				if b != nil {
					in.BankID = &b.ID
				}
				if !p.Has("name") {
					other, err := refs.Duplicate(ctx, db, "bank_statement_profile", "name", in.Name, self, true)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("name", "Nama profil ini sudah dipakai "+other+".")
					}
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

const cols = `x.bank_id, b.code, x.file_format, x.csv_delimiter, x.header_marker, x.col_date, x.col_description, x.col_reference, x.col_debit, x.col_credit,
	x.col_amount, x.col_direction, x.debit_marker, x.col_balance, x.date_formats, x.thousand_separator, x.decimal_separator, x.ignore_prefixes, x.is_assumption`

var sel = `SELECT ` + record.ColumnsAs("x") + `, ` + cols + ` FROM pm.bank_statement_profile x LEFT JOIN pm.bank b ON b.id = x.bank_id`

func scan(row pgx.Row) (Profile, error) {
	var x Profile
	return x, x.Scan(row, &x.BankID, &x.BankCode, &x.Format, &x.CSVDelimiter, &x.HeaderMarker, &x.ColDate, &x.ColDescription, &x.ColReference,
		&x.ColDebit, &x.ColCredit, &x.ColAmount, &x.ColDirection, &x.DebitMarker, &x.ColBalance, &x.DateFormats, &x.ThousandSeparator,
		&x.DecimalSeparator, &x.IgnorePrefixes, &x.Assumption)
}

func (r repo) List(ctx context.Context) ([]Profile, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Profile, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Profile, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func args(in Input) []any {
	return []any{in.BankID, in.Format, in.CSVDelimiter, in.HeaderMarker, in.ColDate, in.ColDescription, in.ColReference, in.ColDebit, in.ColCredit,
		in.ColAmount, in.ColDirection, in.DebitMarker, in.ColBalance, in.DateFormats, in.ThousandSeparator, in.DecimalSeparator, in.IgnorePrefixes, in.Assumption}
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Profile, error) {
	var id string
	a := append([]any{in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor}, args(in)...)
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.bank_statement_profile (code, name, description, is_active, valid_from, valid_to, created_by,
		bank_id, file_format, csv_delimiter, header_marker, col_date, col_description, col_reference, col_debit, col_credit,
		col_amount, col_direction, debit_marker, col_balance, date_formats, thousand_separator, decimal_separator, ignore_prefixes, is_assumption)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25) RETURNING id`,
		a...).Scan(&id); err != nil {
		return Profile{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Profile, error) {
	a := append([]any{id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor}, args(in)...)
	if err := master.Exec(ctx, r.db, `UPDATE pm.bank_statement_profile SET name = $2, description = $3, is_active = $4, valid_from = $5::date,
		valid_to = $6::date, updated_by = $7, updated_at = now(), version = version + 1,
		bank_id = $8, file_format = $9, csv_delimiter = $10, header_marker = $11, col_date = $12, col_description = $13, col_reference = $14,
		col_debit = $15, col_credit = $16, col_amount = $17, col_direction = $18, debit_marker = $19, col_balance = $20, date_formats = $21,
		thousand_separator = $22, decimal_separator = $23, ignore_prefixes = $24, is_assumption = $25
		WHERE id = $1 AND NOT is_deleted`, a...); err != nil {
		return Profile{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "bank_statement_profile", id, actor)
}

func importSpec(db *database.DB) *master.Import {
	text := func(header, key, hint, example string, width float64) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Text: true, Hint: hint, Example: example, Width: width}
	}
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPB001"),
			master.NameColumn("Nama Profil", "BRI CMS (xlsx)"),
			{Header: "Bank", Key: "bankCode", Convert: master.Lookup(db, "bank", "Bank", "code"), Hint: "Kode bank di master Bank (boleh kosong).", Example: "", Width: 12},
			{Header: "Format", Key: "fileFormat", Required: true, Choices: master.Labels(Formats, FormatLabels), Convert: master.ByLabel(FormatLabels), Example: "Excel (xlsx)", Width: 14},
			text("Pemisah CSV", "csvDelimiter", "Koma, titik koma, | atau tab. Kosong = ditebak.", "", 10),
			text("Penanda Baris Judul", "headerMarker", "Teks salah satu judul kolom; tabel mulai dari baris itu.", "TANGGAL TRANSAKSI", 20),
			text("Kolom Tanggal", "colDate", "Judul kolom tanggal.", "TANGGAL TRANSAKSI", 18),
			text("Kolom Keterangan", "colDescription", "", "URAIAN TRANSAKSI", 18),
			text("Kolom Referensi", "colReference", "", "TELLER", 14),
			text("Kolom Debit", "colDebit", "Uang keluar. Atau kosongkan debit/kredit dan isi Kolom Nilai.", "DEBET", 12),
			text("Kolom Kredit", "colCredit", "Uang masuk.", "KREDIT", 12),
			text("Kolom Nilai", "colAmount", "Satu kolom nilai (negatif = keluar, atau bersama Kolom D/K).", "", 12),
			text("Kolom D/K", "colDirection", "", "", 10),
			text("Tanda Keluar", "debitMarker", "Isi Kolom D/K untuk uang keluar.", "", 10),
			text("Kolom Saldo", "colBalance", "", "SALDO", 12),
			text("Format Tanggal", "dateFormats", "Pola dipisah titik koma.", "dd/MM/yy HH:mm:ss; dd/MM/yyyy", 26),
			text("Pemisah Ribuan", "thousandSeparator", "Koma, titik, spasi, atau kosong.", ",", 10),
			{Header: "Pemisah Desimal", Key: "decimalSeparator", Choices: []string{".", ","}, Hint: "Kosong = titik.", Example: ".", Width: 10, Text: true},
			text("Baris Diabaikan", "ignorePrefixes", "Awalan keterangan baris yang dilewati, dipisah titik koma.", "SALDO AWAL; SALDO AKHIR; TOTAL", 28),
			{Header: "Asumsi", Key: "assumption", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya = belum diuji dengan file nyata.", Example: "Tidak", Width: 8},
		}, master.TailColumns()),
	}
}

// BRIDraft is the draft BRI profile every company starts with (an assumption until a real file is checked).
var BRIDraft = struct {
	Name, Description, Format, HeaderMarker, ColDate, ColDescription, ColReference, ColDebit, ColCredit, ColBalance string
	DateFormats, ThousandSeparator, DecimalSeparator, IgnorePrefixes                                                string
}{
	Name: "BRI (draf)", Description: "Draf dari format umum unduhan mutasi BRI (internet banking/CMS), belum diuji dengan file nyata.",
	Format: "xlsx", HeaderMarker: "TANGGAL TRANSAKSI", ColDate: "TANGGAL TRANSAKSI", ColDescription: "URAIAN TRANSAKSI", ColReference: "TELLER",
	ColDebit: "DEBET", ColCredit: "KREDIT", ColBalance: "SALDO", DateFormats: "dd/MM/yy HH:mm:ss; dd/MM/yyyy; dd-MM-yyyy",
	ThousandSeparator: ",", DecimalSeparator: ".", IgnorePrefixes: "SALDO AWAL; SALDO AKHIR; TOTAL",
}
