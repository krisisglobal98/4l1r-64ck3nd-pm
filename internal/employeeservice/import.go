package employeeservice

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

func yn(header, key, hint, example string) master.ImportColumn {
	return master.ImportColumn{Header: header, Key: key, Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: hint, Example: example, Width: 12}
}

func lists(ctx context.Context, db *database.DB) ([]master.ImportList, error) {
	es, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.employment_status WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
	if err != nil {
		return nil, err
	}
	wl, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.work_location WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
	if err != nil {
		return nil, err
	}
	dt, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.employee_document_type WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
	if err != nil {
		return nil, err
	}
	return []master.ImportList{
		{Sheet: "Jenis Hubungan Kerja", Header: []string{"Kode", "Nama"}, Rows: es},
		{Sheet: "Lokasi Kerja", Header: []string{"Kode", "Nama"}, Rows: wl},
		{Sheet: "Jenis Dokumen Karyawan", Header: []string{"Kode", "Nama"}, Rows: dt},
	}, nil
}

// importSpec is the Excel import of Jenis Layanan Karyawan.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MLY001"),
			master.NameColumn("Nama Layanan", "Surat Keterangan Kerja"),
			{Header: "Kelompok", Key: "category", Required: true, Choices: master.Labels(Categories, CategoryLabels), Convert: master.ByLabel(CategoryLabels), Example: "Surat", Width: 18},
			{Header: "Pemilik", Key: "owner", Choices: master.Labels(Owners, OwnerLabels), Convert: master.ByLabel(OwnerLabels), Hint: "Kosong berarti Layanan HR (ESS). Modul lain: entri katalog yang membuka halaman modul itu.", Example: "Layanan HR (ESS)", Width: 22},
			{Header: "Halaman Tujuan", Key: "linkPath", Hint: "Hanya untuk layanan milik modul lain, mis. /employee-self-service/profile.", Width: 30},
			{Header: "Jenis Status", Key: "feedKind", Hint: "Jenis status yang dikirim modul pemilik ke Pengajuan Saya, mis. em.request. Target selesai layanan ini dipakai untuknya.", Width: 18},
			{Header: "Untuk Jenis Hubungan Kerja", Key: "employmentTypeCodes", Convert: codes(db, "employment_status", "Jenis hubungan kerja"), Hint: "Kode atau nama, pisahkan dengan koma. Kosong berarti semua.", Width: 24},
			{Header: "Untuk Lokasi Kerja", Key: "workLocationCodes", Convert: codes(db, "work_location", "Lokasi kerja"), Hint: "Kode atau nama, pisahkan dengan koma. Kosong berarti semua.", Width: 24},
			{Header: "Persetujuan", Key: "approval", Choices: master.Labels(Approvals, ApprovalLabels), Convert: master.ByLabel(ApprovalLabels), Hint: "Kosong berarti Verifikasi HR.", Example: "Verifikasi HR", Width: 22},
			{Header: "Tahap Persetujuan Berjenjang", Key: "approvalSteps", Convert: master.Multi(StepLabels), Hint: "Hanya untuk Persetujuan berjenjang: Atasan langsung, Atasan dari atasan, HR Manager (urut, pisahkan dengan koma).", Width: 30},
			{Header: "Target Selesai (hari kerja)", Key: "slaDays", Convert: master.Integer, Hint: "1 sampai 60. Kosong berarti 3.", Example: "2", Width: 14},
			yn("Sensitif", "sensitive", "Ya: isi pengajuan hanya dibuka petugas dengan hak Layanan Sensitif. Kosong berarti Tidak.", "Tidak"),
			{Header: "Hasil", Key: "resultKind", Choices: master.Labels(Results, ResultLabels), Convert: master.ByLabel(ResultLabels), Hint: "Kosong berarti Jawaban tertulis.", Example: "Surat bernomor", Width: 22},
			{Header: "Isian Formulir", Key: "formSpec", Hint: "Satu isian per baris: Label | jenis | wajib | pilihan 1; pilihan 2. Jenis: teks, paragraf, pilihan, tanggal, angka, berkas.", Example: "Tujuan surat | pilihan | wajib | Pengajuan KPR; Lainnya", Width: 40},
			{Header: "Format Nomor Surat", Key: "numberingDocType", Hint: "Jenis dokumen di Format Penomoran Dokumen; wajib untuk hasil Surat bernomor.", Example: "ESS.SKK", Width: 16},
			{Header: "Templat Surat", Key: "letterTemplate", Hint: "Isi surat dengan {nama}, {noInduk}, {jabatan}, {unit}, {lokasi}, {tanggalMasuk}, {jenisHubungan}, {perusahaan}, {nomorSurat}, {tanggalSurat}, {isian:<kunci>}.", Width: 40},
			{Header: "Dokumen Dilampirkan", Key: "requiredDocumentTypeCodes", Convert: codes(db, "employee_document_type", "Jenis dokumen karyawan"), Hint: "Dokumen karyawan yang diperiksa HR bersama pengajuan, pisahkan dengan koma.", Width: 24},
			yn("Boleh Atas Nama", "onBehalf", "Ya: HR atau admin unit boleh mengajukannya atas nama karyawan. Kosong berarti Ya.", "Ya"),
			yn("Kabar lewat Email", "emailNotify", "Ya: karyawan juga diberi tahu lewat email. Kosong berarti Ya.", "Ya"),
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) { return lists(ctx, db) },
	}
}

// teamImportSpec is the Excel import of Tim Layanan Karyawan.
func teamImportSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTY001"),
			master.NameColumn("Nama Tim", "Tim HR Kantor Pusat"),
			yn("Tim Pusat", "central", "Ya: melayani setiap lokasi yang tidak punya tim. Satu per perusahaan.", "Tidak"),
			{Header: "Lokasi Kerja", Key: "workLocationCodes", Convert: codes(db, "work_location", "Lokasi kerja"), Hint: "Kode atau nama, pisahkan dengan koma. Satu lokasi hanya di satu tim.", Width: 28},
			{Header: "Anggota", Key: "memberCodes", Convert: codes(db, "employee", "Karyawan"), Hint: "Kode atau nama Karyawan, pisahkan dengan koma.", Width: 28},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			wl, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.work_location WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			em, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Lokasi Kerja", Header: []string{"Kode", "Nama"}, Rows: wl}, {Sheet: "Karyawan", Header: []string{"Kode", "Nama"}, Rows: em}}, nil
		},
	}
}
