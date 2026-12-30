package attendance

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Anchors: from which date a pattern counts its first day.
var Anchors = []string{"monday", "start"}

var AnchorLabels = map[string]string{"monday": "Mulai hari Senin", "start": "Mulai tanggal penugasan"}

// MaxDays is the longest cycle.
const MaxDays = 62

// Day is one day of a cycle; no shift is a day off.
type Day struct {
	ShiftCode *string `json:"shiftCode"`
}

// Pattern is a "Pola Jadwal".
type Pattern struct {
	record.Base
	Anchor        string `json:"anchor"`
	Days          []Day  `json:"days"`
	FollowHoliday bool   `json:"followHoliday"`
	SortOrder     int    `json:"sortOrder"`
}

type PatternInput struct {
	record.Input
	Anchor        string
	Days          []Day
	FollowHoliday bool
	SortOrder     int
}

func ParsePattern(v record.Values) (PatternInput, record.Problems) {
	var p record.Problems
	in := PatternInput{Input: record.ParseInput(v, &p), Days: []Day{}}
	in.Anchor = record.ChoiceOr(v, "anchor", "Awal siklus", Anchors, "monday", &p)
	in.FollowHoliday = record.Bool(v, "followHoliday", "Libur pada hari libur resmi", true, &p)
	in.SortOrder = sortOrder(v, &p)
	works := false
	for i, r := range record.Rows(v, "days", "Hari", MaxDays, &p) {
		var q record.Problems
		d := Day{ShiftCode: record.OptionalText(r, "shiftCode", "Shift", record.MaxCode, &q)}
		works = works || d.ShiftCode != nil || len(q) > 0
		record.AddRow(&p, "days", "Hari", i, q)
		in.Days = append(in.Days, d)
	}
	switch {
	case p.Has("days"):
	case !works:
		p.Add("days", "Isi hari dalam siklus, minimal satu hari kerja.")
	case in.Anchor == "monday" && len(in.Days)%7 != 0:
		p.Add("days", fmt.Sprintf("Siklus yang mulai hari Senin harus 7, 14, 21 hari, dan seterusnya; sekarang %d hari.", len(in.Days)))
	}
	return in, p
}

func patternValues(x Pattern) record.Values {
	v := record.ValuesOf(x.Base)
	days := make([]any, len(x.Days))
	for i, d := range x.Days {
		days[i] = map[string]any{"shiftCode": record.Opt(d.ShiftCode)}
	}
	v["anchor"], v["days"], v["followHoliday"], v["sortOrder"] = x.Anchor, days, x.FollowHoliday, x.SortOrder
	return v
}

func scanPattern(row pgx.Row) (Pattern, error) {
	var x Pattern
	var days []byte
	if err := x.Scan(row, &x.Anchor, &days, &x.FollowHoliday, &x.SortOrder); err != nil {
		return x, err
	}
	return x, json.Unmarshal(days, &x.Days)
}

