package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// SecurityLevels are the Tingkat Kerahasiaan a company starts with (it renames or changes them): the more closed, the
// fewer copies leave the archive and the more of them carry the reader's name.
var SecurityLevels = []struct {
	Name, Description          string
	Rank                       int
	Download, Print, Watermark bool
}{
	{"Biasa", "Terbuka bagi yang berhak mengakses unit pemiliknya.", 1, true, true, false},
	{"Terbatas", "Hanya pihak yang berkepentingan; salinan memuat nama pembaca.", 2, true, true, true},
	{"Rahasia", "Hanya dibaca di aplikasi (pratinjau); unduh dan cetak dengan izin khusus.", 3, false, false, true},
	{"Sangat Rahasia", "Daftar orang yang disebut eksplisit; setiap akses dilaporkan ke pemilik.", 4, false, false, true},
}

// ProtectionCategories are the Kategori Perlindungan a company starts with, without holder roles: until the company
// names its HR, finance and legal roles, only Admin opens them.
var ProtectionCategories = []struct{ Name, Description string }{
	{"Personalia", "Berkas karyawan: kontrak kerja, SK, dokumen pribadi. Isi peran pemegang, mis. kode peran HRD."},
	{"Keuangan", "Bukti pembukuan, laporan keuangan, dan dokumen pajak. Isi peran pemegang, mis. kode peran Keuangan."},
	{"Legal", "Kontrak, perjanjian, akta, perizinan, dan perkara. Isi peran pemegang, mis. kode peran Legal."},
}

// seedArchive adds the default security levels and protection categories to a company that has none yet.
func seedArchive(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.security_level)`).Scan(&any); err != nil {
		return err
	}
	if !any {
		for _, l := range SecurityLevels {
			code, err := codes.Next(ctx, "security_level")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.security_level (code, name, description, rank, allow_download, allow_print, watermark, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, code, l.Name, l.Description, l.Rank, l.Download, l.Print, l.Watermark, systemUser); err != nil {
				return err
			}
		}
	}
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.protection_category)`).Scan(&any); err != nil || any {
		return err
	}
	for _, c := range ProtectionCategories {
		code, err := codes.Next(ctx, "protection_category")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.protection_category (code, name, description, created_by) VALUES ($1, $2, $3, $4)`,
			code, c.Name, c.Description, systemUser); err != nil {
			return err
		}
	}
	return nil
}
