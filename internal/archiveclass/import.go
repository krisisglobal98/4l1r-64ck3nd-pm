package archiveclass

import (
	"context"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Klasifikasi Arsip, identified by the classification code. A parent goes above
// the classes under it in the file, so a later row can name an earlier one; relations are named as people know
// them (the parent's classification code, the schedule's, level's and category's names or codes).
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "classCode", Column: "class_code"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKA0001"),
			{Header: "Kode Klasifikasi", Key: "classCode", Text: true, Required: true, Hint: "Kode yang dipakai di label berkas: huruf, angka, titik, garis miring, atau tanda hubung. Tidak boleh sama dengan klasifikasi lain.", Example: "KU.03.01", Width: 14},
			master.NameColumn("Nama Klasifikasi", "Pajak Penghasilan"),
			{Header: "Kode Klasifikasi Induk", Key: "parentCode", Text: true, Convert: master.Lookup(db, "archive_class", "Induk klasifikasi", "class_code", "code"), Hint: "Kosong untuk klasifikasi teratas. Induk harus ada lebih dulu (di master atau baris di atasnya).", Example: "KU.03", Width: 16},
			{Header: "Jadwal Retensi", Key: "retentionCode", Convert: master.Lookup(db, "retention_schedule", "Jadwal retensi", "name", "code"), Hint: "Nama atau kode jadwal retensi (sheet Jadwal Retensi). Wajib untuk klasifikasi teratas; kosong berarti mengikuti induk.", Example: "Bukti pembukuan dan perpajakan", Width: 26},
			{Header: "Tingkat Kerahasiaan", Key: "securityLevelCode", Convert: master.Lookup(db, "security_level", "Tingkat kerahasiaan", "name", "code"), Hint: "Kosong berarti mengikuti induk.", Example: "Terbatas", Width: 16},
			{Header: "Kategori Perlindungan", Key: "protectionCode", Convert: master.Lookup(db, "protection_category", "Kategori perlindungan", "name", "code"), Hint: "Personalia, Keuangan, Legal, … Kosong berarti mengikuti induk (atau tidak ada).", Example: "Keuangan", Width: 18},
			{Header: "Format Nomor Arsip", Key: "numberingDocType", Hint: "Jenis dokumen di Format Penomoran Dokumen. Kosong berarti mengikuti induk; di tingkat teratas ARS.", Example: "", Width: 14},
			{Header: "Arsip Vital", Key: "vital", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: arsip klasifikasi ini ditandai arsip vital (tak tergantikan). Kosong berarti Tidak.", Example: "Tidak", Width: 10},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			cls, err := master.ListRows(ctx, db, `SELECT class_code, name FROM pm.archive_class WHERE is_active AND NOT is_deleted ORDER BY class_code`, 2)
			if err != nil {
				return nil, err
			}
			rs, err := master.ListRows(ctx, db, `SELECT name, code FROM pm.retention_schedule WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			sl, err := master.ListRows(ctx, db, `SELECT name, code FROM pm.security_level WHERE is_active AND NOT is_deleted ORDER BY rank`, 2)
			if err != nil {
				return nil, err
			}
			pc, err := master.ListRows(ctx, db, `SELECT name, code FROM pm.protection_category WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{
				{Sheet: "Klasifikasi", Header: []string{"Kode Klasifikasi", "Nama"}, Rows: cls},
				{Sheet: "Jadwal Retensi", Header: []string{"Nama", "Kode"}, Rows: rs},
				{Sheet: "Tingkat Kerahasiaan", Header: []string{"Nama", "Kode"}, Rows: sl},
				{Sheet: "Kategori Perlindungan", Header: []string{"Nama", "Kode"}, Rows: pc},
			}, nil
		},
	}
}
