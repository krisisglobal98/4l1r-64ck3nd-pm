package tenant

import (
	"context"
	"encoding/json"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// ProjectStatuses are the Status Tugas a company starts with, in the order of a board.
var ProjectStatuses = []struct{ Name, Category, Color string }{
	{"Belum Dikerjakan", "todo", "gray"},
	{"Siap Dikerjakan", "todo", "blue"},
	{"Sedang Dikerjakan", "doing", "orange"},
	{"Ditinjau", "doing", "purple"},
	{"Diuji", "doing", "teal"},
	{"Selesai", "done", "green"},
}

type projectPhase struct {
	Name string `json:"name"`
	Days *int   `json:"days"`
}

type projectTask struct {
	Title string  `json:"title"`
	Kind  string  `json:"kind"`
	Phase *string `json:"phase"`
}

func inPhase(s string) *string { return &s }

// ProjectTemplates are the Template Proyek a company starts with; the first is offered when a Jenis Proyek names none
// (Kanban, decision P1). Statuses are names of ProjectStatuses.
var ProjectTemplates = []struct {
	Name, Description, Method string
	Statuses, Labels          []string
	Phases                    []projectPhase
	Tasks                     []projectTask
}{
	{"Kanban Umum", "Papan sederhana untuk pekerjaan sehari-hari dan proyek kecil.", "kanban",
		[]string{"Belum Dikerjakan", "Sedang Dikerjakan", "Selesai"}, []string{"Mendesak", "Menunggu Pihak Lain"}, nil, nil},
	{"Scrum Tim Pengembang", "Backlog dan sprint untuk tim pengembang, dengan langkah tinjau dan uji.", "scrum",
		[]string{"Belum Dikerjakan", "Siap Dikerjakan", "Sedang Dikerjakan", "Ditinjau", "Diuji", "Selesai"},
		[]string{"Backend", "Frontend", "Perbaikan", "Dokumentasi"}, nil, nil},
	{"Proyek Bertahap", "Proyek dengan tahap berurutan, dari persiapan sampai serah terima.", "phased",
		[]string{"Belum Dikerjakan", "Sedang Dikerjakan", "Ditinjau", "Selesai"}, []string{"Mendesak", "Menunggu Pihak Lain"},
		[]projectPhase{{"Persiapan", num(5)}, {"Perencanaan", num(10)}, {"Pelaksanaan", num(20)}, {"Pengujian", num(5)}, {"Serah Terima", num(3)}},
		[]projectTask{
			{"Rapat awal proyek", "task", inPhase("Persiapan")},
			{"Tetapkan ruang lingkup dan tim", "task", inPhase("Persiapan")},
			{"Susun jadwal dan pembagian tugas", "task", inPhase("Perencanaan")},
			{"Uji penerimaan pengguna", "task", inPhase("Pengujian")},
			{"Serah terima hasil", "task", inPhase("Serah Terima")},
		}},
}

// ProjectTypes are the Jenis Proyek a company starts with, each with a name of ProjectTemplates.
var ProjectTypes = []struct{ Name, Template string }{
	{"Umum", "Kanban Umum"},
	{"Teknologi Informasi", "Scrum Tim Pengembang"},
	{"Investasi", "Proyek Bertahap"},
	{"Perbaikan & Pemeliharaan", "Kanban Umum"},
}

// seedProject adds the default statuses, templates and kinds of project, each only to a company that never had any
// (deleted ones count: what a company removed does not come back). A template is left out when one of its statuses is not
// there under its seeded name; a kind then has no template.
func seedProject(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	empty := func(table string) (bool, error) {
		var any bool
		err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.`+table+`)`).Scan(&any)
		return !any, err
	}
	codeByName := func(table string) (map[string]string, error) {
		rows, err := db.Q(ctx).Query(ctx, `SELECT name, code FROM pm.`+table+` WHERE is_active AND NOT is_deleted`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var name, code string
			if err := rows.Scan(&name, &code); err != nil {
				return nil, err
			}
			out[name] = code
		}
		return out, rows.Err()
	}

	if ok, err := empty("project_status"); err != nil {
		return err
	} else if ok {
		for i, x := range ProjectStatuses {
			code, err := codes.Next(ctx, "project_status")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.project_status (code, name, category, color, sort_order, created_by) VALUES ($1, $2, $3, $4, $5, $6)`,
				code, x.Name, x.Category, x.Color, (i+1)*10, systemUser); err != nil {
				return err
			}
		}
	}

	if ok, err := empty("project_template"); err != nil {
		return err
	} else if ok {
		statuses, err := codeByName("project_status")
		if err != nil {
			return err
		}
	next:
		for i, x := range ProjectTemplates {
			board := make([]map[string]any, len(x.Statuses))
			for j, name := range x.Statuses {
				code, ok := statuses[name]
				if !ok {
					continue next
				}
				board[j] = map[string]any{"statusCode": code, "columnName": nil, "wipLimit": nil}
			}
			code, err := codes.Next(ctx, "project_template")
			if err != nil {
				return err
			}
			b, _ := json.Marshal(board)
			phases, _ := json.Marshal(append([]projectPhase{}, x.Phases...))
			tasks, _ := json.Marshal(append([]projectTask{}, x.Tasks...))
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.project_template (code, name, description, method, statuses, labels, phases, tasks, sort_order, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, code, x.Name, x.Description, x.Method, b, x.Labels, phases, tasks, (i+1)*10, systemUser); err != nil {
				return err
			}
		}
	}

	ok, err := empty("project_type")
	if err != nil || !ok {
		return err
	}
	templates, err := codeByName("project_template")
	if err != nil {
		return err
	}
	for i, x := range ProjectTypes {
		var template *string
		if c, ok := templates[x.Template]; ok {
			template = &c
		}
		code, err := codes.Next(ctx, "project_type")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.project_type (code, name, template_code, sort_order, created_by) VALUES ($1, $2, $3, $4, $5)`,
			code, x.Name, template, (i+1)*10, systemUser); err != nil {
			return err
		}
	}
	return nil
}
