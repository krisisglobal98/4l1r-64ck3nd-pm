package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// AttendanceCodes are the Kode Kehadiran a company starts with: one for every result of the daily calculation, and two
// permits (paid and unpaid).
var AttendanceCodes = []struct {
	Symbol, Name, Category  string
	Workday, Paid, CutsWage bool
	Color, Description      string
}{
	{"H", "Hadir", "present", true, true, false, "green", ""},
	{"BL", "Absen Belum Lengkap", "incomplete", true, true, false, "yellow", "Hanya satu absen tercatat; menunggu koreksi."},
	{"TK", "Tanpa Keterangan", "unexplained", false, false, false, "orange", "Tidak ada absen dan tidak ada pengajuan; belum diputuskan HR."},
	{"M", "Mangkir", "absent", false, false, true, "red", "Ditetapkan HR setelah diperiksa."},
	{"C", "Cuti", "leave", false, true, false, "blue", ""},
	{"I", "Izin Dibayar", "permit", false, true, false, "teal", ""},
	{"ITB", "Izin Tidak Dibayar", "permit", false, false, true, "purple", ""},
	{"S", "Sakit", "sick", false, true, false, "purple", ""},
	{"TL", "Tugas Luar", "duty", true, true, false, "teal", "Bekerja di luar lokasi kerja."},
	{"L", "Libur Jadwal", "dayoff", false, false, false, "gray", ""},
	{"LR", "Libur Resmi", "holiday", false, true, false, "gray", ""},
}

// LeaveType is a seeded Jenis Cuti dan Izin; Symbol names its Kode Kehadiran.
type LeaveType struct {
	Name, Category, Symbol string
	QuotaKind              string
	Quota                  *float64
	QuotaUnit, DayCount    string
	HalfDay, Prorate       bool
	Gender                 string
	DocumentRule           string
	DocumentName           string
	Medical                bool
	BackdateDays           int
	LegalBasis             string
	Description            string
}

func quota(n float64) *float64 { return &n }

const review = "Isi awal; HR perlu mencocokkannya dengan Peraturan Perusahaan."

func important(name string, days float64) LeaveType {
	return LeaveType{Name: name, Category: "important", Symbol: "I", QuotaKind: "event", Quota: quota(days), QuotaUnit: "day", DayCount: "workday", Gender: "any",
		DocumentRule: "optional", DocumentName: "Bukti pendukung", BackdateDays: 7, LegalBasis: "UU 13/2003 Pasal 93", Description: review}
}

// LeaveTypes are the Jenis Cuti dan Izin a company starts with. Yearly leave is issued on 1 January, the first year by the
// months left (A6), without debt (A7) and without carrying over until HR says otherwise.
var LeaveTypes = []LeaveType{
	{Name: "Cuti Tahunan", Category: "annual", Symbol: "C", QuotaKind: "yearly", Quota: quota(12), QuotaUnit: "day", DayCount: "workday", HalfDay: true, Prorate: true,
		Gender: "any", DocumentRule: "none", LegalBasis: "UU 13/2003 Pasal 79", Description: "Terbit setiap 1 Januari; tahun pertama prorata. " + review},
	{Name: "Cuti Melahirkan", Category: "maternity", Symbol: "C", QuotaKind: "event", Quota: quota(3), QuotaUnit: "month", DayCount: "calendar", Gender: "female",
		DocumentRule: "required", DocumentName: "Surat dokter atau bidan", Medical: true, LegalBasis: "UU 4/2024 Pasal 4 dan 5",
		Description: "Bisa ditambah paling lama 3 bulan untuk kondisi khusus dengan surat dokter; HR mencatat tambahannya."},
	{Name: "Cuti Keguguran", Category: "maternity", Symbol: "C", QuotaKind: "event", Quota: quota(45), QuotaUnit: "day", DayCount: "calendar", Gender: "female",
		DocumentRule: "required", DocumentName: "Surat dokter atau bidan", Medical: true, BackdateDays: 7, LegalBasis: "UU 4/2024 Pasal 4", Description: "1,5 bulan atau sesuai surat dokter atau bidan."},
	{Name: "Cuti Mendampingi Istri Melahirkan", Category: "important", Symbol: "I", QuotaKind: "event", Quota: quota(2), QuotaUnit: "day", DayCount: "workday", Gender: "male",
		DocumentRule: "optional", DocumentName: "Bukti pendukung", BackdateDays: 7, LegalBasis: "UU 4/2024 Pasal 6", Description: "Bisa ditambah paling lama 3 hari atau sesuai kesepakatan; ubah kuotanya bila perusahaan memberi lebih."},
	{Name: "Cuti Mendampingi Istri Keguguran", Category: "important", Symbol: "I", QuotaKind: "event", Quota: quota(2), QuotaUnit: "day", DayCount: "workday", Gender: "male",
		DocumentRule: "optional", DocumentName: "Bukti pendukung", BackdateDays: 7, LegalBasis: "UU 4/2024 Pasal 6"},
	important("Pekerja Menikah", 3),
	important("Menikahkan Anak", 2),
	important("Mengkhitankan Anak", 2),
	important("Membaptiskan Anak", 2),
	important("Suami/Istri, Orang Tua/Mertua, Anak, atau Menantu Meninggal", 2),
	important("Anggota Keluarga Serumah Meninggal", 1),
	{Name: "Sakit", Category: "sick", Symbol: "S", QuotaKind: "none", QuotaUnit: "day", DayCount: "workday", Gender: "any", DocumentRule: "required", DocumentName: "Surat dokter",
		Medical: true, BackdateDays: 7, LegalBasis: "UU 13/2003 Pasal 93", Description: review},
	{Name: "Izin Tidak Dibayar", Category: "unpaid", Symbol: "ITB", QuotaKind: "none", QuotaUnit: "day", DayCount: "workday", HalfDay: true, Gender: "any", DocumentRule: "none",
		Description: "Memotong upah sesuai Kode Kehadirannya."},
}

