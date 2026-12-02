package visitortype

import (
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Jenis Tamu.
func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJT001"),
			master.NameColumn("Nama Jenis Tamu", "Vendor / Supplier"),
			{Header: "Asal Tamu", Key: "origin", Choices: master.Labels(Origins, OriginLabels), Convert: master.ByLabel(OriginLabels), Hint: "Eksternal: tamu tanpa akun ALIR. Internal: karyawan dari lokasi lain. Kosong berarti Eksternal.", Example: "Eksternal", Width: 18},
			{Header: "Warna", Key: "color", Choices: master.Labels(Colors, ColorLabels), Convert: master.ByLabel(ColorLabels), Hint: "Warna badge dan papan tamu. Kosong berarti Biru.", Example: "Oranye", Width: 12},
			{Header: "Periksa Identitas", Key: "checkIdentity", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: petugas melihat dokumen identitas sebelum check-in. Kosong: Ya untuk tamu eksternal, Tidak untuk internal.", Example: "Ya", Width: 14},
			{Header: "Perusahaan Wajib", Key: "companyRequired", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: perusahaan atau instansi tamu wajib diisi. Kosong berarti Tidak.", Example: "Ya", Width: 14},
			{Header: "Wajib Didampingi", Key: "escortRequired", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: tamu tidak boleh berjalan sendiri di dalam. Kosong berarti Tidak.", Example: "Tidak", Width: 14},
			{Header: "Masa Berlaku Pass (hari)", Key: "passDays", Convert: master.Integer, Hint: "1–31. 1 berarti hanya hari kunjungan. Kosong berarti 1.", Example: "1", Width: 12},
		}, master.TailColumns()),
	}
}
