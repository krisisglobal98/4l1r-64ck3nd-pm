// Package tenant prepares a company (tenant) on its first request: the built-in organisation levels, the code prefixes
// of every master, and the standard reference data (currencies, countries). Everything else a tenant fills itself.
package tenant

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

const systemUser = "00000000-0000-7000-8000-000000000000"

// Levels are the built-in levels of every tenant (renamed per tenant, never deleted).
var Levels = []struct {
	Code, Name, Description string
	Rank                    int
}{
	{"group", "Group", "", 1}, {"region", "Region", "", 2}, {"wilayah", "Wilayah", "", 3}, {"company", "Perusahaan", "", 4},
	{"unit", "Unit Operasional", "", 5},
	{"org1", "Organisasi Level 1", "Di bawah Unit Operasional. Beri nama sesuai perusahaan, mis. Rayon.", 6},
	{"org2", "Organisasi Level 2", "Di bawah Organisasi Level 1. Mis. Afdeling.", 7},
	{"org3", "Organisasi Level 3", "Di bawah Organisasi Level 2. Mis. Blok.", 8},
}

// Prefixes are the generated-code prefixes of every master table.
var Prefixes = []struct {
	Table, Name, Prefix string
	Digits              int
}{
	{"org_level", "Level Organisasi", "ML", 3}, {"unit_type", "Jenis Unit Operasional", "MJU", 3}, {"org_unit", "Unit Organisasi", "MUO", 3},
	{"grade", "Grade Jabatan", "MGR", 3}, {"jabatan", "Jabatan", "MJB", 3}, {"position", "Posisi", "MPS", 3},
	{"approval_rule", "Aturan Approval", "MAR", 3}, {"delegation", "Delegasi", "MDL", 3}, {"custom_flow", "Approval Custom", "MAC", 3},
	{"employment_status", "Jenis Hubungan Kerja", "MSK", 3}, {"education_level", "Jenjang Pendidikan", "MJP", 3},
	{"work_shift", "Shift Kerja", "MSF", 3}, {"bank", "Bank", "MBK", 3}, {"employee", "Karyawan", "MKY", 4},
	{"city", "Kota", "MKT", 3},
	{"payment_term", "Syarat Pembayaran", "MTP", 3}, {"tax_type", "Jenis Pajak", "MPJ", 3},
	{"business_partner", "Mitra Bisnis", "MMB", 4}, {"sales_person", "Tenaga Penjualan", "MTJ", 3},
	{"location", "Pelabuhan & Lokasi", "MLK", 3}, {"container_type", "Jenis Kontainer", "MKN", 3},
	{"packaging", "Kemasan", "MKM", 3}, {"uom", "Satuan", "MST", 3}, {"commodity", "Komoditas", "MKD", 3},
	{"exchange_rate", "Kurs", "MKR", 6}, {"charge_code", "Kode Biaya", "MKB", 3}, {"company_bank_account", "Rekening Bank Perusahaan", "MRP", 3},
	{"document_type", "Jenis Dokumen", "MJD", 3}, {"service_type", "Moda & Layanan", "MML", 3},
	{"doc_numbering", "Format Penomoran Dokumen", "MPN", 3}, {"company_profile", "Profil Perusahaan", "MPF", 3},
	{"system_parameter", "System Parameter", "MSP", 3}, {"account", "Bagan Akun (COA)", "MCA", 4},
	{"building", "Gedung & Kantor", "MGD", 3}, {"room_amenity", "Fasilitas Ruang", "MFR", 3}, {"meeting_room", "Ruang Rapat", "MRR", 3},
	{"holiday", "Hari Libur", "MHL", 4}, {"work_calendar", "Kalender Kerja", "MKK", 3}, {"agenda_type", "Jenis Agenda", "MJA", 3},
	{"calendar_group", "Grup Kalender", "MGK", 3},
	{"retention_schedule", "Jadwal Retensi", "MJR", 3}, {"security_level", "Tingkat Kerahasiaan", "MTK", 3},
	{"protection_category", "Kategori Perlindungan", "MKP", 3}, {"archive_class", "Klasifikasi Arsip", "MKA", 4},
	{"archive_source", "Sumber Arsip", "MSA", 3}, {"archive_source_map", "Peta Klasifikasi Sumber", "MPA", 4},
	{"visitor_type", "Jenis Tamu", "MJT", 3}, {"visit_purpose", "Tujuan Kunjungan", "MTU", 3},
	{"reception_post", "Pos Penerimaan", "MPT", 3}, {"unit_receiver", "Penerima Tamu Unit", "MPU", 3},
	{"phone_system", "Sistem Telepon", "MTL", 3}, {"phone_extension", "Nomor Ekstensi", "MNE", 4}, {"service_contact", "Kontak Layanan", "MKL", 3},
	{"directory_exception", "Pengecualian Direktori", "MPD", 3}, {"unit_alias", "Alias Unit", "MAU", 3},
	{"work_location", "Lokasi Kerja", "MLP", 3}, {"change_reason", "Alasan Perubahan", "MAL", 3},
	{"employee_document_type", "Jenis Dokumen Karyawan", "MDK", 3},
	// Accounting foundation (Template COA and its accounts are global; their counters live in the platform tenant).
	{"coa_template", "Template COA", "MTC", 3}, {"coa_template_account", "Akun Template COA", "MTA", 5},
	{"legal_entity", "Badan Hukum", "MBH", 3}, {"tax_registration", "Tempat Kegiatan Usaha", "MKU", 3},
	{"dimension", "Dimensi", "MDM", 3}, {"dimension_value", "Nilai Dimensi", "MND", 5}, {"account_determination", "Penentuan Akun", "MPK", 4},
	{"bank_statement_profile", "Profil Mutasi Bank", "MPB", 3},
	{"employee_service_type", "Jenis Layanan Karyawan", "MLY", 3}, {"employee_service_team", "Tim Layanan Karyawan", "MTY", 3},
	{"ticket_category", "Kategori Tiket", "MKI", 3}, {"ticket_priority", "Prioritas & SLA", "MSL", 3},
	{"ticket_team", "Tim Penanganan", "MTH", 3}, {"ticket_resolution", "Kode Penyelesaian", "MRS", 3},
	{"project_type", "Jenis Proyek", "MJY", 3}, {"project_status", "Status Tugas", "MSG", 3}, {"project_template", "Template Proyek", "MTR", 3},
	{"work_pattern", "Pola Jadwal", "MJW", 3}, {"attendance_code", "Kode Kehadiran", "MKH", 3}, {"leave_type", "Jenis Cuti dan Izin", "MJC", 3},
	{"overtime_rule", "Aturan Lembur", "MLB", 3}, {"attendance_location", "Lokasi Absen", "MLN", 3},
}

