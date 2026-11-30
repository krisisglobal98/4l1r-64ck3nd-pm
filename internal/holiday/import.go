package holiday

import (
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Hari Libur (a year's list from the government decree, in one file).
func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "date", Column: "holiday_date::text"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MHL0001"),
			{Header: "Tanggal", Key: "date", Required: true, Date: true, Hint: "Satu tanggal satu baris (format tanggal Excel, atau teks YYYY-MM-DD / DD/MM/YYYY). Tanggal yang sudah ada tidak ditambahkan lagi.", Example: "2026-12-25", Width: 14},
			{Header: "Keterangan", Key: "name", Required: true, Hint: "Nama hari libur, maks. 150 karakter.", Example: "Hari Raya Natal", Width: 32},
			{Header: "Jenis", Key: "kind", Required: true, Choices: master.Labels(Kinds, KindLabels), Convert: master.ByLabel(KindLabels), Hint: "Libur nasional, Cuti bersama, atau Libur perusahaan.", Example: "Libur nasional", Width: 18},
		}, master.TailColumns()),
		Describe: func(cells map[string]string) string { return cells["date"] + " " + cells["name"] },
	}
}
