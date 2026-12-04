package employeedoctype

import (
	"context"
	"strings"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
)

// codes reads several codes or names of table in one cell (separated by a comma, semicolon or line).
func codes(db *database.DB, table, label string) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, table, label, "code", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		out := []any{}
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			x, problem, err := one(ctx, strings.TrimSpace(part))
			if problem != "" || err != nil {
				return nil, problem, err
			}
			out = append(out, x)
		}
		return out, "", nil
	}
}

// importSpec is the Excel import of Jenis Dokumen Karyawan.
func importSpec(db *database.DB) *master.Import {
	yn := func(header, key, hint, example string) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: hint + " Kosong berarti Tidak.", Example: example, Width: 12}
	}
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MDK001"),
			master.NameColumn("Nama Jenis Dokumen", "KTP"),
			{Header: "Kategori", Key: "category", Required: true, Choices: master.Labels(Categories, CategoryLabels), Convert: master.ByLabel(CategoryLabels), Example: "Identitas", Width: 22},
			yn("Data Sensitif", "sensitive", "Ya untuk identitas, pajak, BPJS, rekening: hanya pemegang hak Data Pribadi & Sensitif yang melihat berkasnya.", "Ya"),
			yn("Wajib", "required", "Ya: setiap karyawan harus memilikinya (atau hanya jenis hubungan kerja / jabatan di kolom berikut).", "Ya"),
			{Header: "Wajib untuk Jenis Hubungan Kerja", Key: "employmentTypeCodes", Convert: codes(db, "employment_status", "Jenis hubungan kerja"), Hint: "Kode atau nama, pisahkan dengan koma (sheet Jenis Hubungan Kerja). Kosong berarti semua.", Example: "", Width: 26},
			{Header: "Wajib untuk Jabatan", Key: "jabatanCodes", Convert: codes(db, "jabatan", "Jabatan"), Hint: "Kode atau nama, pisahkan dengan koma (sheet Jabatan). Kosong berarti semua.", Example: "", Width: 26},
			yn("Wajib Nomor", "numberRequired", "Ya: nomor dokumen harus dicatat.", "Ya"),
			yn("Punya Masa Berlaku", "hasExpiry", "Ya: tanggal berakhir dicatat dan diingatkan 30 dan 7 hari sebelumnya.", "Tidak"),
			yn("Boleh Lebih dari Satu", "multiple", "Ya: karyawan dapat memiliki beberapa sekaligus (sertifikat, SK). Tidak: dokumen baru menggantikan yang lama.", "Tidak"),
			yn("Diunggah Karyawan", "selfUpload", "Ya: karyawan mengunggahnya sendiri di Employee Self Service, lalu HR memverifikasi.", "Ya"),
			{Header: "Jadwal Retensi", Key: "retentionCode", Convert: master.Lookup(db, "retention_schedule", "Jadwal retensi", "name", "code"), Hint: "Nama atau kode jadwal retensi e-Arsip (sheet Jadwal Retensi). Opsional.", Width: 26},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			es, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.employment_status WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			jb, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.jabatan WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			rs, err := master.ListRows(ctx, db, `SELECT name, code FROM pm.retention_schedule WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{
				{Sheet: "Jenis Hubungan Kerja", Header: []string{"Kode", "Nama"}, Rows: es},
				{Sheet: "Jabatan", Header: []string{"Kode", "Nama"}, Rows: jb},
				{Sheet: "Jadwal Retensi", Header: []string{"Nama", "Kode"}, Rows: rs},
			}, nil
		},
	}
}