// Provisioner prepares each tenant once per process.
type Provisioner struct {
	DB   *database.DB
	done sync.Map
}

// Ensure prepares the tenant of ctx's connection when it has no levels yet (idempotent, one at a time).
func (p *Provisioner) Ensure(ctx context.Context, tid string) error {
	if _, ok := p.done.Load(tid); ok {
		return nil
	}
	err := p.DB.InTx(ctx, func(ctx context.Context) error {
		if _, err := p.DB.Q(ctx).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('pm.tenant.' || $1::text))`, tid); err != nil {
			return err
		}
		for _, l := range Levels {
			if _, err := p.DB.Q(ctx).Exec(ctx, `INSERT INTO pm.org_level (code, name, description, rank, created_by)
				SELECT $1::text, $2::text, nullif($3::text, ''), $4::int, $5::uuid WHERE NOT EXISTS (SELECT 1 FROM pm.org_level WHERE lower(code) = $1::text)`, l.Code, l.Name, l.Description, l.Rank, systemUser); err != nil {
				return err
			}
		}
		for _, x := range Prefixes {
			if _, err := p.DB.Q(ctx).Exec(ctx, `INSERT INTO pm.code_prefix (code, name, prefix, digits, created_by)
				SELECT $1::text, $2::text, $3::text, $4::int, $5::uuid WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix WHERE lower(code) = $1::text)`, x.Table, x.Name, x.Prefix, x.Digits, systemUser); err != nil {
				return err
			}
		}
		if err := seedGlobal(ctx, p.DB); err != nil {
			return err
		}
		if err := seedLogistics(ctx, p.DB); err != nil {
			return err
		}
		if err := seedDocuments(ctx, p.DB); err != nil {
			return err
		}
		if err := seedCalendar(ctx, p.DB); err != nil {
			return err
		}
		if err := seedArchive(ctx, p.DB); err != nil {
			return err
		}
		if err := seedVisitor(ctx, p.DB); err != nil {
			return err
		}
		if err := seedAccounting(ctx, p.DB); err != nil {
			return err
		}
		if err := seedPhone(ctx, p.DB); err != nil {
			return err
		}
		if err := seedEmployee(ctx, p.DB); err != nil {
			return err
		}
		if err := seedTicketSupport(ctx, p.DB); err != nil {
			return err
		}
		if err := seedProject(ctx, p.DB); err != nil {
			return err
		}
		if err := seedAttendance(ctx, p.DB); err != nil {
			return err
		}
		return seedNumbering(ctx, p.DB)
	})
	if err == nil {
		p.done.Store(tid, true)
	}
	return err
}

// Middleware prepares the caller's tenant before the request (after the tenant connection is set).
func (p *Provisioner) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tid := access.TenantOf(r); tid != "" {
			if err := p.Ensure(r.Context(), tid); err != nil {
				slog.Error("tenant not prepared", "tenant", tid, "err", err)
				httpx.WriteError(w, r, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
