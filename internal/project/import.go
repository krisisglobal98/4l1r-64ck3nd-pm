package project

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/visitortype"
)

func sortColumn() master.ImportColumn {
	return master.ImportColumn{Header: "Urutan Tampil", Key: "sortOrder", Convert: master.Integer, Hint: "1 sampai 9999, kecil tampil lebih dulu. Kosong atau 0: tampil paling akhir.", Example: "10", Width: 12}
}

func statusImportSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MSG001"),
			master.NameColumn("Nama Status", "Sedang Dikerjakan"),
			{Header: "Kategori", Key: "category", Required: true, Choices: master.Labels(Categories, CategoryLabels), Convert: master.ByLabel(CategoryLabels), Hint: "Belum mulai, Dikerjakan, atau Selesai. Dipakai menghitung progres dan laporan lintas proyek.", Example: "Dikerjakan", Width: 16},
			{Header: "Warna", Key: "color", Choices: master.Labels(visitortype.Colors, visitortype.ColorLabels), Convert: master.ByLabel(visitortype.ColorLabels), Hint: "Warna penanda status. Kosong berarti Abu-abu.", Example: "Oranye", Width: 12},
			sortColumn(),
		}, master.TailColumns()),
	}
}

func typeImportSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Alias:  map[string]string{"fields": "Field Tambahan", "fields.*.name": "Field Tambahan", "fields.*.kind": "Field Tambahan", "fields.*.options": "Field Tambahan"},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJY001"),
			master.NameColumn("Nama Jenis Proyek", "Teknologi Informasi"),
			{Header: "Template Bawaan", Key: "templateCode", Convert: master.Lookup(db, "project_template", "Template proyek", "code", "name"), Hint: "Kode atau nama Template Proyek yang ditawarkan saat membuat proyek jenis ini. Kosong: template pertama.", Example: "Scrum Pengembangan", Width: 26},
			{Header: "Field Tambahan", Key: "fields", Convert: fieldCell, Hint: "Isian tambahan pada setiap pekerjaan proyek jenis ini. Satu field per baris (Alt+Enter): Nama | jenis | pilihan. Jenis: Teks, Angka, Tanggal, Pilihan, atau Ya/Tidak (kosong: Teks). Pilihan dipisah koma, hanya untuk jenis Pilihan.", Example: "Nomor Anggaran | Teks", Width: 40},
			sortColumn(),
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			rows, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.project_template WHERE is_active AND NOT is_deleted ORDER BY `+byOrder(""), 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Template", Header: []string{"Kode", "Nama"}, Rows: rows}}, nil
		},
	}
}

func templateImportSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTR001"),
			master.NameColumn("Nama Template", "Kanban Umum"),
			{Header: "Metode Kerja", Key: "method", Choices: master.Labels(Methods, MethodLabels), Convert: master.ByLabel(MethodLabels), Hint: "Kanban, Scrum, atau Bertahap. Kosong berarti Kanban.", Example: "Kanban", Width: 14},
			{Header: "Status Papan", Key: "statuses", Required: true, Convert: statusCell(db), Hint: "Satu status per baris (Alt+Enter), berurutan: Status | nama kolom | batas WIP. Nama kolom dan batas boleh kosong. Status dengan nama kolom yang sama menjadi satu kolom.", Example: "Belum Dikerjakan\nSedang Dikerjakan | | 5\nSelesai", Width: 36},
			{Header: "Label", Key: "labels", Hint: "Label proyek, pisahkan dengan koma. Paling banyak 20.", Example: "Mendesak, Menunggu Pihak Lain", Width: 28},
			{Header: "Tahap", Key: "phases", Convert: phaseCell, Hint: "Hanya untuk Bertahap. Satu tahap per baris: Nama tahap | lama (hari kerja).", Width: 28},
			{Header: "Pekerjaan Awal", Key: "tasks", Convert: taskCell, Hint: "Satu pekerjaan per baris: Judul | jenis | tahap. Jenis: Tugas, Story, atau Bug (kosong: Tugas). Tahap hanya untuk Bertahap.", Example: "Rapat awal | Tugas", Width: 36},
			sortColumn(),
		}, master.TailColumns()),
		Alias: map[string]string{
			"statuses": "Status Papan", "statuses.*.statusCode": "Status Papan", "statuses.*.columnName": "Status Papan", "statuses.*.wipLimit": "Status Papan",
			"phases": "Tahap", "phases.*.name": "Tahap", "phases.*.days": "Tahap",
			"tasks": "Pekerjaan Awal", "tasks.*.title": "Pekerjaan Awal", "tasks.*.kind": "Pekerjaan Awal", "tasks.*.phase": "Pekerjaan Awal",
		},
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			rows, err := master.ListRows(ctx, db, `SELECT code, name, CASE category WHEN 'todo' THEN 'Belum mulai' WHEN 'doing' THEN 'Dikerjakan' ELSE 'Selesai' END
				FROM pm.project_status WHERE is_active AND NOT is_deleted ORDER BY `+byOrder(""), 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Status Tugas", Header: []string{"Kode", "Nama", "Kategori"}, Rows: rows}}, nil
		},
	}
}

// cellRows splits a cell into its lines and each line into at most max parts at "|"; the parts are trimmed, missing
// ones empty.
func cellRows(s string, max int) ([][]string, string) {
	var out [][]string
	for i, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) > max {
			return nil, fmt.Sprintf("Baris %d: terlalu banyak tanda | (paling banyak %d bagian).", i+1, max)
		}
		row := make([]string, max)
		for j, x := range parts {
			row[j] = strings.TrimSpace(x)
		}
		out = append(out, row)
	}
	return out, ""
}

func textOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// count reads an optional whole number of a line.
func count(line int, label, s string) (any, string) {
	if s == "" {
		return nil, ""
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil, fmt.Sprintf("Baris %d: %s harus bilangan bulat.", line, label)
	}
	return float64(n), ""
}

func statusCell(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "project_status", "Status tugas", "code", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		rows, problem := cellRows(s, 3)
		if problem != "" {
			return nil, problem, nil
		}
		out := []any{}
		for i, r := range rows {
			code, problem, err := one(ctx, r[0])
			if problem != "" || err != nil {
				return nil, problem, err
			}
			wip, problem := count(i+1, "batas WIP", r[2])
			if problem != "" {
				return nil, problem, nil
			}
			out = append(out, map[string]any{"statusCode": code, "columnName": textOrNil(r[1]), "wipLimit": wip})
		}
		return out, "", nil
	}
}

func phaseCell(_ context.Context, s string) (any, string, error) {
	rows, problem := cellRows(s, 2)
	if problem != "" {
		return nil, problem, nil
	}
	out := []any{}
	for i, r := range rows {
		days, problem := count(i+1, "lama", r[1])
		if problem != "" {
			return nil, problem, nil
		}
		out = append(out, map[string]any{"name": r[0], "days": days})
	}
	return out, "", nil
}

func taskCell(ctx context.Context, s string) (any, string, error) {
	rows, problem := cellRows(s, 3)
	if problem != "" {
		return nil, problem, nil
	}
	kind := master.ByLabel(KindLabels)
	out := []any{}
	for i, r := range rows {
		var k any
		if r[1] != "" {
			got, problem, err := kind(ctx, r[1])
			if err != nil {
				return nil, "", err
			}
			if problem != "" {
				return nil, fmt.Sprintf("Baris %d: jenis \"%s\" tidak dikenal (Tugas, Story, Bug).", i+1, r[1]), nil
			}
			k = got
		}
		out = append(out, map[string]any{"title": r[0], "kind": k, "phase": textOrNil(r[2])})
	}
	return out, "", nil
}
