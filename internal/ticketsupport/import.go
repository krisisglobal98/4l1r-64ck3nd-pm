package ticketsupport

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/visitortype"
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

// topCategory reads a top-level category by code or name (names repeat only below different parents).
func topCategory(db *database.DB) func(context.Context, string) (any, string, error) {
	return func(ctx context.Context, s string) (any, string, error) {
		var code string
		err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.ticket_category WHERE NOT is_deleted AND parent_code IS NULL
			AND (lower(code) = lower($1) OR lower(name) = lower($1)) ORDER BY is_active DESC, code LIMIT 1`, strings.TrimSpace(s)).Scan(&code)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Sprintf("Kategori teratas \"%s\" tidak ditemukan.", s), nil
		}
		return code, "", err
	}
}

func yn(header, key, hint, example string) master.ImportColumn {
	return master.ImportColumn{Header: header, Key: key, Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: hint, Example: example, Width: 12}
}

func minutesColumn(header, key, hint, example string) master.ImportColumn {
	return master.ImportColumn{Header: header, Key: key, Convert: master.Integer, Hint: hint, Example: example, Width: 14}
}

func categoryImportSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name", Scope: "parentCode"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKI001"),
			master.NameColumn("Nama Kategori", "Reset Kata Sandi"),
			{Header: "Induk", Key: "parentCode", Convert: topCategory(db), Hint: "Kode atau nama kategori teratas. Kosong untuk kategori teratas. Induk harus ada lebih dulu (di master atau baris di atasnya).", Example: "Akun & Akses", Width: 22},
			{Header: "Jenis", Key: "kind", Choices: master.Labels(Kinds, KindLabels), Convert: master.ByLabel(KindLabels), Hint: "Gangguan, Permintaan, atau Pertanyaan. Kosong berarti Gangguan.", Example: "Permintaan", Width: 14},
			{Header: "Modul ALIR", Key: "moduleKey", Choices: master.Labels(Modules, ModuleLabels), Convert: master.ByLabel(ModuleLabels), Hint: "Untuk kategori tentang satu modul ALIR.", Width: 22},
			{Header: "Persetujuan", Key: "approval", Choices: master.Labels(Approvals, ApprovalLabels), Convert: master.ByLabel(ApprovalLabels), Hint: "Hanya untuk Permintaan. Kosong berarti Tanpa persetujuan.", Example: "Atasan pelapor", Width: 18},
			yn("Rahasia", "confidential", "Ya: hanya tim dan pelapor yang membaca tiket. Kosong berarti Tidak.", "Tidak"),
			{Header: "Prioritas Bawaan", Key: "priorityCode", Convert: master.Lookup(db, "ticket_priority", "Prioritas", "code", "name"), Hint: "Kode atau nama prioritas saat pelapor tidak mengisi dampak dan urgensi.", Width: 16},
			minutesColumn("Target Tanggap (menit)", "responseMinutes", "Menggantikan target prioritas. Kosong berarti ikut prioritas.", ""),
			minutesColumn("Target Selesai (menit)", "resolveMinutes", "Menggantikan target prioritas. Kosong berarti ikut prioritas.", "60"),
			{Header: "Isian Tambahan", Key: "formSpec", Hint: "Satu isian per baris: Label | jenis | wajib | pilihan 1; pilihan 2. Jenis: teks, paragraf, pilihan, tanggal, angka, berkas.", Example: "Nama akun | teks | wajib", Width: 36},
			{Header: "Urutan Tampil", Key: "sortOrder", Convert: master.Integer, Hint: "0 sampai 9999, kecil tampil lebih dulu. Kosong berarti 0.", Example: "10", Width: 12},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			top, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.ticket_category WHERE parent_code IS NULL AND is_active AND NOT is_deleted ORDER BY sort_order, lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			pr, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.ticket_priority WHERE is_active AND NOT is_deleted ORDER BY rank`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Kategori Teratas", Header: []string{"Kode", "Nama"}, Rows: top}, {Sheet: "Prioritas", Header: []string{"Kode", "Nama"}, Rows: pr}}, nil
		},
	}
}

func priorityImportSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MSL001"),
			master.NameColumn("Nama Prioritas", "P1 Kritis"),
			{Header: "Urutan", Key: "rank", Required: true, Convert: master.Integer, Hint: "1 sampai 9; 1 paling mendesak. Satu urutan untuk satu prioritas.", Example: "1", Width: 10},
			{Header: "Warna", Key: "color", Choices: master.Labels(visitortype.Colors, visitortype.ColorLabels), Convert: master.ByLabel(visitortype.ColorLabels), Hint: "Warna badge prioritas. Kosong berarti Biru.", Example: "Merah", Width: 12},
			{Header: "Target Tanggap (menit)", Key: "responseMinutes", Required: true, Convert: master.Integer, Hint: "Menit jam kerja sampai tanggapan pertama (menit kalender bila 24×7).", Example: "30", Width: 14},
			{Header: "Target Selesai (menit)", Key: "resolveMinutes", Required: true, Convert: master.Integer, Hint: "Menit jam kerja sampai tiket diselesaikan.", Example: "240", Width: 14},
			yn("Layanan 24×7", "aroundClock", "Ya: target berjalan di luar jam kerja dan hari libur. Kosong berarti Tidak.", "Ya"),
			{Header: "Peringatan (%)", Key: "warnPercent", Convert: master.Integer, Hint: "Persen target terpakai sebelum agen diperingatkan, 50 sampai 95. Kosong berarti 75.", Example: "75", Width: 12},
			minutesColumn("Eskalasi 1 (menit)", "escalate1Minutes", "Menit setelah pelanggaran sampai koordinator diberi tahu. Kosong: tanpa eskalasi.", "30"),
			minutesColumn("Eskalasi 2 (menit)", "escalate2Minutes", "Menit setelah pelanggaran sampai manajer layanan diberi tahu; sesudah eskalasi 1.", "60"),
			{Header: "Sel Matriks", Key: "matrixCells", Convert: master.Multi(CellLabels), Hint: "Dampak / urgensi yang memberi prioritas ini, pisahkan dengan koma, mis. Seluruh perusahaan / Tinggi. Satu sel hanya milik satu prioritas.", Example: "Seluruh perusahaan / Tinggi, Satu unit atau gedung / Tinggi", Width: 40},
		}, master.TailColumns()),
	}
}

func teamImportSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTH001"),
			master.NameColumn("Nama Tim", "Tim TI Kantor Pusat"),
			{Header: "Kategori", Key: "categoryCodes", Required: true, Convert: codes(db, "ticket_category", "Kategori"), Hint: "Kode kategori, pisahkan dengan koma. Subkategorinya ikut ditangani kecuali ada tim lain untuknya.", Example: "MKI001, MKI002", Width: 28},
			yn("Tim Pusat", "central", "Ya: melayani kategorinya di setiap lokasi yang tidak punya tim. Satu tim pusat per kategori.", "Tidak"),
			{Header: "Lokasi Kerja", Key: "workLocationCodes", Convert: codes(db, "work_location", "Lokasi kerja"), Hint: "Kode atau nama, pisahkan dengan koma. Kosong untuk tim pusat. Satu kategori di satu lokasi hanya untuk satu tim.", Width: 28},
			{Header: "Anggota", Key: "memberCodes", Convert: codes(db, "employee", "Karyawan"), Hint: "Kode atau nama Karyawan, pisahkan dengan koma. Agen juga perlu akun ALIR.", Width: 28},
			{Header: "Koordinator", Key: "coordinatorCodes", Convert: codes(db, "employee", "Karyawan"), Hint: "Anggota yang membagi tiket dan menerima pelanggaran SLA, pisahkan dengan koma.", Width: 24},
			{Header: "Unit Kalender Kerja", Key: "unitCode", Convert: master.Lookup(db, "org_unit", "Unit organisasi", "code", "name"), Hint: "Unit yang Kalender Kerjanya dipakai menghitung SLA. Kosong berarti kalender perusahaan.", Width: 22},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			ct, err := master.ListRows(ctx, db, `SELECT c.code, c.name, coalesce(p.name, '') FROM pm.ticket_category c LEFT JOIN pm.ticket_category p
				ON lower(p.code) = lower(c.parent_code) AND NOT p.is_deleted WHERE c.is_active AND NOT c.is_deleted ORDER BY lower(coalesce(p.name, c.name)), c.parent_code IS NOT NULL, lower(c.name)`, 3)
			if err != nil {
				return nil, err
			}
			wl, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.work_location WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			em, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			ou, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.org_unit WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{
				{Sheet: "Kategori", Header: []string{"Kode", "Nama", "Induk"}, Rows: ct},
				{Sheet: "Lokasi Kerja", Header: []string{"Kode", "Nama"}, Rows: wl},
				{Sheet: "Karyawan", Header: []string{"Kode", "Nama"}, Rows: em},
				{Sheet: "Unit Organisasi", Header: []string{"Kode", "Nama"}, Rows: ou},
			}, nil
		},
	}
}

func resolutionImportSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MRS001"),
			master.NameColumn("Nama Kode Penyelesaian", "Masalah diselesaikan"),
			{Header: "Kelompok", Key: "outcome", Choices: master.Labels(Outcomes, OutcomeLabels), Convert: master.ByLabel(OutcomeLabels), Hint: "Dipakai laporan akar masalah. Kosong berarti Terselesaikan.", Example: "Terselesaikan", Width: 22},
			{Header: "Urutan Tampil", Key: "sortOrder", Convert: master.Integer, Hint: "0 sampai 9999, kecil tampil lebih dulu. Kosong berarti 0.", Example: "10", Width: 12},
		}, master.TailColumns()),
	}
}
