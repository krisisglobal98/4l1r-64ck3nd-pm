package changereason

import (
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Alasan Perubahan.
func importSpec() *master.Import {
	return &master.Import{
		// One name per event: the file is checked here, the stored rows by the master's own check.
		Unique: []master.ImportUnique{{Key: "name", Column: "name", Scope: "event"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MAL001"),
			master.NameColumn("Nama Alasan", "Mutasi"),
			{Header: "Jenis Kejadian", Key: "event", Required: true, Choices: master.Labels(Events, EventLabels), Convert: master.ByLabel(EventLabels), Hint: "Tidak dapat diubah setelah disimpan.", Example: "Perubahan penugasan", Width: 28},
			{Header: "Atas Kemauan Sendiri", Key: "voluntary", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Hanya untuk Berakhirnya hubungan kerja: Ya bila karyawan yang memilih keluar (laporan turnover). Kosong berarti Tidak.", Width: 16},
			{Header: "Wajib Dokumen", Key: "requiresDocument", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: perubahan dengan alasan ini wajib melampirkan SK atau surat. Kosong berarti Tidak.", Example: "Ya", Width: 14},
		}, master.TailColumns()),
	}
}
