package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// AgendaTypes are the Jenis Agenda a company starts with (it changes or adds its own). The restricted ones are made
// only by whoever manages company agendas (HRD, corporate secretary); Town Hall and official events also wait for
// approval when published beyond their owner.
var AgendaTypes = []struct {
	Name, Color, Icon string
	Restricted        bool
	Approval          string
}{
	{"Rapat", "blue", "people", false, "none"},
	{"Rapat Koordinasi Antardepartemen", "teal", "people", false, "none"},
	{"Training", "purple", "training", false, "none"},
	{"Workshop", "orange", "presentation", false, "none"},
	{"Town Hall", "red", "building", true, "required"},
	{"Kegiatan HR", "green", "heart", true, "none"},
	{"Acara Resmi Perusahaan", "yellow", "star", true, "required"},
}

// seedCalendar adds the default agenda types and the company's default working calendar (Monday–Friday 08:00–17:00
// WIB) to a company that has none yet.
func seedCalendar(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.agenda_type)`).Scan(&any); err != nil {
		return err
	}
	if !any {
		for _, a := range AgendaTypes {
			code, err := codes.Next(ctx, "agenda_type")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.agenda_type (code, name, color, icon, restricted, approval, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				code, a.Name, a.Color, a.Icon, a.Restricted, a.Approval, systemUser); err != nil {
				return err
			}
		}
	}
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.work_calendar)`).Scan(&any); err != nil || any {
		return err
	}
	code, err := codes.Next(ctx, "work_calendar")
	if err != nil {
		return err
	}
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.work_calendar (code, name, description, work_days, start_time, end_time, time_zone, created_by)
		VALUES ($1, 'Kalender Kerja Perusahaan', 'Bawaan: berlaku untuk unit yang tidak punya kalender sendiri.', ARRAY[1, 2, 3, 4, 5]::smallint[],
		'08:00', '17:00', 'Asia/Jakarta', $2)`, code, systemUser)
	return err
}
