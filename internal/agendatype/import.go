package agendatype

import (
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Jenis Agenda.
func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MJA001"),
			master.NameColumn("Nama Jenis Agenda", "Rapat Koordinasi"),
			{Header: "Warna", Key: "color", Choices: master.Labels(Colors, ColorLabels), Convert: master.ByLabel(ColorLabels), Hint: "Warna acara di kalender. Kosong berarti Biru.", Example: "Biru", Width: 12},
			{Header: "Ikon", Key: "icon", Choices: master.Labels(Icons, IconLabels), Convert: master.ByLabel(IconLabels), Hint: "Gambar acara di kalender. Kosong berarti Kalender.", Example: "Rapat / orang", Width: 18},
			{Header: "Peran Pembuat", Key: "creatorRoles", Hint: "Kode peran (Peran & Hak Akses) yang boleh membuat acara jenis ini, dipisah koma. Kosong: semua pengguna kalender.", Example: "hrd, sekretaris", Width: 22},
			{Header: "Persetujuan", Key: "approval", Choices: []string{"Tanpa", "Wajib"}, Convert: master.ByLabel(map[string]string{"none": "Tanpa", "required": "Wajib"}), Hint: "Wajib: acara yang diterbitkan ke unit, grup, atau perusahaan menunggu persetujuan pengelola agenda. Kosong berarti Tanpa.", Example: "Tanpa", Width: 12},
			{Header: "Khusus Pengelola Agenda", Key: "restricted", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: hanya pengelola agenda (mis. HRD) yang boleh membuat acara jenis ini. Kosong berarti Tidak.", Example: "Tidak", Width: 14},
		}, master.TailColumns()),
	}
}
