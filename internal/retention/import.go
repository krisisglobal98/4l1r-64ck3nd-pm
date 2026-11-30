package retention

import "alir.local/pm-service/internal/platform/master"

// importSpec is the Excel import of Jadwal Retensi.
func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJR001"),
			master.NameColumn("Nama Jadwal Retensi", "Bukti pembukuan dan perpajakan"),
			{Header: "Masa Aktif (tahun)", Key: "activeYears", Required: true, Hint: "Lama arsip di unit pengolah, 0 sampai 100.", Example: "2", Width: 12},
			{Header: "Masa Inaktif (tahun)", Key: "inactiveYears", Required: true, Hint: "Lama arsip di unit kearsipan, 0 sampai 100.", Example: "8", Width: 12},
			{Header: "Keterangan Akhir", Key: "finalAction", Required: true, Choices: master.Labels(FinalActions, FinalLabels), Convert: master.ByLabel(FinalLabels), Hint: "Musnah (setelah dievaluasi dan disetujui), Permanen, atau Dinilai kembali.", Example: "Musnah", Width: 16},
			{Header: "Mulai Dihitung Dari", Key: "trigger", Choices: master.Labels(Triggers, TriggerLabels), Convert: master.ByLabel(TriggerLabels), Hint: "Kosong berarti Tanggal dokumen. Peristiwa: dihitung sejak aplikasi sumber melaporkannya.", Example: "Akhir tahun dokumen", Width: 20},
			{Header: "Peristiwa Pemicu", Key: "triggerEvent", Choices: master.Labels(Events, EventLabels), Convert: master.ByLabel(EventLabels), Hint: "Wajib bila mulai dihitung dari Peristiwa.", Example: "", Width: 18},
			{Header: "Dasar Penetapan", Key: "legalBasis", Hint: "Peraturan atau kebijakan perusahaan, maks. 500 karakter.", Example: "UU KUP Pasal 28 ayat 11", Width: 30},
		}, master.TailColumns()),
	}
}
