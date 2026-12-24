package project

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// BoardStatus is one status on a template's board, in order. Rows with the same ColumnName share a column; without one
// the column is named after the status.
type BoardStatus struct {
	StatusCode string  `json:"statusCode"`
	ColumnName *string `json:"columnName"`
	WIPLimit   *int    `json:"wipLimit"`
}

// Phase is a phase of a project worked in phases; Days are working days.
type Phase struct {
	Name string `json:"name"`
	Days *int   `json:"days"`
}

// Task is a work item a project starts with; Phase names one of the template's phases.
type Task struct {
	Title string  `json:"title"`
	Kind  string  `json:"kind"`
	Phase *string `json:"phase"`
}

// Template is a "Template Proyek".
type Template struct {
	record.Base
	Method   string        `json:"method"`
	Statuses []BoardStatus `json:"statuses"`
	// Labels as the form shows them: separated by a comma.
	Labels    string  `json:"labels"`
	Phases    []Phase `json:"phases"`
	Tasks     []Task  `json:"tasks"`
	SortOrder int     `json:"sortOrder"`
}

type TemplateInput struct {
	record.Input
	Method    string
	Statuses  []BoardStatus
	Labels    []string
	Phases    []Phase
	Tasks     []Task
	SortOrder int
}

func ParseTemplate(v record.Values) (TemplateInput, record.Problems) {
	var p record.Problems
	in := TemplateInput{Input: record.ParseInput(v, &p), Statuses: []BoardStatus{}, Labels: []string{}, Phases: []Phase{}, Tasks: []Task{}}
	in.Method = record.ChoiceOr(v, "method", "Metode kerja", Methods, "kanban", &p)

	seen := map[string]int{}
	for i, r := range record.Rows(v, "statuses", "Status", MaxStatuses, &p) {
		var q record.Problems
		s := BoardStatus{StatusCode: record.RequiredText(r, "statusCode", "Status", record.MaxCode, &q),
			ColumnName: record.OptionalText(r, "columnName", "Nama kolom", MaxColumn, &q), WIPLimit: intUpTo(r, "wipLimit", "Batas WIP", 1, MaxWIP, &q)}
		if first, dup := seen[strings.ToLower(s.StatusCode)]; dup && s.StatusCode != "" {
			q.Add("statusCode", fmt.Sprintf("status sama dengan baris %d.", first+1))
		} else {
			seen[strings.ToLower(s.StatusCode)] = i
		}
		record.AddRow(&p, "statuses", "Status", i, q)
		in.Statuses = append(in.Statuses, s)
	}

	if s := record.OptionalText(v, "labels", "Label", 1000, &p); s != nil && !p.Has("labels") {
		labels, problem := labelsOf(*s)
		if problem != "" {
			p.Add("labels", problem)
		} else {
			in.Labels = labels
		}
	}

	names := map[string]string{} // lower-case phase name → as written
	for i, r := range record.Rows(v, "phases", "Tahap", MaxPhases, &p) {
		var q record.Problems
		f := Phase{Name: record.RequiredText(r, "name", "Nama tahap", record.MaxName, &q), Days: intUpTo(r, "days", "Lama (hari kerja)", 1, MaxDays, &q)}
		if _, dup := names[strings.ToLower(f.Name)]; dup && f.Name != "" {
			q.Add("name", "nama tahap sudah dipakai di atas.")
		}
		names[strings.ToLower(f.Name)] = f.Name
		record.AddRow(&p, "phases", "Tahap", i, q)
		in.Phases = append(in.Phases, f)
	}
	switch {
	case p.Has("method") || p.Has("phases"):
	case in.Method == "phased" && len(in.Phases) == 0:
		p.Add("phases", "Metode kerja Bertahap butuh minimal satu tahap.")
	case in.Method != "phased" && len(in.Phases) > 0:
		p.Add("phases", "Tahap hanya untuk metode kerja Bertahap.")
	}

	for i, r := range record.Rows(v, "tasks", "Pekerjaan", MaxTasks, &p) {
		var q record.Problems
		t := Task{Title: record.RequiredText(r, "title", "Judul", MaxTitle, &q), Kind: record.ChoiceOr(r, "kind", "Jenis", Kinds, "task", &q),
			Phase: record.OptionalText(r, "phase", "Tahap", record.MaxName, &q)}
		if t.Phase != nil && !q.Has("phase") {
			if in.Method != "phased" {
				q.Add("phase", "tahap hanya untuk metode kerja Bertahap; kosongkan.")
			} else if name, ok := names[strings.ToLower(*t.Phase)]; !ok {
				q.Add("phase", fmt.Sprintf("tahap \"%s\" tidak ada di daftar tahap template ini.", *t.Phase))
			} else {
				t.Phase = &name
			}
		}
		record.AddRow(&p, "tasks", "Pekerjaan", i, q)
		in.Tasks = append(in.Tasks, t)
	}
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func templateValues(x Template) record.Values {
	v := record.ValuesOf(x.Base)
	statuses, phases, tasks := make([]any, len(x.Statuses)), make([]any, len(x.Phases)), make([]any, len(x.Tasks))
	for i, s := range x.Statuses {
		statuses[i] = map[string]any{"statusCode": s.StatusCode, "columnName": record.Opt(s.ColumnName), "wipLimit": optInt(s.WIPLimit)}
	}
	for i, f := range x.Phases {
		phases[i] = map[string]any{"name": f.Name, "days": optInt(f.Days)}
	}
	for i, t := range x.Tasks {
		tasks[i] = map[string]any{"title": t.Title, "kind": t.Kind, "phase": record.Opt(t.Phase)}
	}
	v["method"], v["statuses"], v["labels"], v["phases"], v["tasks"], v["sortOrder"] = x.Method, statuses, x.Labels, phases, tasks, x.SortOrder
	return v
}

func scanTemplate(row pgx.Row) (Template, error) {
	var x Template
	var statuses, phases, tasks []byte
	var labels []string
	if err := x.Scan(row, &x.Method, &statuses, &labels, &phases, &tasks, &x.SortOrder); err != nil {
		return x, err
	}
	x.Labels = strings.Join(labels, ", ")
	return x, unmarshal(statuses, &x.Statuses, phases, &x.Phases, tasks, &x.Tasks)
}

func unmarshal(statuses []byte, s *[]BoardStatus, phases []byte, f *[]Phase, tasks []byte, t *[]Task) error {
	if err := json.Unmarshal(statuses, s); err != nil {
		return err
	}
	if err := json.Unmarshal(phases, f); err != nil {
		return err
	}
	return json.Unmarshal(tasks, t)
}

func NewTemplates(db *database.DB) *master.Service[Template, TemplateInput] {
	return &master.Service[Template, TemplateInput]{
		Spec: master.Spec[Template, TemplateInput]{
			Menu: "pm.projectTemplate", Table: "project_template", Noun: "Template proyek", Import: templateImportSpec(db),
			Base: func(x *Template) *record.Base { return &x.Base }, Values: templateValues, Parse: ParseTemplate,
			SetCode: func(in *TemplateInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *TemplateInput, stored *Template, p record.Problems) (record.Problems, error) {
				self := ""
				kept := map[string]bool{}
				if stored != nil {
					self = stored.ID
					for _, s := range stored.Statuses {
						kept[strings.ToLower(s.StatusCode)] = true
					}
				}
				if err := checkBoard(ctx, db, in, kept, &p); err != nil {
					return p, err
				}
				return uniqueName(ctx, db, "project_template", "Template proyek", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Template, TemplateInput]{DB: db, Table: "project_template",
			Cols: []string{"method", "statuses", "labels", "phases", "tasks", "sort_order"}, Scan: scanTemplate,
			Input: func(in *TemplateInput) *record.Input { return &in.Input },
			Args: func(in TemplateInput) []any {
				statuses, _ := json.Marshal(in.Statuses)
				phases, _ := json.Marshal(in.Phases)
				tasks, _ := json.Marshal(in.Tasks)
				return []any{in.Method, statuses, in.Labels, phases, tasks, in.SortOrder}
			},
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type statusRef struct {
	code, name, category string
	active               bool
}

// checkBoard resolves the board's statuses (an inactive one stays when the template already holds it: kept) and checks
// that work can start and finish on it, and that a column has one WIP limit. The statuses stay locked until the
// transaction ends, so none is deleted or changes category in between.
func checkBoard(ctx context.Context, db *database.DB, in *TemplateInput, kept map[string]bool, p *record.Problems) error {
	if p.Has("statuses") {
		return nil
	}
	codes := make([]string, len(in.Statuses))
	for i, s := range in.Statuses {
		codes[i] = strings.ToLower(s.StatusCode)
	}
	rows, err := db.Q(ctx).Query(ctx, `SELECT code, name, category, is_active FROM pm.project_status WHERE lower(code) = ANY($1) AND NOT is_deleted
		ORDER BY id FOR SHARE`, codes)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[string]statusRef{}
	for rows.Next() {
		var r statusRef
		if err := rows.Scan(&r.code, &r.name, &r.category, &r.active); err != nil {
			return err
		}
		found[strings.ToLower(r.code)] = r
	}
	if err := rows.Err(); err != nil {
		return err
	}
	open, done, bad := false, false, false
	limits := map[string]*int{} // lower-case column name → its limit
	for i := range in.Statuses {
		s := &in.Statuses[i]
		key := strings.ToLower(s.StatusCode)
		if key == "" {
			bad = true
			continue
		}
		r, ok := found[key]
		switch {
		case !ok:
			p.Add(record.RowField("statuses", i, "statusCode"), fmt.Sprintf("Status baris %d: Status tugas \"%s\" tidak ditemukan.", i+1, s.StatusCode))
			bad = true
			continue
		case !r.active && !kept[key]:
			p.Add(record.RowField("statuses", i, "statusCode"), fmt.Sprintf("Status baris %d: Status tugas %s nonaktif.", i+1, r.name))
			bad = true
			continue
		}
		s.StatusCode = r.code
		done, open = done || r.category == "done", open || r.category != "done"
		column := columnOf(*s, r.name)
		limit, shared := limits[strings.ToLower(column)]
		if shared && limit != nil && s.WIPLimit != nil && *limit != *s.WIPLimit {
			p.Add(record.RowField("statuses", i, "wipLimit"), fmt.Sprintf("Status baris %d: kolom %s sudah punya batas WIP %d; satu kolom satu batas.", i+1, column, *limit))
		}
		if !shared || limit == nil {
			limits[strings.ToLower(column)] = s.WIPLimit
		}
	}
	if !bad && (!open || !done) {
		p.Add("statuses", "Papan butuh minimal satu status yang belum selesai dan satu status berkategori Selesai.")
	}
	return nil
}

// columnOf is the column a status sits in.
func columnOf(s BoardStatus, statusName string) string {
	if s.ColumnName != nil {
		return *s.ColumnName
	}
	return statusName
}
