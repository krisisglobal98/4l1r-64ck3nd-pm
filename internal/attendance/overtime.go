package attendance

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Tier is a stretch of the overtime of one day: up to and including hour UpTo (nil: every hour after the tier before it)
// counts Factor times.
type Tier struct {
	UpTo   *int    `json:"upTo"`
	Factor float64 `json:"factor"`
}

// maxTiers is how many stretches a kind of day has at most.
const maxTiers = 12

// Kinds of day the multipliers differ by (PP 35/2021 Pasal 31).
var tierFields = []struct{ key, label, header string }{
	{"workday", "Pengali hari kerja", "Hari Kerja"},
	{"rest5", "Pengali hari libur, 5 hari kerja seminggu", "Hari Libur (5 hari kerja)"},
	{"rest6", "Pengali hari libur, 6 hari kerja seminggu", "Hari Libur (6 hari kerja)"},
	{"short", "Pengali libur resmi di hari kerja terpendek", "Libur Resmi di Hari Terpendek"},
}

// RoundModes: how the minutes of an overtime are rounded to RoundTo.
var RoundModes = []string{"down", "nearest", "up"}

var RoundModeLabels = map[string]string{"down": "Ke bawah", "nearest": "Terdekat", "up": "Ke atas"}

// OvertimeRules are what an "Aturan Lembur" says. The rule of a date is the active one in force then with the latest start;
// hours it has been used on are kept with the overtime itself.
type OvertimeRules struct {
	Workday []Tier `json:"workday"`
	Rest5   []Tier `json:"rest5"`
	Rest6   []Tier `json:"rest6"`
	Short   []Tier `json:"short"`
	// RoundTo is in minutes, 1 for every minute; less than MinMinutes is not overtime.
	RoundTo    int    `json:"roundTo"`
	RoundMode  string `json:"roundMode"`
	MinMinutes int    `json:"minMinutes"`
	// DayLimit and WeekLimit, in hours, are warned about: overtime on rest days and official holidays does not count for them.
	DayLimit  float64 `json:"dayLimit"`
	WeekLimit float64 `json:"weekLimit"`
	// MealHours: from so many hours on the company gives food and drink.
	MealHours float64 `json:"mealHours"`
	// LateDays: a supervisor may record an order until so many days after the overtime.
	LateDays int `json:"lateDays"`
	// ExemptGrades and ExemptJabatan are not owed overtime pay, under the regulation ExemptBasis names.
	ExemptGrades  []string `json:"exemptGrades"`
	ExemptJabatan []string `json:"exemptJabatan"`
	ExemptBasis   *string  `json:"exemptBasis"`
	LegalBasis    *string  `json:"legalBasis"`
}

// Overtime is an "Aturan Lembur".
type Overtime struct {
	record.Base
	OvertimeRules
}

type OvertimeInput struct {
	record.Input
	OvertimeRules
}

func (x *OvertimeRules) tiers(key string) *[]Tier {
	switch key {
	case "workday":
		return &x.Workday
	case "rest5":
		return &x.Rest5
	case "rest6":
		return &x.Rest6
	}
	return &x.Short
}

// parseTiers reads the stretches of one kind of day: rising hours, the last one open.
func parseTiers(v record.Values, key, label string, p *record.Problems) []Tier {
	out := []Tier{}
	last := 0
	rows := record.Rows(v, key, label, maxTiers, p)
	for i, r := range rows {
		var q record.Problems
		x := Tier{UpTo: record.OptionalInt(r, "upTo", "Sampai jam ke", 1, &q)}
		if f := record.Decimal(r, "factor", "Pengali", 1, 10, 2, true, &q); f != nil {
			x.Factor = *f
		}
		switch {
		case q.Has("upTo"):
		case x.UpTo == nil && i < len(rows)-1:
			q.Add("upTo", "Sampai jam ke wajib diisi, kecuali di baris terakhir.")
		case x.UpTo != nil && i == len(rows)-1:
			q.Add("upTo", "Kosongkan di baris terakhir: berlaku untuk semua jam berikutnya.")
		case x.UpTo != nil && (*x.UpTo <= last || *x.UpTo > 24):
			q.Add("upTo", "Sampai jam ke harus naik dari baris ke baris, paling besar 24.")
		case x.UpTo != nil:
			last = *x.UpTo
		}
		record.AddRow(p, key, label, i, q)
		out = append(out, x)
	}
	if len(out) == 0 && !p.Has(key) {
		p.Add(key, label+" wajib diisi.")
	}
	return out
}

// hours reads a number of hours in halves.
func hours(v record.Values, key, label string, def, max float64, p *record.Problems) float64 {
	n := record.Decimal(v, key, label, 0.5, max, 1, false, p)
	switch {
	case n == nil:
		return def
	case math.Mod(*n*2, 1) != 0:
		p.Add(key, label+" dalam kelipatan setengah jam, mis. 4 atau 3.5.")
	}
	return *n
}

