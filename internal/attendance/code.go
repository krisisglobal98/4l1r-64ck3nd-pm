package attendance

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
	"alir.local/pm-service/internal/visitortype"
)

// Categories of a code: the results of the daily calculation. A day without a punch and without a request is
// "unexplained" until HR has looked into it; only HR makes it "absent" (mangkir).
var Categories = []string{"present", "incomplete", "unexplained", "absent", "leave", "permit", "sick", "duty", "dayoff", "holiday"}

var CategoryLabels = map[string]string{"present": "Hadir", "incomplete": "Absen belum lengkap", "unexplained": "Tanpa keterangan", "absent": "Mangkir",
	"leave": "Cuti", "permit": "Izin", "sick": "Sakit", "duty": "Tugas luar", "dayoff": "Libur jadwal", "holiday": "Libur resmi"}

// LeaveCategories are the ones a Jenis Cuti dan Izin may count as.
var LeaveCategories = []string{"leave", "permit", "sick"}

// Code is a "Kode Kehadiran".
type Code struct {
	record.Base
	Symbol        string `json:"symbol"`
	Category      string `json:"category"`
	CountsWorkday bool   `json:"countsWorkday"`
	Paid          bool   `json:"paid"`
	CutsWage      bool   `json:"cutsWage"`
	Color         string `json:"color"`
	SortOrder     int    `json:"sortOrder"`
}

type CodeInput struct {
	record.Input
	Symbol, Category              string
	CountsWorkday, Paid, CutsWage bool
	Color                         string
	SortOrder                     int
}

var symbol = regexp.MustCompile(`^[A-Z0-9]+$`)

func ParseCode(v record.Values) (CodeInput, record.Problems) {
	var p record.Problems
	in := CodeInput{Input: record.ParseInput(v, &p)}
	in.Symbol = strings.ToUpper(record.RequiredText(v, "symbol", "Simbol", 5, &p))
	if in.Symbol != "" && !p.Has("symbol") && !symbol.MatchString(in.Symbol) {
		p.Add("symbol", "Simbol berisi huruf dan angka tanpa spasi, mis. H atau CT.")
	}
	in.Category = record.Choice(v, "category", "Kategori", Categories, &p)
	in.CountsWorkday = record.Bool(v, "countsWorkday", "Dihitung hari kerja", false, &p)
	in.Paid = record.Bool(v, "paid", "Dibayar", false, &p)
	in.CutsWage = record.Bool(v, "cutsWage", "Memotong upah", false, &p)
	if in.Paid && in.CutsWage {
		p.Add("cutsWage", "Hari yang dibayar tidak memotong upah; pilih salah satu.")
	}
	in.Color = record.ChoiceOr(v, "color", "Warna", visitortype.Colors, "gray", &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func codeValues(x Code) record.Values {
	v := record.ValuesOf(x.Base)
	v["symbol"], v["category"], v["countsWorkday"], v["paid"], v["cutsWage"], v["color"], v["sortOrder"] =
		x.Symbol, x.Category, x.CountsWorkday, x.Paid, x.CutsWage, x.Color, x.SortOrder
	return v
}

func scanCode(row pgx.Row) (Code, error) {
	var x Code
	return x, x.Scan(row, &x.Symbol, &x.Category, &x.CountsWorkday, &x.Paid, &x.CutsWage, &x.Color, &x.SortOrder)
}

func NewCodes(db *database.DB) *master.Service[Code, CodeInput] {
	return &master.Service[Code, CodeInput]{
		Spec: master.Spec[Code, CodeInput]{
			Menu: "pm.attendanceCode", Table: "attendance_code", Noun: "Kode kehadiran", Import: codeImport(),
			Base: func(x *Code) *record.Base { return &x.Base }, Values: codeValues, Parse: ParseCode,
			SetCode: func(in *CodeInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *CodeInput, stored *Code, p record.Problems) (record.Problems, error) {
				self := ""
				if stored != nil {
					self = stored.ID
					if in.Category != stored.Category && !p.Has("category") && !slices.Contains(LeaveCategories, in.Category) {
						used, err := refs.UsedBy(ctx, db, "attendance_code", stored.ID)
						if err != nil {
							return p, err
						}
						if len(used) > 0 {
							p.Add("category", "Kode ini dipakai Jenis Cuti dan Izin, jadi kategorinya harus Cuti, Izin, atau Sakit.")
						}
					}
				}
				if in.Symbol != "" && !p.Has("symbol") {
					other, err := refs.Duplicate(ctx, db, "attendance_code", "symbol", in.Symbol, self, true)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("symbol", fmt.Sprintf("Simbol %s sudah dipakai %s.", in.Symbol, other))
					}
				}
				return uniqueName(ctx, db, "attendance_code", "Kode kehadiran", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Code, CodeInput]{DB: db, Table: "attendance_code",
			Cols: []string{"symbol", "category", "counts_workday", "paid", "cuts_wage", "color", "sort_order"}, Scan: scanCode,
			Input: func(in *CodeInput) *record.Input { return &in.Input },
			Args: func(in CodeInput) []any {
				return []any{in.Symbol, in.Category, in.CountsWorkday, in.Paid, in.CutsWage, in.Color, in.SortOrder}
			},
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func yn(header, key, hint, example string) master.ImportColumn {
	return master.ImportColumn{Header: header, Key: key, Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: hint, Example: example, Width: 14}
}

func codeImport() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}, {Key: "symbol", Column: "symbol"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKH001"),
			master.NameColumn("Nama Kode Kehadiran", "Hadir"),
			{Header: "Simbol", Key: "symbol", Required: true, Text: true, Hint: "Tanda pendek di rekap, paling banyak 5 huruf atau angka. Satu simbol untuk satu kode.", Example: "H", Width: 10},
			{Header: "Kategori", Key: "category", Required: true, Choices: master.Labels(Categories, CategoryLabels), Convert: master.ByLabel(CategoryLabels), Hint: "Hasil harian yang diwakili kode ini.", Example: "Hadir", Width: 20},
			yn("Dihitung Hari Kerja", "countsWorkday", "Kosong berarti Tidak.", "Ya"),
			yn("Dibayar", "paid", "Kosong berarti Tidak.", "Ya"),
			yn("Memotong Upah", "cutsWage", "Tidak boleh Ya bila Dibayar Ya. Kosong berarti Tidak.", "Tidak"),
			{Header: "Warna", Key: "color", Choices: master.Labels(visitortype.Colors, visitortype.ColorLabels), Convert: master.ByLabel(visitortype.ColorLabels), Hint: "Kosong berarti Abu-abu.", Example: "Hijau", Width: 12},
			sortColumn(),
		}, master.TailColumns()),
	}
}