func NewPatterns(db *database.DB) *master.Service[Pattern, PatternInput] {
	return &master.Service[Pattern, PatternInput]{
		Spec: master.Spec[Pattern, PatternInput]{
			Menu: "pm.workPattern", Table: "work_pattern", Noun: "Pola jadwal", Import: patternImport(db),
			Base: func(x *Pattern) *record.Base { return &x.Base }, Values: patternValues, Parse: ParsePattern,
			SetCode: func(in *PatternInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *PatternInput, stored *Pattern, p record.Problems) (record.Problems, error) {
				self := ""
				kept := map[string]bool{}
				if stored != nil {
					self = stored.ID
					for _, d := range stored.Days {
						if d.ShiftCode != nil {
							kept[strings.ToLower(*d.ShiftCode)] = true
						}
					}
				}
				if err := checkShifts(ctx, db, in, kept, &p); err != nil {
					return p, err
				}
				return uniqueName(ctx, db, "work_pattern", "Pola jadwal", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Pattern, PatternInput]{DB: db, Table: "work_pattern", Cols: []string{"anchor", "days", "follow_holiday", "sort_order"}, Scan: scanPattern,
			Input: func(in *PatternInput) *record.Input { return &in.Input },
			Args: func(in PatternInput) []any {
				days, _ := json.Marshal(in.Days)
				return []any{in.Anchor, days, in.FollowHoliday, in.SortOrder}
			},
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// checkShifts resolves the shifts of the cycle, each once; an inactive one stays when the pattern already holds it
// (kept). They stay locked until the transaction ends, so none is deleted in between.
func checkShifts(ctx context.Context, db *database.DB, in *PatternInput, kept map[string]bool, p *record.Problems) error {
	if p.Has("days") {
		return nil
	}
	codes := []string{}
	for _, d := range in.Days {
		if d.ShiftCode != nil {
			codes = append(codes, strings.ToLower(*d.ShiftCode))
		}
	}
	rows, err := db.Q(ctx).Query(ctx, `SELECT code, name, is_active FROM pm.work_shift WHERE lower(code) = ANY($1) AND NOT is_deleted ORDER BY id FOR SHARE`, codes)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[string]refs.Ref{}
	for rows.Next() {
		var r refs.Ref
		if err := rows.Scan(&r.Code, &r.Name, &r.Active); err != nil {
			return err
		}
		found[strings.ToLower(r.Code)] = r
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range in.Days {
		d := &in.Days[i]
		if d.ShiftCode == nil {
			continue
		}
		r, ok := found[strings.ToLower(*d.ShiftCode)]
		switch {
		case !ok:
			p.Add(record.RowField("days", i, "shiftCode"), fmt.Sprintf("Hari baris %d: Shift \"%s\" tidak ditemukan.", i+1, *d.ShiftCode))
		case !r.Active && !kept[strings.ToLower(r.Code)]:
			p.Add(record.RowField("days", i, "shiftCode"), fmt.Sprintf("Hari baris %d: Shift %s nonaktif.", i+1, r.Name))
		default:
			code := r.Code
			d.ShiftCode = &code
		}
	}
	return nil
}

func patternImport(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJW001"),
			master.NameColumn("Nama Pola", "Tiga Shift 5-1"),
			{Header: "Awal Siklus", Key: "anchor", Choices: master.Labels(Anchors, AnchorLabels), Convert: master.ByLabel(AnchorLabels), Hint: "Mulai hari Senin: siklus 7, 14, 21 hari, dan seterusnya. Mulai tanggal penugasan: panjang bebas. Kosong berarti Mulai hari Senin.", Example: "Mulai tanggal penugasan", Width: 24},
			{Header: "Hari Siklus", Key: "days", Required: true, Convert: daysCell(db), Hint: "Berurutan, satu hari per baris (Alt+Enter) atau pisahkan dengan koma: kode atau nama shift, atau Libur. Hari yang sama berturut-turut boleh ditulis dengan x, mis. MSF001 x5. Paling banyak 62 hari.", Example: "MSF001 x5, Libur x2", Width: 36},
			{Header: "Libur pada Hari Libur Resmi", Key: "followHoliday", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya untuk kantor; Tidak untuk shift yang tetap berjalan. Kosong berarti Ya.", Example: "Tidak", Width: 16},
			sortColumn(),
		}, master.TailColumns()),
		Alias: map[string]string{"days": "Hari Siklus", "days.*.shiftCode": "Hari Siklus"},
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			rows, err := master.ListRows(ctx, db, `SELECT code, name, to_char(start_time, 'HH24:MI') || '–' || to_char(end_time, 'HH24:MI') FROM pm.work_shift
				WHERE is_active AND NOT is_deleted ORDER BY start_time, code`, 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Shift Kerja", Header: []string{"Kode", "Nama", "Jam"}, Rows: rows}}, nil
		},
	}
}

var times = regexp.MustCompile(`(?i)^(.*\S)\s+x\s*([0-9]{1,3})$`)

// daysCell reads the days of a cycle: "MSF001 x5, Libur x2".
func daysCell(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "work_shift", "Shift", "code", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		out := []any{}
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n := 1
			if m := times.FindStringSubmatch(part); m != nil {
				part = m[1]
				n, _ = strconv.Atoi(m[2])
			}
			var shift any
			if !strings.EqualFold(part, "libur") && !strings.EqualFold(part, "off") {
				code, problem, err := one(ctx, part)
				if problem != "" || err != nil {
					return nil, problem, err
				}
				shift = code
			}
			if n < 1 || len(out)+n > MaxDays {
				return nil, fmt.Sprintf("Siklus berisi 1 sampai %d hari.", MaxDays), nil
			}
			for range n {
				out = append(out, map[string]any{"shiftCode": shift})
			}
		}
		return out, "", nil
	}
}
