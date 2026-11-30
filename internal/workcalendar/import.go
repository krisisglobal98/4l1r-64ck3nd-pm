package workcalendar

import (
	"context"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
)

// importSpec is the Excel import of Kalender Kerja.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKK001"),
			master.NameColumn("Nama Kalender", "Kalender Kantor Pusat"),
			{Header: "Unit Organisasi", Key: "unitCode", Convert: master.Lookup(db, "org_unit", "Unit organisasi", "code", "name"), Hint: "Kode atau nama unit (sheet Unit). Kosong berarti kalender bawaan perusahaan (hanya satu). Unit tanpa kalender mengikuti unit induknya.", Example: "Kantor Pusat", Width: 22},
			{Header: "Hari Kerja", Key: "workDays", Convert: master.Multi(DayLabels), Hint: "Nama hari, pisahkan dengan koma, mis. Senin, Selasa, Rabu, Kamis, Jumat. Kosong berarti Senin–Jumat.", Example: "Senin, Selasa, Rabu, Kamis, Jumat", Width: 36},
			{Header: "Jam Masuk", Key: "startTime", Text: true, Hint: "HH:MM pada zona kalender. Kosong berarti 08:00.", Example: "08:00", Width: 10},
			{Header: "Jam Pulang", Key: "endTime", Text: true, Hint: "HH:MM, setelah jam masuk. Kosong berarti 17:00.", Example: "17:00", Width: 10},
			{Header: "Zona Waktu", Key: "timeZone", Hint: "Nama IANA: Asia/Jakarta (WIB), Asia/Makassar (WITA), Asia/Jayapura (WIT). Kosong berarti Asia/Jakarta.", Example: "Asia/Jakarta", Width: 16},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			u, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.org_unit WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Unit", Header: []string{"Kode", "Nama"}, Rows: u}}, nil
		},
	}
}