// seedOvertime adds the Aturan Lembur a company starts with: the multipliers and limits of PP 35/2021, every minute counted
// and nobody left out (Pasal 26 to 32).
func seedOvertime(ctx context.Context, db *database.DB) error {
	code, err := (codeprefix.Postgres{DB: db}).Next(ctx, "overtime_rule")
	if err != nil {
		return err
	}
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.overtime_rule (code, name, description, workday, rest5, rest6, short, late_days, legal_basis, created_by) VALUES ($1, 'Lembur PP 35/2021', $2,
		'[{"upTo":1,"factor":1.5},{"upTo":null,"factor":2}]', '[{"upTo":8,"factor":2},{"upTo":9,"factor":3},{"upTo":null,"factor":4}]',
		'[{"upTo":7,"factor":2},{"upTo":8,"factor":3},{"upTo":null,"factor":4}]', '[{"upTo":5,"factor":2},{"upTo":6,"factor":3},{"upTo":null,"factor":4}]', 1, 'PP 35/2021 Pasal 26 sampai 32', $3)`,
		code, review, systemUser)
	return err
}

// seedAttendance adds the default Kode Kehadiran, Jenis Cuti dan Izin and Aturan Lembur, each only to a company that never
// had any (deleted ones count: what a company removed does not come back). A leave whose code is not there under its seeded
// symbol is left out. Shifts and patterns are the company's own hours and are not seeded: without a pattern a unit follows
// its Kalender Kerja.
func seedAttendance(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	empty := func(table string) (bool, error) {
		var any bool
		err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.`+table+`)`).Scan(&any)
		return !any, err
	}
	if ok, err := empty("attendance_code"); err != nil {
		return err
	} else if ok {
		for i, x := range AttendanceCodes {
			code, err := codes.Next(ctx, "attendance_code")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.attendance_code (code, name, description, symbol, category, counts_workday, paid, cuts_wage, color, sort_order, created_by)
				VALUES ($1, $2, nullif($3::text, ''), $4, $5, $6, $7, $8, $9, $10, $11)`, code, x.Name, x.Description, x.Symbol, x.Category, x.Workday, x.Paid, x.CutsWage, x.Color, (i+1)*10, systemUser); err != nil {
				return err
			}
		}
	}
	if ok, err := empty("overtime_rule"); err != nil {
		return err
	} else if ok {
		if err := seedOvertime(ctx, db); err != nil {
			return err
		}
	}
	if ok, err := empty("leave_type"); err != nil || !ok {
		return err
	}
	bySymbol := map[string]string{}
	rows, err := db.Q(ctx).Query(ctx, `SELECT symbol, code FROM pm.attendance_code WHERE is_active AND NOT is_deleted AND category IN ('leave', 'permit', 'sick')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var symbol, code string
		if err := rows.Scan(&symbol, &code); err != nil {
			return err
		}
		bySymbol[symbol] = code
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for i, x := range LeaveTypes {
		attendance, ok := bySymbol[x.Symbol]
		if !ok {
			continue
		}
		code, err := codes.Next(ctx, "leave_type")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.leave_type (code, name, description, category, attendance_code, quota_kind, quota, quota_unit, day_count, half_day,
			prorate, gender, document_rule, document_name, medical, backdate_days, legal_basis, sort_order, created_by)
			VALUES ($1, $2, nullif($3::text, ''), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, nullif($14::text, ''), $15, $16, nullif($17::text, ''), $18, $19)`,
			code, x.Name, x.Description, x.Category, attendance, x.QuotaKind, x.Quota, x.QuotaUnit, x.DayCount, x.HalfDay, x.Prorate, x.Gender, x.DocumentRule,
			x.DocumentName, x.Medical, x.BackdateDays, x.LegalBasis, (i+1)*10, systemUser); err != nil {
			return err
		}
	}
	return nil
}