func ParseOvertime(v record.Values) (OvertimeInput, record.Problems) {
	var p record.Problems
	in := OvertimeInput{Input: record.ParseInput(v, &p)}
	for _, f := range tierFields {
		*in.tiers(f.key) = parseTiers(v, f.key, f.label, &p)
	}
	in.RoundTo = intOr(v, "roundTo", "Pembulatan (menit)", 1, 1, 60, &p)
	if !p.Has("roundTo") && 60%in.RoundTo != 0 {
		p.Add("roundTo", "Pembulatan harus membagi satu jam, mis. 1, 5, 10, 15, 30, atau 60 menit.")
	}
	in.RoundMode = record.ChoiceOr(v, "roundMode", "Arah pembulatan", RoundModes, "down", &p)
	in.MinMinutes = intOr(v, "minMinutes", "Paling sedikit (menit)", 0, 0, 240, &p)
	in.DayLimit = hours(v, "dayLimit", "Batas sehari (jam)", 4, 24, &p)
	in.WeekLimit = hours(v, "weekLimit", "Batas seminggu (jam)", 18, 168, &p)
	if !p.Has("dayLimit") && !p.Has("weekLimit") && in.WeekLimit < in.DayLimit {
		p.Add("weekLimit", "Batas seminggu tidak boleh kurang dari batas sehari.")
	}
	in.MealHours = hours(v, "mealHours", "Makan dan minum mulai (jam)", 4, 24, &p)
	in.LateDays = intOr(v, "lateDays", "Perintah paling lambat (hari sesudahnya)", 0, 0, 31, &p)
	in.ExemptGrades = record.Codes(v, "exemptGrades", "Grade tanpa upah lembur", &p)
	in.ExemptJabatan = record.Codes(v, "exemptJabatan", "Jabatan tanpa upah lembur", &p)
	in.ExemptBasis = record.OptionalText(v, "exemptBasis", "Dasar pengecualian", 200, &p)
	if exempt := len(in.ExemptGrades)+len(in.ExemptJabatan) > 0; exempt && in.ExemptBasis == nil && !p.Has("exemptBasis") {
		p.Add("exemptBasis", "Isi pasal Peraturan Perusahaan yang mengaturnya. Tanpa itu upah lembur tetap wajib dibayar (PP 35/2021 Pasal 27).")
	} else if !exempt && in.ExemptBasis != nil {
		p.Add("exemptBasis", "Pilih grade atau jabatannya, atau kosongkan dasar pengecualian.")
	}
	in.LegalBasis = record.OptionalText(v, "legalBasis", "Dasar aturan", 200, &p)
	return in, p
}

func tierValues(list []Tier) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = map[string]any{"upTo": record.Opt(x.UpTo), "factor": x.Factor}
	}
	return out
}

func overtimeValues(x Overtime) record.Values {
	v := record.ValuesOf(x.Base)
	for _, f := range tierFields {
		v[f.key] = tierValues(*x.tiers(f.key))
	}
	v["roundTo"], v["roundMode"], v["minMinutes"] = x.RoundTo, x.RoundMode, x.MinMinutes
	v["dayLimit"], v["weekLimit"], v["mealHours"], v["lateDays"] = x.DayLimit, x.WeekLimit, x.MealHours, x.LateDays
	v["exemptGrades"], v["exemptJabatan"], v["exemptBasis"] = x.ExemptGrades, x.ExemptJabatan, record.Opt(x.ExemptBasis)
	v["legalBasis"] = record.Opt(x.LegalBasis)
	return v
}

var overtimeCols = []string{"workday", "rest5", "rest6", "short", "round_to", "round_mode", "min_minutes", "day_limit::float8", "week_limit::float8", "meal_hours::float8",
	"late_days", "exempt_grades", "exempt_jabatan", "exempt_basis", "legal_basis"}

func (x *OvertimeRules) targets(raw *[4][]byte) []any {
	return []any{&raw[0], &raw[1], &raw[2], &raw[3], &x.RoundTo, &x.RoundMode, &x.MinMinutes, &x.DayLimit, &x.WeekLimit, &x.MealHours,
		&x.LateDays, &x.ExemptGrades, &x.ExemptJabatan, &x.ExemptBasis, &x.LegalBasis}
}

func (x *OvertimeRules) read(raw [4][]byte) error {
	for i, f := range tierFields {
		if err := json.Unmarshal(raw[i], x.tiers(f.key)); err != nil {
			return err
		}
	}
	return nil
}

func scanOvertime(row pgx.Row) (Overtime, error) {
	var x Overtime
	var raw [4][]byte
	if err := x.Scan(row, x.targets(&raw)...); err != nil {
		return x, err
	}
	return x, x.read(raw)
}

