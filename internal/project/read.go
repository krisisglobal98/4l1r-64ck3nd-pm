package project

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// live is the filter of a record in use today.
const live = `x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)`

// StatusView is a status as a project copies it.
type StatusView struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Color    string `json:"color"`
}

// Column is a column of the board with the statuses it holds.
type Column struct {
	Name     string       `json:"name"`
	WIPLimit *int         `json:"wipLimit"`
	Statuses []StatusView `json:"statuses"`
}

type TemplateView struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Method      string   `json:"method"`
	Columns     []Column `json:"columns"`
	Labels      []string `json:"labels"`
	Phases      []Phase  `json:"phases"`
	Tasks       []Task   `json:"tasks"`
}

type TypeView struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	TemplateCode *string `json:"templateCode"`
	Fields       []Field `json:"fields"`
}

// ReadRoutes serves what is in use to every signed-in user (the form of a new project, and the project service with its
// service token), whatever their rights on the masters themselves:
//
//	GET /pm/project-types       active kinds in order: [{code, name, description, templateCode, fields: [{key,
//	                            name, kind, options: []}]}]; templateCode is null when its template is not in use
//	GET /pm/project-statuses    active statuses in order: [{code, name, category, color}]
//	GET /pm/project-templates   active templates in order (the first is the default), the board worked out: [{code,
//	                            name, description, method, columns: [{name, wipLimit, statuses: [{code, name, category,
//	                            color}]}], labels: [], phases: [{name, days}], tasks: [{title, kind, phase}]}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/project-types", signedIn(func(ctx context.Context) (any, error) { return types(ctx, db) }))
	mux.Handle("GET /pm/project-statuses", signedIn(func(ctx context.Context) (any, error) { return statuses(ctx, db, live) }))
	mux.Handle("GET /pm/project-templates", signedIn(func(ctx context.Context) (any, error) { return templates(ctx, db) }))
}

func signedIn(read func(context.Context) (any, error)) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		out, err := read(r.Context())
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	})
}

func collect[T any](ctx context.Context, db *database.DB, scan func(pgx.Rows) (T, error), sql string) ([]T, error) {
	rows, err := db.Q(ctx).Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		x, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func types(ctx context.Context, db *database.DB) ([]TypeView, error) {
	return collect(ctx, db, func(rows pgx.Rows) (TypeView, error) {
		var x TypeView
		var raw []byte
		err := rows.Scan(&x.Code, &x.Name, &x.Description, &x.TemplateCode, &raw)
		if err == nil {
			x.Fields, err = fieldsOf(raw)
		}
		return x, err
	}, `SELECT x.code, x.name, x.description, t.code, x.fields FROM pm.project_type x
		LEFT JOIN pm.project_template t ON lower(t.code) = lower(x.template_code) AND `+strings.ReplaceAll(live, "x.", "t.")+`
		WHERE `+live+` ORDER BY `+byOrder("x."))
}

func statuses(ctx context.Context, db *database.DB, where string) ([]StatusView, error) {
	return collect(ctx, db, func(rows pgx.Rows) (StatusView, error) {
		var x StatusView
		return x, rows.Scan(&x.Code, &x.Name, &x.Category, &x.Color)
	}, `SELECT x.code, x.name, x.category, x.color FROM pm.project_status x WHERE `+where+` ORDER BY `+byOrder("x."))
}

func templates(ctx context.Context, db *database.DB) ([]TemplateView, error) {
	// A template keeps a status that was deactivated after it was chosen, so every live row counts here.
	all, err := statuses(ctx, db, `NOT x.is_deleted`)
	if err != nil {
		return nil, err
	}
	byCode := map[string]StatusView{}
	for _, s := range all {
		byCode[strings.ToLower(s.Code)] = s
	}
	return collect(ctx, db, func(rows pgx.Rows) (TemplateView, error) {
		var x TemplateView
		var st, ph, tk []byte
		if err := rows.Scan(&x.Code, &x.Name, &x.Description, &x.Method, &st, &x.Labels, &ph, &tk); err != nil {
			return x, err
		}
		var board []BoardStatus
		err := unmarshal(st, &board, ph, &x.Phases, tk, &x.Tasks)
		x.Columns = columns(board, byCode)
		return x, err
	}, `SELECT x.code, x.name, x.description, x.method, x.statuses, x.labels, x.phases, x.tasks FROM pm.project_template x
		WHERE `+live+` ORDER BY `+byOrder("x."))
}

// columns groups a board's statuses into its columns: a column stands where its first status does.
func columns(board []BoardStatus, byCode map[string]StatusView) []Column {
	out := []Column{}
	at := map[string]int{}
	for _, b := range board {
		s, ok := byCode[strings.ToLower(b.StatusCode)]
		if !ok {
			continue
		}
		name := columnOf(b, s.Name)
		i, ok := at[strings.ToLower(name)]
		if !ok {
			i = len(out)
			at[strings.ToLower(name)] = i
			out = append(out, Column{Name: name})
		}
		out[i].Statuses = append(out[i].Statuses, s)
		if out[i].WIPLimit == nil {
			out[i].WIPLimit = b.WIPLimit
		}
	}
	return out
}
