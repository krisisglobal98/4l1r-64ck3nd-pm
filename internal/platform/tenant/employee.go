package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// ChangeReasons are the Alasan Perubahan a company starts with (it renames, changes or adds its own). Voluntary is for
// exit reasons only.
var ChangeReasons = []struct {
	Event, Name      string
	Voluntary        *bool
	RequiresDocument bool
}{
	{"assignment", "Mutasi", nil, true},
	{"assignment", "Rotasi", nil, true},
	{"assignment", "Promosi", nil, true},
	{"assignment", "Demosi", nil, true},
	{"assignment", "Penugasan Sementara", nil, true},
	{"assignment", "Reorganisasi", nil, false},
	{"status", "Pengangkatan Karyawan Tetap", nil, true},
	{"status", "Perpanjangan Kontrak", nil, true},
	{"status", "Akhir Masa Percobaan", nil, false},
	{"exit", "Mengundurkan Diri", flag(true), true},
	{"exit", "Akhir Kontrak", flag(false), false},
	{"exit", "Pemutusan Hubungan Kerja", flag(false), true},
	{"exit", "Pensiun", flag(false), true},
	{"exit", "Meninggal Dunia", flag(false), true},
	{"correction", "Salah Input", nil, false},
}

func flag(b bool) *bool { return &b }

// EmployeeDocumentTypes are the Jenis Dokumen Karyawan a company starts with (concept §8). The perjanjian kerja has no expiry
// of its own: the contract's end is the employment's.
var EmployeeDocumentTypes = []struct {
	Name, Category                                            string
	Sensitive, Required, Number, Expiry, Multiple, SelfUpload bool
}{
	{"KTP", "identity", true, true, true, false, false, true},
	{"Kartu Keluarga", "identity", true, false, true, false, false, true},
	{"Perjanjian Kerja / SK Pengangkatan", "employment", false, true, true, false, true, false},
	{"SK Mutasi / Promosi", "decree", false, false, true, false, true, false},
	{"Ijazah Terakhir", "education", false, false, true, false, false, true},
	{"Sertifikat Kompetensi", "license", false, false, true, true, true, true},
	{"SIM", "license", false, false, true, true, true, true},
	{"NPWP", "finance", true, false, true, false, false, true},
	{"Kartu BPJS Kesehatan", "finance", true, false, true, false, false, true},
	{"Kartu BPJS Ketenagakerjaan", "finance", true, false, true, false, false, true},
	{"Buku Rekening", "finance", true, false, true, false, false, true},
	{"Surat Pengunduran Diri", "exit", false, false, false, false, false, false},
	{"Surat Keterangan Kerja", "exit", false, false, true, false, false, false},
}

// seedEmployee adds the default change reasons and document types to a company that has none yet.
func seedEmployee(ctx context.Context, db *database.DB) error {
	if err := seedChangeReasons(ctx, db); err != nil {
		return err
	}
	return seedDocumentTypes(ctx, db)
}

func seedChangeReasons(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.change_reason)`).Scan(&any); err != nil || any {
		return err
	}
	codes := codeprefix.Postgres{DB: db}
	for _, r := range ChangeReasons {
		code, err := codes.Next(ctx, "change_reason")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.change_reason (code, name, event, voluntary, requires_document, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, code, r.Name, r.Event, r.Voluntary, r.RequiresDocument, systemUser); err != nil {
			return err
		}
	}
	return nil
}

// seedDocumentTypes adds the default Jenis Dokumen Karyawan to a company that has none yet.
func seedDocumentTypes(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.employee_document_type)`).Scan(&any); err != nil || any {
		return err
	}
	codes := codeprefix.Postgres{DB: db}
	for _, d := range EmployeeDocumentTypes {
		code, err := codes.Next(ctx, "employee_document_type")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.employee_document_type (code, name, category, sensitive, required, number_required, has_expiry,
			multiple, self_upload, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, code, d.Name, d.Category, d.Sensitive, d.Required,
			d.Number, d.Expiry, d.Multiple, d.SelfUpload, systemUser); err != nil {
			return err
		}
	}
	return nil
}
