package ticketsupport

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// live is the filter of a record in use today.
const live = `x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)`

type Person struct {
	ID          string `json:"id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Coordinator bool   `json:"coordinator"`
}

type TeamView struct {
	Code              string   `json:"code"`
	Name              string   `json:"name"`
	CategoryCodes     []string `json:"categoryCodes"`
	WorkLocationCodes []string `json:"workLocationCodes"`
	Central           bool     `json:"central"`
	UnitCode          *string  `json:"unitCode"`
	Members           []Person `json:"members"`
}

// ReadRoutes serves what is in use to every signed-in user (the reporter's form, the desk, and the ticket service
// with its service token), whatever their rights on the masters themselves:
//
//	GET /pm/ticket-categories    active categories, each top-level one followed by its subcategories (a subcategory
//	                             of an inactive category is left out): [{code, name, description, parentCode, kind,
//	                             moduleKey, approval, confidential, priorityCode, responseMinutes, resolveMinutes,
//	                             fields, sortOrder}]
//	GET /pm/ticket-priorities    active priorities by rank: [{code, name, rank, color, responseMinutes, resolveMinutes,
//	                             aroundClock, warnPercent, escalate1Minutes, escalate2Minutes, matrixCells}]
//	GET /pm/ticket-teams         active teams, the central ones first: [{code, name, categoryCodes, workLocationCodes,
//	                             central, unitCode, members: [{id, code, name, coordinator}]}]; members are the
//	                             Karyawan (id is the employee id the token's emp claim carries), inactive ones left out
//	GET /pm/ticket-resolutions   active resolution codes in order: [{code, name, outcome}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/ticket-categories", signedIn(func(ctx context.Context) (any, error) { return categories(ctx, db) }))
	mux.Handle("GET /pm/ticket-priorities", signedIn(func(ctx context.Context) (any, error) { return priorities(ctx, db) }))
	mux.Handle("GET /pm/ticket-teams", signedIn(func(ctx context.Context) (any, error) { return Teams(ctx, db) }))
	mux.Handle("GET /pm/ticket-resolutions", signedIn(func(ctx context.Context) (any, error) { return resolutions(ctx, db) }))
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

func categories(ctx context.Context, db *database.DB) ([]any, error) {
	type item struct {
		Code            string          `json:"code"`
		Name            string          `json:"name"`
		Description     *string         `json:"description"`
		ParentCode      *string         `json:"parentCode"`
		Kind            string          `json:"kind"`
		ModuleKey       *string         `json:"moduleKey"`
		Approval        string          `json:"approval"`
		Confidential    bool            `json:"confidential"`
		PriorityCode    *string         `json:"priorityCode"`
		ResponseMinutes *int            `json:"responseMinutes"`
		ResolveMinutes  *int            `json:"resolveMinutes"`
		Fields          json.RawMessage `json:"fields"`
		SortOrder       int             `json:"sortOrder"`
	}
	return collect(ctx, db, func(rows pgx.Rows) (any, error) {
		var x item
		var fields []byte
		err := rows.Scan(&x.Code, &x.Name, &x.Description, &x.ParentCode, &x.Kind, &x.ModuleKey, &x.Approval, &x.Confidential, &x.PriorityCode,
			&x.ResponseMinutes, &x.ResolveMinutes, &fields, &x.SortOrder)
		x.Fields = fields
		return x, err
	}, `SELECT x.code, x.name, x.description, x.parent_code, x.kind, x.module_key, x.approval, x.confidential, x.priority_code,
		x.response_minutes, x.resolve_minutes, x.fields, x.sort_order
		FROM pm.ticket_category x LEFT JOIN pm.ticket_category p ON lower(p.code) = lower(x.parent_code) AND NOT p.is_deleted
		WHERE `+live+` AND (x.parent_code IS NULL OR (p.is_active AND (p.valid_from IS NULL OR p.valid_from <= current_date)
			AND (p.valid_to IS NULL OR p.valid_to >= current_date)))
		ORDER BY coalesce(p.sort_order, x.sort_order), lower(coalesce(x.parent_code, x.code)), x.parent_code IS NOT NULL, x.sort_order, lower(x.name)`)
}

func priorities(ctx context.Context, db *database.DB) ([]any, error) {
	type item struct {
		Code             string   `json:"code"`
		Name             string   `json:"name"`
		Rank             int      `json:"rank"`
		Color            string   `json:"color"`
		ResponseMinutes  int      `json:"responseMinutes"`
		ResolveMinutes   int      `json:"resolveMinutes"`
		AroundClock      bool     `json:"aroundClock"`
		WarnPercent      int      `json:"warnPercent"`
		Escalate1Minutes *int     `json:"escalate1Minutes"`
		Escalate2Minutes *int     `json:"escalate2Minutes"`
		MatrixCells      []string `json:"matrixCells"`
	}
	return collect(ctx, db, func(rows pgx.Rows) (any, error) {
		var x item
		var rank, warn int16
		err := rows.Scan(&x.Code, &x.Name, &rank, &x.Color, &x.ResponseMinutes, &x.ResolveMinutes, &x.AroundClock, &warn, &x.Escalate1Minutes,
			&x.Escalate2Minutes, &x.MatrixCells)
		x.Rank, x.WarnPercent, x.MatrixCells = int(rank), int(warn), nonNil(x.MatrixCells)
		return x, err
	}, `SELECT x.code, x.name, x.rank, x.color, x.response_minutes, x.resolve_minutes, x.around_clock, x.warn_percent, x.escalate1_minutes,
		x.escalate2_minutes, x.matrix_cells FROM pm.ticket_priority x WHERE `+live+` ORDER BY x.rank`)
}

// Teams are the active teams with their members.
func Teams(ctx context.Context, db *database.DB) ([]TeamView, error) {
	return collect(ctx, db, func(rows pgx.Rows) (TeamView, error) {
		var x TeamView
		var ids, codes, names []string
		var coordinators []bool
		err := rows.Scan(&x.Code, &x.Name, &x.CategoryCodes, &x.WorkLocationCodes, &x.Central, &x.UnitCode, &ids, &codes, &names, &coordinators)
		x.CategoryCodes, x.WorkLocationCodes, x.Members = nonNil(x.CategoryCodes), nonNil(x.WorkLocationCodes), []Person{}
		for i := range ids {
			x.Members = append(x.Members, Person{ID: ids[i], Code: codes[i], Name: names[i], Coordinator: coordinators[i]})
		}
		return x, err
	}, `SELECT x.code, x.name, x.category_codes, x.work_location_codes, x.central, x.unit_code,
		coalesce(array_agg(e.id::text ORDER BY m.n) FILTER (WHERE e.id IS NOT NULL), '{}'),
		coalesce(array_agg(e.code ORDER BY m.n) FILTER (WHERE e.id IS NOT NULL), '{}'),
		coalesce(array_agg(e.name ORDER BY m.n) FILTER (WHERE e.id IS NOT NULL), '{}'),
		coalesce(array_agg(EXISTS (SELECT 1 FROM unnest(x.coordinator_codes) c WHERE lower(c) = lower(e.code)) ORDER BY m.n) FILTER (WHERE e.id IS NOT NULL), '{}')
		FROM pm.ticket_team x
		LEFT JOIN LATERAL unnest(x.member_codes) WITH ORDINALITY AS m(code, n) ON true
		LEFT JOIN pm.employee e ON lower(e.code) = lower(m.code) AND e.is_active AND NOT e.is_deleted
		WHERE `+live+` GROUP BY x.id ORDER BY x.central DESC, lower(x.name)`)
}

func resolutions(ctx context.Context, db *database.DB) ([]any, error) {
	type item struct {
		Code    string `json:"code"`
		Name    string `json:"name"`
		Outcome string `json:"outcome"`
	}
	return collect(ctx, db, func(rows pgx.Rows) (any, error) {
		var x item
		return x, rows.Scan(&x.Code, &x.Name, &x.Outcome)
	}, `SELECT x.code, x.name, x.outcome FROM pm.ticket_resolution x WHERE `+live+` ORDER BY x.sort_order, lower(x.name)`)
}