func NewOvertimes(db *database.DB) *master.Service[Overtime, OvertimeInput] {
	return &master.Service[Overtime, OvertimeInput]{
		Spec: master.Spec[Overtime, OvertimeInput]{
			Menu: "pm.overtimeRule", Table: "overtime_rule", Noun: "Aturan lembur", Import: overtimeImport(db),
			Base: func(x *Overtime) *record.Base { return &x.Base }, Values: overtimeValues, Parse: ParseOvertime,
			SetCode: func(in *OvertimeInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *OvertimeInput, stored *Overtime, p record.Problems) (record.Problems, error) {
				self := ""
				var was OvertimeRules
				if stored != nil {
					self, was = stored.ID, stored.OvertimeRules
				}
				var err error
				if !p.Has("exemptGrades") {
					if in.ExemptGrades, err = refs.PickCodes(ctx, db, "grade", "exemptGrades", "Grade", in.ExemptGrades, was.ExemptGrades, &p); err != nil {
						return p, err
					}
				}
				if !p.Has("exemptJabatan") {
					if in.ExemptJabatan, err = refs.PickCodes(ctx, db, "jabatan", "exemptJabatan", "Jabatan", in.ExemptJabatan, was.ExemptJabatan, &p); err != nil {
						return p, err
					}
				}
				return uniqueName(ctx, db, "overtime_rule", "Aturan lembur", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Overtime, OvertimeInput]{DB: db, Table: "overtime_rule", Cols: overtimeCols, Scan: scanOvertime,
			Input: func(in *OvertimeInput) *record.Input { return &in.Input },
			Args: func(in OvertimeInput) []any {
				out := []any{}
				for _, f := range tierFields {
					raw, _ := json.Marshal(*in.tiers(f.key))
					out = append(out, raw)
				}
				return append(out, in.RoundTo, in.RoundMode, in.MinMinutes, in.DayLimit, in.WeekLimit, in.MealHours, in.LateDays, in.ExemptGrades, in.ExemptJabatan, in.ExemptBasis, in.LegalBasis)
			},
			Order: "valid_from DESC NULLS LAST, lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func overtimeImport(db *database.DB) *master.Import {
	example := map[string]string{"workday": "1 = 1.5, seterusnya = 2", "rest5": "8 = 2, 9 = 3, seterusnya = 4", "rest6": "7 = 2, 8 = 3, seterusnya = 4", "short": "5 = 2, 6 = 3, seterusnya = 4"}
	cols := []master.ImportColumn{master.CodeColumn("MLB001"), master.NameColumn("Nama Aturan", "Lembur PP 35/2021")}
	alias := map[string]string{}
	for _, f := range tierFields {
		cols = append(cols, master.ImportColumn{Header: f.header, Key: f.key, Required: true, Convert: tiersCell, Example: example[f.key], Width: 30,
			Hint: "Sampai jam ke berapa = pengali, dipisah koma, diakhiri seterusnya. Mis. 1 = 1.5, seterusnya = 2 berarti jam pertama 1,5 kali dan jam berikutnya 2 kali."})
		alias[f.key], alias[f.key+".*.upTo"], alias[f.key+".*.factor"] = f.header, f.header, f.header
	}
	number := func(header, key, hint, example string, convert func(context.Context, string) (any, string, error)) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Convert: convert, Hint: hint, Example: example, Width: 16}
	}
	cols = append(cols,
		number("Pembulatan (menit)", "roundTo", "1, 5, 10, 15, 30, atau 60. Kosong berarti 1: setiap menit dihitung.", "1", master.Integer),
		master.ImportColumn{Header: "Arah Pembulatan", Key: "roundMode", Choices: master.Labels(RoundModes, RoundModeLabels), Convert: master.ByLabel(RoundModeLabels), Hint: "Kosong berarti Ke bawah.", Example: "Ke bawah", Width: 16},
		number("Paling Sedikit (menit)", "minMinutes", "Lembur yang lebih singkat tidak dihitung. Kosong berarti 0.", "0", master.Integer),
		number("Batas Sehari (jam)", "dayLimit", "Kosong berarti 4 (PP 35/2021 Pasal 26).", "4", master.Number),
		number("Batas Seminggu (jam)", "weekLimit", "Kosong berarti 18 (PP 35/2021 Pasal 26).", "18", master.Number),
		number("Makan dan Minum Mulai (jam)", "mealHours", "Kosong berarti 4 (PP 35/2021 Pasal 29).", "4", master.Number),
		number("Perintah Paling Lambat (hari sesudahnya)", "lateDays", "Kosong berarti 0: harus dibuat paling lambat di tanggal lemburnya.", "1", master.Integer),
		master.ImportColumn{Header: "Grade Tanpa Upah Lembur", Key: "exemptGrades", Convert: codeList(db, "grade", "Grade"), Hint: "Kode atau nama, pisahkan dengan koma. Hanya bila diatur di Peraturan Perusahaan.", Width: 26},
		master.ImportColumn{Header: "Jabatan Tanpa Upah Lembur", Key: "exemptJabatan", Convert: codeList(db, "jabatan", "Jabatan"), Hint: "Kode atau nama, pisahkan dengan koma. Hanya bila diatur di Peraturan Perusahaan.", Width: 26},
		master.ImportColumn{Header: "Dasar Pengecualian", Key: "exemptBasis", Hint: "Pasal Peraturan Perusahaan; wajib bila ada grade atau jabatan yang dikecualikan.", Width: 28},
		master.ImportColumn{Header: "Dasar Aturan", Key: "legalBasis", Hint: "Pasal peraturan yang diikuti.", Example: "PP 35/2021 Pasal 26 sampai 32", Width: 28})
	return &master.Import{
		Unique:  []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns(cols, master.TailColumns()),
		Alias:   alias,
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			var out []master.ImportList
			for _, x := range []struct{ sheet, table string }{{"Grade", "grade"}, {"Jabatan", "jabatan"}} {
				rows, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.`+x.table+` WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
				if err != nil {
					return nil, err
				}
				out = append(out, master.ImportList{Sheet: x.sheet, Header: []string{"Kode", "Nama"}, Rows: rows})
			}
			return out, nil
		},
	}
}

func parts(s string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// tiersCell reads "1 = 1.5, seterusnya = 2".
func tiersCell(_ context.Context, s string) (any, string, error) {
	out := []any{}
	for _, part := range parts(s) {
		until, factor, ok := strings.Cut(part, "=")
		f, err := strconv.ParseFloat(strings.TrimSpace(factor), 64)
		if !ok || err != nil {
			return nil, `Tulis seperti "1 = 1.5, seterusnya = 2"; desimal dengan titik.`, nil
		}
		row := map[string]any{"factor": f, "upTo": nil}
		if until = strings.TrimSpace(until); !strings.EqualFold(until, "seterusnya") {
			n, err := strconv.Atoi(until)
			if err != nil {
				return nil, fmt.Sprintf(`"%s" bukan jam: isi bilangan bulat atau seterusnya.`, until), nil
			}
			row["upTo"] = n
		}
		out = append(out, row)
	}
	return out, "", nil
}

// codeList reads codes or names of live records of table, parted by commas.
func codeList(db *database.DB, table, label string) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, table, label, "code", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		out := []any{}
		for _, part := range parts(s) {
			code, problem, err := one(ctx, part)
			if problem != "" || err != nil {
				return nil, problem, err
			}
			out = append(out, code)
		}
		return out, "", nil
	}
}

