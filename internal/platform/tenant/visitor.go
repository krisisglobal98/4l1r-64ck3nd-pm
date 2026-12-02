package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// VisitorTypes are the Jenis Tamu a company starts with (it renames, changes or adds its own).
var VisitorTypes = []struct {
	Name, Origin, Color                    string
	CheckIdentity, CompanyRequired, Escort bool
	PassDays                               int
}{
	{"Tamu Umum", "external", "blue", true, false, false, 1},
	{"Vendor / Supplier", "external", "orange", true, true, false, 1},
	{"Customer / Klien", "external", "green", true, true, false, 1},
	{"Auditor", "external", "purple", true, true, true, 1},
	{"Regulator / Instansi Pemerintah", "external", "red", true, true, true, 1},
	{"Kandidat Karyawan", "external", "teal", true, false, false, 1},
	{"Konsultan", "external", "purple", true, true, false, 1},
	{"Mitra Bisnis", "external", "green", true, true, false, 1},
	{"Kurir", "external", "gray", false, true, false, 1},
	{"Kontraktor", "external", "yellow", true, true, false, 1},
	{"Karyawan Lokasi Lain", "internal", "blue", false, false, false, 1},
	{"Lainnya", "external", "gray", true, false, false, 1},
}

// VisitPurposes are the Tujuan Kunjungan a company starts with; Types names the Jenis Tamu a purpose is for (none: all).
var VisitPurposes = []struct {
	Name  string
	Types []string
}{
	{"Meeting / Diskusi", nil},
	{"Presentasi", nil},
	{"Audit / Inspeksi", []string{"Auditor", "Regulator / Instansi Pemerintah"}},
	{"Pengiriman Barang", []string{"Vendor / Supplier", "Kurir"}},
	{"Pengambilan Barang", []string{"Vendor / Supplier", "Customer / Klien", "Kurir"}},
	{"Interview", []string{"Kandidat Karyawan"}},
	{"Kunjungan Kerja", nil},
	{"Maintenance / Perbaikan", []string{"Vendor / Supplier", "Kontraktor"}},
	{"Konsultasi", nil},
	{"Lainnya", nil},
}

// seedVisitor adds the default visitor kinds and purposes to a company that has none yet.
func seedVisitor(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.visitor_type)`).Scan(&any); err != nil {
		return err
	}
	if !any {
		for _, t := range VisitorTypes {
			code, err := codes.Next(ctx, "visitor_type")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.visitor_type (code, name, origin, color, check_identity, company_required, escort_required, pass_days, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, code, t.Name, t.Origin, t.Color, t.CheckIdentity, t.CompanyRequired, t.Escort, t.PassDays, systemUser); err != nil {
				return err
			}
		}
	}
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.visit_purpose)`).Scan(&any); err != nil || any {
		return err
	}
	for _, x := range VisitPurposes {
		code, err := codes.Next(ctx, "visit_purpose")
		if err != nil {
			return err
		}
		var id string
		if err := db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.visit_purpose (code, name, created_by) VALUES ($1, $2, $3) RETURNING id`, code, x.Name, systemUser).Scan(&id); err != nil {
			return err
		}
		for i, name := range x.Types {
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.visit_purpose_type (visit_purpose_id, visitor_type_id, seq)
				SELECT $1, t.id, $3 FROM pm.visitor_type t WHERE lower(t.name) = lower($2) AND NOT t.is_deleted ON CONFLICT DO NOTHING`, id, name, i+1); err != nil {
				return err
			}
		}
	}
	return nil
}
