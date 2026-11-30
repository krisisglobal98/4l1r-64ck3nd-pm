// Package orgctx places the caller in the organisation, for modules that show or hide by unit (the calendar): the
// units they work in (positions they hold or act in), the units they head (head positions) with every unit below,
// the units of their organisation scope in the Authentication service, and their Grup Kalender. It reads the claims
// emp (Karyawan id) and ou (deepest scope unit code) of the caller's token; every signed-in user may ask.
//
//	GET /pm/org/me     the caller's place
//	GET /pm/org/units  the active units of the tree, for filters (code, name, parent, level)
//	GET /pm/org/people?unit=CODE | group=CODE   the employees working in a unit and below (positions held or acting),
//	                   or the members of a Grup Kalender: to invite them at once
package orgctx

import (
	"context"
	"net/http"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

type Employee struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Place is where the caller stands. Unit lists hold codes.
type Place struct {
	Employee *Employee `json:"employee"` // nil for an account without an employee
	// Units are the units of the positions the person holds or acts in; MemberOf adds every unit above them (an event
	// of a department reaches its divisions).
	Units    []string `json:"units"`
	MemberOf []string `json:"memberOf"`
	// Heads are the units the person heads (a head position, held or acting); Manages adds every unit below them.
	Heads   []string `json:"heads"`
	Manages []string `json:"manages"`
	// Scope is the organisation scope of the account (claim ou) with every unit below it; ScopeAll: every unit.
	Scope    []string `json:"scope"`
	ScopeAll bool     `json:"scopeAll"`
	Groups   []string `json:"groups"` // Grup Kalender codes
	// GroupList names them, for forms.
	GroupList []Named `json:"groupList"`
}

type Named struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// live is the condition of a usable row of a master table with alias a.
func live(a string) string {
	return a + `.is_active AND NOT ` + a + `.is_deleted AND (` + a + `.valid_from IS NULL OR ` + a + `.valid_from <= current_date) AND (` +
		a + `.valid_to IS NULL OR ` + a + `.valid_to >= current_date)`
}

func codes(ctx context.Context, db *database.DB, sql string, args ...any) ([]string, error) {
	rows, err := db.Q(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Of places the user (by their token's claims).
func Of(ctx context.Context, db *database.DB, u access.User) (Place, error) {
	p := Place{Units: []string{}, MemberOf: []string{}, Heads: []string{}, Manages: []string{}, Scope: []string{}, Groups: []string{}, GroupList: []Named{}}
	var err error
	if u.Employee != "" {
		var e Employee
		if err := db.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.employee WHERE id = $1 AND NOT is_deleted`, u.Employee).Scan(&e.Code, &e.Name); err == nil {
			p.Employee = &e
		}
	}
	if p.Employee != nil {
		mine := `SELECT x.org_unit_id, x.is_head FROM pm.position x WHERE (x.holder_employee_id = $1 OR x.acting_employee_id = $1) AND ` + live("x")
		if p.Units, err = codes(ctx, db, `SELECT DISTINCT u.code FROM (`+mine+`) m JOIN pm.org_unit u ON u.id = m.org_unit_id ORDER BY 1`, u.Employee); err != nil {
			return p, err
		}
		if p.MemberOf, err = codes(ctx, db, `WITH RECURSIVE up AS (SELECT m.org_unit_id AS id, 0 AS d FROM (`+mine+`) m
			UNION ALL SELECT u.parent_id, up.d + 1 FROM pm.org_unit u JOIN up ON u.id = up.id WHERE u.parent_id IS NOT NULL AND up.d < 50)
			SELECT DISTINCT u.code FROM up JOIN pm.org_unit u ON u.id = up.id ORDER BY 1`, u.Employee); err != nil {
			return p, err
		}
		if p.Heads, err = codes(ctx, db, `SELECT DISTINCT u.code FROM (`+mine+`) m JOIN pm.org_unit u ON u.id = m.org_unit_id WHERE m.is_head ORDER BY 1`, u.Employee); err != nil {
			return p, err
		}
		if p.Manages, err = codes(ctx, db, `WITH RECURSIVE down AS (SELECT m.org_unit_id AS id, 0 AS d FROM (`+mine+`) m WHERE m.is_head
			UNION ALL SELECT u.id, down.d + 1 FROM pm.org_unit u JOIN down ON u.parent_id = down.id WHERE NOT u.is_deleted AND down.d < 50)
			SELECT DISTINCT u.code FROM down JOIN pm.org_unit u ON u.id = down.id ORDER BY 1`, u.Employee); err != nil {
			return p, err
		}
		rows, err := db.Q(ctx).Query(ctx, `SELECT g.code, g.name FROM pm.calendar_group g JOIN pm.calendar_group_member m ON m.calendar_group_id = g.id
			WHERE m.employee_id = $1 AND `+live("g")+` ORDER BY lower(g.name)`, u.Employee)
		if err != nil {
			return p, err
		}
		for rows.Next() {
			var n Named
			if err := rows.Scan(&n.Code, &n.Name); err != nil {
				rows.Close()
				return p, err
			}
			p.Groups, p.GroupList = append(p.Groups, n.Code), append(p.GroupList, n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return p, err
		}
	}
	switch u.OrgScope {
	case "":
	case "*":
		p.ScopeAll = true
	default:
		if p.Scope, err = codes(ctx, db, `WITH RECURSIVE down AS (SELECT id, 0 AS d FROM pm.org_unit WHERE lower(code) = lower($1) AND NOT is_deleted
			UNION ALL SELECT u.id, down.d + 1 FROM pm.org_unit u JOIN down ON u.parent_id = down.id WHERE NOT u.is_deleted AND down.d < 50)
			SELECT DISTINCT u.code FROM down JOIN pm.org_unit u ON u.id = down.id ORDER BY 1`, u.OrgScope); err != nil {
			return p, err
		}
	}
	return p, nil
}

type Unit struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	ParentCode *string `json:"parentCode"`
	LevelCode  string  `json:"levelCode"`
	LevelName  string  `json:"levelName"`
	LevelRank  int     `json:"levelRank"`
}

func signedIn(r *http.Request) (access.User, error) {
	u, ok := access.UserFrom(r.Context())
	if !ok {
		return u, &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
	}
	return u, nil
}

func Routes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/org/me", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := signedIn(r)
		if err != nil {
			return err
		}
		p, err := Of(r.Context(), db, u)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, p)
	}))
	mux.Handle("GET /pm/org/people", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := signedIn(r); err != nil {
			return err
		}
		unit, group := r.URL.Query().Get("unit"), r.URL.Query().Get("group")
		if (unit == "") == (group == "") || len(unit) > 40 || len(group) > 40 {
			return apperr.Validation([]apperr.Problem{{Field: "unit", Message: "Sebutkan satu unit atau satu grup."}})
		}
		q := `WITH RECURSIVE down AS (SELECT id, 0 AS d FROM pm.org_unit WHERE lower(code) = lower($1) AND NOT is_deleted
				UNION ALL SELECT u.id, down.d + 1 FROM pm.org_unit u JOIN down ON u.parent_id = down.id WHERE NOT u.is_deleted AND down.d < 50)
			SELECT DISTINCT e.code, e.name FROM pm.position x JOIN down ON down.id = x.org_unit_id
			JOIN pm.employee e ON e.id IN (x.holder_employee_id, x.acting_employee_id) WHERE ` + live("x") + ` AND ` + live("e") + ` ORDER BY 2`
		arg := unit
		if group != "" {
			q = `SELECT e.code, e.name FROM pm.calendar_group g JOIN pm.calendar_group_member m ON m.calendar_group_id = g.id
				JOIN pm.employee e ON e.id = m.employee_id WHERE lower(g.code) = lower($1) AND ` + live("g") + ` AND ` + live("e") + ` ORDER BY m.seq`
			arg = group
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), q, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Employee{}
		for rows.Next() {
			var e Employee
			if err := rows.Scan(&e.Code, &e.Name); err != nil {
				return err
			}
			out = append(out, e)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("GET /pm/org/units", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := signedIn(r); err != nil {
			return err
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT u.code, u.name, pu.code, l.code, l.name, l.rank FROM pm.org_unit u
			JOIN pm.org_level l ON l.id = u.org_level_id LEFT JOIN pm.org_unit pu ON pu.id = u.parent_id
			WHERE `+live("u")+` ORDER BY l.rank, lower(u.name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Unit{}
		for rows.Next() {
			var x Unit
			if err := rows.Scan(&x.Code, &x.Name, &x.ParentCode, &x.LevelCode, &x.LevelName, &x.LevelRank); err != nil {
				return err
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