type OvertimeView struct {
	head
	// Active: usable on the dates ValidFrom–ValidTo (either nil: open); InUse says whether that is today.
	Active    bool    `json:"active"`
	ValidFrom *string `json:"validFrom"`
	ValidTo   *string `json:"validTo"`
	OvertimeRules
}

// overtimeRead serves the rules, the latest start first. exemptJabatan holds every jabatan not owed overtime pay: the ones
// named and those of the grades named.
func overtimeRead(mux *http.ServeMux, db *database.DB) {
	cols := ""
	for _, c := range overtimeCols {
		if c == "exempt_jabatan" {
			cols += `, ARRAY(SELECT j.code::text FROM pm.jabatan j LEFT JOIN pm.grade g ON g.id = j.grade_id WHERE NOT j.is_deleted
				AND (lower(j.code) IN (SELECT lower(c) FROM unnest(x.exempt_jabatan) c) OR lower(g.code) IN (SELECT lower(c) FROM unnest(x.exempt_grades) c)) ORDER BY j.code)`
			continue
		}
		cols += ", x." + c
	}
	route(mux, db, "GET /pm/overtime-rules", `SELECT x.code, x.name, `+live+`, x.is_active, x.valid_from, x.valid_to`+cols+` FROM pm.overtime_rule x`, `x.valid_from DESC NULLS LAST, x.code`,
		func(rows pgx.Rows) (v OvertimeView, err error) {
			var raw [4][]byte
			var from, to *time.Time
			if err := rows.Scan(append([]any{&v.Code, &v.Name, &v.InUse, &v.Active, &from, &to}, v.targets(&raw)...)...); err != nil {
				return v, err
			}
			day := func(t *time.Time) *string {
				if t == nil {
					return nil
				}
				s := t.Format(time.DateOnly)
				return &s
			}
			v.ValidFrom, v.ValidTo = day(from), day(to)
			return v, v.read(raw)
		})
}
