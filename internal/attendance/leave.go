package attendance

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// The choices of a Jenis Cuti dan Izin and how they read.
var (
	LeaveKinds      = []string{"annual", "long", "maternity", "important", "sick", "permit", "unpaid"}
	LeaveKindLabels = map[string]string{"annual": "Cuti tahunan", "long": "Cuti panjang", "maternity": "Melahirkan dan keguguran", "important": "Alasan penting",
		"sick": "Sakit", "permit": "Izin", "unpaid": "Tidak dibayar"}

	// QuotaKinds: yearly is a balance issued every 1 January (A6); event is a limit each time.
	QuotaKinds      = []string{"yearly", "event", "none"}
	QuotaKindLabels = map[string]string{"yearly": "Saldo per tahun", "event": "Batas per pengajuan", "none": "Tanpa batas"}

	QuotaUnits      = []string{"day", "month"}
	QuotaUnitLabels = map[string]string{"day": "Hari", "month": "Bulan"}

	DayCounts      = []string{"workday", "calendar"}
	DayCountLabels = map[string]string{"workday": "Hari kerja sesuai jadwal", "calendar": "Hari kalender"}

	Genders      = []string{"any", "male", "female"}
	GenderLabels = map[string]string{"any": "Semua", "male": "Laki-laki", "female": "Perempuan"}

	Maritals      = []string{"any", "married", "single"}
	MaritalLabels = map[string]string{"any": "Semua", "married": "Menikah", "single": "Belum menikah"}

	DocumentRules      = []string{"none", "optional", "required"}
	DocumentRuleLabels = map[string]string{"none": "Tidak perlu", "optional": "Boleh dilampirkan", "required": "Wajib"}

	// Steps of approval, always in this order (A8: the direct supervisor; the second level and HR may be added).
	Steps      = []string{"supervisor", "supervisor2", "hr"}
	StepLabels = map[string]string{"supervisor": "Atasan langsung", "supervisor2": "Atasan dari atasan", "hr": "HR"}
)

// Leave is a "Jenis Cuti dan Izin": cuti and izin are one master, told apart by the category (A5).
type Leave struct {
	record.Base
	LeaveRules
}

type LeaveRules struct {
	Category         string   `json:"category"`
	AttendanceCode   string   `json:"attendanceCode"` // the Kode Kehadiran of an approved day
	QuotaKind        string   `json:"quotaKind"`
	Quota            *float64 `json:"quota"` // in halves; nil without a limit
	QuotaUnit        string   `json:"quotaUnit"`
	DayCount         string   `json:"dayCount"`
	HalfDay          bool     `json:"halfDay"`
	Prorate          bool     `json:"prorate"`     // the first year by the months left
	CarryMax         float64  `json:"carryMax"`    // days taken into the next year
	CarryMonths      *int     `json:"carryMonths"` // nil: usable all year
	DebtMax          float64  `json:"debtMax"`     // 0: no debt (A7)
	MinServiceMonths int      `json:"minServiceMonths"`
	MaxTimes         *int     `json:"maxTimes"` // in the whole employment; nil: no limit
	Gender           string   `json:"gender"`
	Marital          string   `json:"marital"`
	DocumentRule     string   `json:"documentRule"`
	DocumentName     *string  `json:"documentName"`
	// DocumentAfterDays: required only for more than so many days.
	DocumentAfterDays int `json:"documentAfterDays"`
	// Medical: the document is opened only with the explicit menu attendance.medical.
	Medical       bool     `json:"medical"`
	NoticeDays    int      `json:"noticeDays"`
	BackdateDays  int      `json:"backdateDays"`
	ApprovalSteps []string `json:"approvalSteps"`
	// SelfRequest: the employee asks in Employee Self Service; otherwise only HR records it.
	SelfRequest bool    `json:"selfRequest"`
	LegalBasis  *string `json:"legalBasis"`
	SortOrder   int     `json:"sortOrder"`
}

type LeaveInput struct {
	record.Input
	LeaveRules
}

// days reads a number of days in halves; blank is nil.
func days(v record.Values, key, label string, min, max float64, required bool, p *record.Problems) *float64 {
	n := record.Decimal(v, key, label, min, max, 1, required, p)
	if n != nil && math.Mod(*n*2, 1) != 0 {
		p.Add(key, label+" dalam kelipatan setengah hari, mis. 12 atau 1.5.")
		return nil
	}
	return n
}

