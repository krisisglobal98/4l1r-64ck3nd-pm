package phone

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// GET /pm/phone-directory/quality?days=30   (menu phone.report, read)
//
// The directory's data quality (concept §12), from the register and the people it reaches:
//
//	reachable  active people in the directory with a way to be called (own extension, via another, their unit's)
//	own        of them, with an extension of their own (a picture, not a target: not everyone needs a desk phone)
//	buildings  per building: extensions active / spare / inactive, without holder, people whose own line is there
//	units      per unit: people, reachable, own, whether the unit has a line of its own
//	noPath     people with no way but the main number (at most 200, by name)
//	changes    changes of extensions in the last N days by source (manual, excel, report, pbx)
//
// Hidden people are counted (they exist) but never named. Freshness of verification, correction reports and searches
// without a result are ALIR_PHONE_SERVICE's.

type Coverage struct {
	People    int `json:"people"`
	Reachable int `json:"reachable"`
	Own       int `json:"own"`
}

type BuildingQuality struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Active   int    `json:"active"`
	Spare    int    `json:"spare"`
	Inactive int    `json:"inactive"`
	Unheld   int    `json:"unheld"`
	People   int    `json:"people"` // people whose own primary line is here
}

type UnitQuality struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	ParentCode string `json:"parentCode,omitempty"`
	Coverage
	HasLine bool `json:"hasLine"`
}

type PersonRef struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	JobTitle string `json:"jobTitle"`
	UnitName string `json:"unitName"`
}

type Quality struct {
	Coverage
	Hidden        int               `json:"hidden"`
	Units         int               `json:"units"`
	UnitsWithLine int               `json:"unitsWithLine"`
	Buildings     []BuildingQuality `json:"buildings"`
	UnitRows      []UnitQuality     `json:"unitRows"`
	NoPath        []PersonRef       `json:"noPath"`
	NoPathTotal   int               `json:"noPathTotal"`
	Days          int               `json:"days"`
	Changes       map[string]int    `json:"changes"` // source → count
}

func QualityRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/phone-directory/quality", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), "phone.report", "read"); err != nil {
			return err
		}
		days := 30
		if s := r.URL.Query().Get("days"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > 366 {
				return apperr.Validation([]apperr.Problem{{Field: "days", Message: "Periode berisi 1–366 hari."}})
			}
			days = n
		}
		m, err := loadModel(r.Context(), db)
		if err != nil {
			return err
		}
		q := Quality{Days: days, Buildings: []BuildingQuality{}, UnitRows: []UnitQuality{}, NoPath: []PersonRef{}, Changes: map[string]int{}}
		units := map[string]*UnitQuality{}
		for _, u := range m.units {
			row := &UnitQuality{Code: u.Code, Name: u.Name, HasLine: len(u.lines) > 0}
			if u.Parent != nil && m.units[*u.Parent] != nil {
				row.ParentCode = m.units[*u.Parent].Code
			}
			units[u.ID] = row
			q.Units++
			if row.HasLine {
				q.UnitsWithLine++
			}
		}
		perBuilding := map[string]int{}
		for _, p := range sortedPeople(m) {
			q.People++
			if p.Mode == "hidden" {
				q.Hidden++
			}
			how := m.reach(p).How
			reach := how == "own" || how == "via" || how == "unit"
			own := len(p.own) > 0
			if reach {
				q.Reachable++
			}
			if own {
				q.Own++
				perBuilding[p.own[0].Building.ID]++
			}
			seen := map[string]bool{}
			for _, role := range p.Roles {
				row := units[role.Unit.ID]
				if row == nil || seen[role.Unit.ID] {
					continue
				}
				seen[role.Unit.ID] = true
				row.People++
				if reach {
					row.Reachable++
				}
				if own {
					row.Own++
				}
			}
			if !reach && p.Mode != "hidden" {
				q.NoPathTotal++
				if len(q.NoPath) < 200 {
					ref := PersonRef{Code: p.Code, Name: p.Name}
					if len(p.Roles) > 0 {
						ref.JobTitle, ref.UnitName = p.Roles[0].JobTitle, p.Roles[0].Unit.Name
					}
					q.NoPath = append(q.NoPath, ref)
				}
			}
		}
		for _, u := range units {
			q.UnitRows = append(q.UnitRows, *u)
		}
		sort.Slice(q.UnitRows, func(i, j int) bool { return strings.ToLower(q.UnitRows[i].Name) < strings.ToLower(q.UnitRows[j].Name) })

		byCode := map[string]*BuildingQuality{}
		for _, b := range sortedBuildings(m) {
			row := &BuildingQuality{Code: b.Code, Name: b.Name, People: perBuilding[b.ID]}
			byCode[b.ID] = row
		}
		err = queryEach(r.Context(), db, `SELECT x.building_id::text, x.line_status, count(*),
			count(*) FILTER (WHERE x.line_status = 'active' AND x.org_unit_id IS NULL AND x.service_contact_id IS NULL AND x.meeting_room_id IS NULL
				AND x.reception_post_id IS NULL AND NOT EXISTS (SELECT 1 FROM pm.phone_extension_holder h WHERE h.phone_extension_id = x.id))
			FROM pm.phone_extension x WHERE NOT x.is_deleted GROUP BY 1, 2`, func(rows pgx.Rows) error {
			var b, status string
			var n, unheld int
			if err := rows.Scan(&b, &status, &n, &unheld); err != nil {
				return err
			}
			row := byCode[b]
			if row == nil {
				return nil
			}
			switch status {
			case "active":
				row.Active += n
			case "spare":
				row.Spare += n
			case "inactive":
				row.Inactive += n
			}
			row.Unheld += unheld
			return nil
		})
		if err != nil {
			return err
		}
		for _, b := range sortedBuildings(m) {
			q.Buildings = append(q.Buildings, *byCode[b.ID])
		}
		err = queryEach(r.Context(), db, `SELECT source, count(*) FROM pm.phone_extension_event WHERE at > now() - make_interval(days => $1) GROUP BY 1`,
			func(rows pgx.Rows) error {
				var src string
				var n int
				if err := rows.Scan(&src, &n); err != nil {
					return err
				}
				q.Changes[src] = n
				return nil
			}, days)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, q)
	}))
}