func zero(n *float64) float64 {
	if n == nil {
		return 0
	}
	return *n
}

func optional(v record.Values, key, label string, hi int, p *record.Problems) *int {
	if n := intOr(v, key, label, 0, 1, hi, p); n > 0 {
		return &n
	}
	return nil
}

func ParseLeave(v record.Values) (LeaveInput, record.Problems) {
	var p record.Problems
	in := LeaveInput{Input: record.ParseInput(v, &p)}
	in.Category = record.Choice(v, "category", "Kategori", LeaveKinds, &p)
	in.AttendanceCode = record.RequiredText(v, "attendanceCode", "Kode kehadiran", record.MaxCode, &p)

	in.QuotaKind = record.ChoiceOr(v, "quotaKind", "Jenis kuota", QuotaKinds, "none", &p)
	in.QuotaUnit = record.ChoiceOr(v, "quotaUnit", "Satuan kuota", QuotaUnits, "day", &p)
	in.DayCount = record.ChoiceOr(v, "dayCount", "Hari yang dihitung", DayCounts, "workday", &p)
	in.HalfDay = record.Bool(v, "halfDay", "Boleh setengah hari", false, &p)
	in.Quota = days(v, "quota", "Kuota", 0.5, 366, in.QuotaKind == "yearly" || in.QuotaKind == "event", &p)
	if in.QuotaKind == "none" && in.Quota != nil {
		p.Add("quota", "Kosongkan kuota untuk jenis tanpa batas.")
	}
	if !p.Has("quotaKind") && !p.Has("quotaUnit") && !p.Has("dayCount") && in.QuotaUnit == "month" {
		switch {
		case in.QuotaKind != "event" || in.DayCount != "calendar":
			p.Add("quotaUnit", "Satuan bulan hanya untuk batas per pengajuan yang dihitung dengan hari kalender.")
		case in.Quota != nil && (math.Mod(*in.Quota, 1) != 0 || *in.Quota > 12):
			p.Add("quota", "Kuota dalam bulan: 1 sampai 12, bilangan bulat.")
		}
	}
	if in.HalfDay && in.DayCount == "calendar" {
		p.Add("halfDay", "Setengah hari hanya untuk jenis yang dihitung dengan hari kerja.")
	}

	in.Prorate = record.Bool(v, "prorate", "Prorata di tahun pertama", false, &p)
	in.CarryMax = zero(days(v, "carryMax", "Sisa yang dibawa (hari)", 0, 366, false, &p))
	in.CarryMonths = optional(v, "carryMonths", "Masa berlaku sisa (bulan)", 12, &p)
	in.DebtMax = zero(days(v, "debtMax", "Batas utang cuti (hari)", 0, 366, false, &p))
	if in.QuotaKind != "yearly" && !p.Has("quotaKind") {
		for _, f := range []struct {
			key string
			set bool
		}{{"prorate", in.Prorate}, {"carryMax", in.CarryMax > 0}, {"debtMax", in.DebtMax > 0}} {
			if f.set {
				p.Add(f.key, "Hanya untuk jenis dengan saldo per tahun.")
			}
		}
	}
	if in.CarryMonths != nil && in.CarryMax == 0 && !p.Has("carryMax") {
		p.Add("carryMonths", "Isi sisa yang dibawa, atau kosongkan masa berlakunya.")
	}
	if !p.Has("quota") && !p.Has("carryMax") && in.Quota != nil && in.CarryMax > *in.Quota {
		p.Add("carryMax", "Sisa yang dibawa tidak boleh melebihi kuota setahun.")
	}
	if !p.Has("quota") && !p.Has("debtMax") && in.Quota != nil && in.DebtMax > *in.Quota {
		p.Add("debtMax", "Utang cuti tidak boleh melebihi kuota setahun.")
	}

	in.MinServiceMonths = intOr(v, "minServiceMonths", "Masa kerja minimal (bulan)", 0, 0, 600, &p)
	in.MaxTimes = optional(v, "maxTimes", "Paling banyak dipakai (kali)", 99, &p)
	in.Gender = record.ChoiceOr(v, "gender", "Jenis kelamin", Genders, "any", &p)
	in.Marital = record.ChoiceOr(v, "marital", "Status perkawinan", Maritals, "any", &p)

	in.DocumentRule = record.ChoiceOr(v, "documentRule", "Dokumen", DocumentRules, "none", &p)
	in.DocumentName = record.OptionalText(v, "documentName", "Nama dokumen", 100, &p)
	in.DocumentAfterDays = intOr(v, "documentAfterDays", "Wajib bila lebih dari (hari)", 0, 0, 366, &p)
	in.Medical = record.Bool(v, "medical", "Dokumen medis", false, &p)
	if !p.Has("documentRule") {
		if in.DocumentRule == "none" && in.DocumentName != nil {
			p.Add("documentName", "Kosongkan nama dokumen bila dokumen tidak perlu.")
		}
		if in.DocumentRule == "none" && in.Medical {
			p.Add("medical", "Dokumen medis hanya untuk jenis yang memakai dokumen.")
		}
		if in.DocumentRule != "required" && in.DocumentAfterDays > 0 {
			p.Add("documentAfterDays", "Hanya untuk dokumen yang wajib.")
		}
	}

	in.NoticeDays = intOr(v, "noticeDays", "Diajukan paling lambat (hari sebelumnya)", 0, 0, 366, &p)
	in.BackdateDays = intOr(v, "backdateDays", "Boleh diajukan sesudahnya (hari)", 0, 0, 366, &p)
	if in.NoticeDays > 0 && in.BackdateDays > 0 {
		p.Add("backdateDays", "Jenis yang harus diajukan sebelumnya tidak bisa diajukan sesudahnya; isi salah satu.")
	}
	in.SelfRequest = record.Bool(v, "selfRequest", "Diajukan karyawan", true, &p)
	in.ApprovalSteps = steps(record.Codes(v, "approvalSteps", "Persetujuan", &p), &p)
	in.LegalBasis = record.OptionalText(v, "legalBasis", "Dasar aturan", 200, &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

// steps puts the approval steps in their order; none chosen is the direct supervisor.
func steps(chosen []string, p *record.Problems) []string {
	if len(chosen) == 0 {
		return []string{"supervisor"}
	}
	has := map[string]bool{}
	for _, s := range chosen {
		s = strings.ToLower(s)
		if !slices.Contains(Steps, s) {
			p.Add("approvalSteps", "Persetujuan: atasan langsung, atasan dari atasan, atau HR.")
			return chosen
		}
		has[s] = true
	}
	if has["supervisor2"] && !has["supervisor"] {
		p.Add("approvalSteps", "Atasan dari atasan menyusul atasan langsung; pilih keduanya.")
	}
	out := []string{}
	for _, s := range Steps {
		if has[s] {
			out = append(out, s)
		}
	}
	return out
}

func leaveValues(x Leave) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["attendanceCode"] = x.Category, x.AttendanceCode
	v["quotaKind"], v["quota"], v["quotaUnit"], v["dayCount"], v["halfDay"] = x.QuotaKind, record.Opt(x.Quota), x.QuotaUnit, x.DayCount, x.HalfDay
	v["prorate"], v["carryMax"], v["carryMonths"], v["debtMax"] = x.Prorate, x.CarryMax, record.Opt(x.CarryMonths), x.DebtMax
	v["minServiceMonths"], v["maxTimes"], v["gender"], v["marital"] = x.MinServiceMonths, record.Opt(x.MaxTimes), x.Gender, x.Marital
	v["documentRule"], v["documentName"], v["documentAfterDays"], v["medical"] = x.DocumentRule, record.Opt(x.DocumentName), x.DocumentAfterDays, x.Medical
	v["noticeDays"], v["backdateDays"], v["approvalSteps"], v["selfRequest"] = x.NoticeDays, x.BackdateDays, x.ApprovalSteps, x.SelfRequest
	v["legalBasis"], v["sortOrder"] = record.Opt(x.LegalBasis), x.SortOrder
	return v
}

var leaveCols = []string{"category", "attendance_code", "quota_kind", "quota::float8", "quota_unit", "day_count", "half_day", "prorate", "carry_max::float8",
	"carry_months", "debt_max::float8", "min_service_months", "max_times", "gender", "marital", "document_rule", "document_name", "document_after_days",
	"medical", "notice_days", "backdate_days", "approval_steps", "self_request", "legal_basis", "sort_order"}

func (x *LeaveRules) targets() []any {
	return []any{&x.Category, &x.AttendanceCode, &x.QuotaKind, &x.Quota, &x.QuotaUnit, &x.DayCount, &x.HalfDay, &x.Prorate, &x.CarryMax,
		&x.CarryMonths, &x.DebtMax, &x.MinServiceMonths, &x.MaxTimes, &x.Gender, &x.Marital, &x.DocumentRule, &x.DocumentName, &x.DocumentAfterDays,
		&x.Medical, &x.NoticeDays, &x.BackdateDays, &x.ApprovalSteps, &x.SelfRequest, &x.LegalBasis, &x.SortOrder}
}

func scanLeave(row pgx.Row) (Leave, error) {
	var x Leave
	return x, x.Scan(row, x.targets()...)
}

func NewLeaves(db *database.DB) *master.Service[Leave, LeaveInput] {
	return &master.Service[Leave, LeaveInput]{
		Spec: master.Spec[Leave, LeaveInput]{
			Menu: "pm.leaveType", Table: "leave_type", Noun: "Jenis cuti", Import: leaveImport(db),
			Base: func(x *Leave) *record.Base { return &x.Base }, Values: leaveValues, Parse: ParseLeave,
			SetCode: func(in *LeaveInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *LeaveInput, stored *Leave, p record.Problems) (record.Problems, error) {
				self := ""
				var kept []string
				if stored != nil {
					self, kept = stored.ID, []string{stored.AttendanceCode}
				}
				if err := checkCode(ctx, db, in, kept, &p); err != nil {
					return p, err
				}
				return uniqueName(ctx, db, "leave_type", "Jenis cuti", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Leave, LeaveInput]{DB: db, Table: "leave_type", Cols: leaveCols, Scan: scanLeave,
			Input: func(in *LeaveInput) *record.Input { return &in.Input },
			Args: func(in LeaveInput) []any {
				return []any{in.Category, in.AttendanceCode, in.QuotaKind, in.Quota, in.QuotaUnit, in.DayCount, in.HalfDay, in.Prorate, in.CarryMax,
					in.CarryMonths, in.DebtMax, in.MinServiceMonths, in.MaxTimes, in.Gender, in.Marital, in.DocumentRule, in.DocumentName, in.DocumentAfterDays,
					in.Medical, in.NoticeDays, in.BackdateDays, in.ApprovalSteps, in.SelfRequest, in.LegalBasis, in.SortOrder}
			},
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// checkCode resolves the Kode Kehadiran: a live one that stands for a leave, a permit or sickness.
func checkCode(ctx context.Context, db *database.DB, in *LeaveInput, kept []string, p *record.Problems) error {
	if in.AttendanceCode == "" || p.Has("attendanceCode") {
		return nil
	}
	codes, err := refs.PickCodes(ctx, db, "attendance_code", "attendanceCode", "Kode kehadiran", []string{in.AttendanceCode}, kept, p)
	if err != nil || p.Has("attendanceCode") {
		return err
	}
	in.AttendanceCode = codes[0]
	var category string
	if err := db.Q(ctx).QueryRow(ctx, `SELECT category FROM pm.attendance_code WHERE code = $1 AND NOT is_deleted`, in.AttendanceCode).Scan(&category); err != nil {
		return err
	}
	if !slices.Contains(LeaveCategories, category) {
		p.Add("attendanceCode", "Pilih kode kehadiran berkategori Cuti, Izin, atau Sakit.")
	}
	return nil
}

func leaveImport(db *database.DB) *master.Import {
	choice := func(header, key, hint, example string, codes []string, labels map[string]string, required bool) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Required: required, Choices: master.Labels(codes, labels), Convert: master.ByLabel(labels), Hint: hint, Example: example, Width: 22}
	}
	number := func(header, key, hint, example string, convert func(context.Context, string) (any, string, error)) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Convert: convert, Hint: hint, Example: example, Width: 16}
	}
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJC001"),
			master.NameColumn("Nama Jenis Cuti atau Izin", "Cuti Tahunan"),
			choice("Kategori", "category", "Pengelompokan di laporan.", "Cuti tahunan", LeaveKinds, LeaveKindLabels, true),
			{Header: "Kode Kehadiran", Key: "attendanceCode", Required: true, Convert: master.Lookup(db, "attendance_code", "Kode kehadiran", "code", "symbol", "name"), Hint: "Kode, simbol, atau nama Kode Kehadiran berkategori Cuti, Izin, atau Sakit.", Example: "C", Width: 18},
			choice("Jenis Kuota", "quotaKind", "Kosong berarti Tanpa batas.", "Saldo per tahun", QuotaKinds, QuotaKindLabels, false),
			number("Kuota", "quota", "Wajib kecuali Tanpa batas. Kelipatan 0.5.", "12", master.Number),
			choice("Satuan Kuota", "quotaUnit", "Bulan hanya untuk batas per pengajuan dengan hari kalender. Kosong berarti Hari.", "Hari", QuotaUnits, QuotaUnitLabels, false),
			choice("Hari yang Dihitung", "dayCount", "Kosong berarti Hari kerja sesuai jadwal.", "Hari kerja sesuai jadwal", DayCounts, DayCountLabels, false),
			yn("Boleh Setengah Hari", "halfDay", "Kosong berarti Tidak.", "Ya"),
			yn("Prorata Tahun Pertama", "prorate", "Hanya saldo per tahun. Kosong berarti Tidak.", "Ya"),
			number("Sisa yang Dibawa (hari)", "carryMax", "Hanya saldo per tahun. Kosong berarti 0.", "0", master.Number),
			number("Masa Berlaku Sisa (bulan)", "carryMonths", "1 sampai 12. Kosong: berlaku sepanjang tahun berikutnya.", "", master.Integer),
			number("Batas Utang Cuti (hari)", "debtMax", "Hanya saldo per tahun. 0 atau kosong: tidak boleh utang.", "0", master.Number),
			number("Masa Kerja Minimal (bulan)", "minServiceMonths", "Kosong berarti 0.", "0", master.Integer),
			number("Paling Banyak Dipakai (kali)", "maxTimes", "Selama bekerja. Kosong: tanpa batas.", "", master.Integer),
			choice("Jenis Kelamin", "gender", "Kosong berarti Semua.", "Semua", Genders, GenderLabels, false),
			choice("Status Perkawinan", "marital", "Kosong berarti Semua.", "Semua", Maritals, MaritalLabels, false),
			choice("Dokumen", "documentRule", "Kosong berarti Tidak perlu.", "Tidak perlu", DocumentRules, DocumentRuleLabels, false),
			{Header: "Nama Dokumen", Key: "documentName", Hint: "Mis. Surat dokter.", Width: 22},
			number("Wajib Bila Lebih dari (hari)", "documentAfterDays", "Hanya untuk dokumen wajib. Kosong: selalu wajib.", "", master.Integer),
			yn("Dokumen Medis", "medical", "Ya: hanya dibuka pemegang hak Lampiran Medis.", "Tidak"),
			number("Diajukan Paling Lambat (hari sebelumnya)", "noticeDays", "Kosong berarti 0.", "0", master.Integer),
			number("Boleh Diajukan Sesudahnya (hari)", "backdateDays", "Kosong: harus diajukan sebelum harinya lewat.", "0", master.Integer),
			{Header: "Persetujuan", Key: "approvalSteps", Convert: master.Multi(StepLabels), Hint: "Pisahkan dengan koma: Atasan langsung, Atasan dari atasan, HR. Kosong berarti Atasan langsung.", Example: "Atasan langsung", Width: 26},
			yn("Diajukan Karyawan", "selfRequest", "Tidak: hanya dicatat HR. Kosong berarti Ya.", "Ya"),
			{Header: "Dasar Aturan", Key: "legalBasis", Hint: "Pasal undang-undang atau Peraturan Perusahaan.", Width: 28},
			sortColumn(),
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			rows, err := master.ListRows(ctx, db, `SELECT code, symbol, name FROM pm.attendance_code WHERE category IN ('leave', 'permit', 'sick')
				AND is_active AND NOT is_deleted ORDER BY `+byOrder(""), 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Kode Kehadiran", Header: []string{"Kode", "Simbol", "Nama"}, Rows: rows}}, nil
		},
	}
}
