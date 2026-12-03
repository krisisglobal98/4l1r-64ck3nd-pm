package phone

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// "Perlu ditinjau" (concept F6, F7): what changed elsewhere and may make the register wrong. Nothing is changed
// automatically, because the telephone stays on its desk when its holder moves; an administrator looks and saves the
// extension (or the exception), which clears the item:
//
//	holder_inactive   a holder is no longer an active Karyawan (resigned, ended)
//	holder_unplaced   a holder no longer holds any active position
//	holder_moved      none of a holder's units is one they had when the extension was last saved (transfer)
//	unheld            an active extension reaches nobody and nothing
//	via_unusable      a "via" Pengecualian Direktori points to an extension that is no longer active
//	pbx_missing       an active extension the latest PBX file of its system does not list (Rekonsiliasi PBX)
//	pbx_unknown       a number of the latest PBX file the register does not have (no building: central administrators)
//
// GET /pm/phone-directory/review?kind=&building=   {counts{kind: n}, items[]} for whoever may change Nomor Ekstensi
// (the list names people who resigned or moved, so readers of the master alone do not get it).

var ReviewKinds = []string{"holder_inactive", "holder_unplaced", "holder_moved", "unheld", "via_unusable", "pbx_missing", "pbx_unknown"}

var reviewLabels = map[string]string{
	"holder_inactive": "Pemegang tidak aktif lagi",
	"holder_unplaced": "Pemegang tidak punya posisi",
	"holder_moved":    "Pemegang pindah unit",
	"unheld":          "Tanpa pemegang",
	"via_unusable":    "Pengecualian ke ekstensi tidak aktif",
	"pbx_missing":     "Tidak ada di PBX",
	"pbx_unknown":     "Ada di PBX, belum di direktori",
}

type ReviewItem struct {
	Kind          string  `json:"kind"`
	Label         string  `json:"label"`
	ExtensionCode *string `json:"extensionCode"`
	Number        *string `json:"number"`
	BuildingCode  *string `json:"buildingCode"`
	BuildingName  *string `json:"buildingName"`
	Floor         *string `json:"floor"`
	EmployeeCode  *string `json:"employeeCode"`
	EmployeeName  *string `json:"employeeName"`
	ExceptionCode *string `json:"exceptionCode"`
	Detail        *string `json:"detail"`
	Since         *string `json:"since"` // YYYY-MM-DD
}

type Review struct {
	Counts map[string]int `json:"counts"`
	Items  []ReviewItem   `json:"items"`
}

func liveAs(a string) string {
	return a + `.is_active AND NOT ` + a + `.is_deleted AND (` + a + `.valid_from IS NULL OR ` + a + `.valid_from <= current_date) AND (` +
		a + `.valid_to IS NULL OR ` + a + `.valid_to >= current_date)`
}

// reviewSQL lists every item; units are named by "name (code)".
var reviewSQL = `
WITH ext AS (
	SELECT x.id, x.code, x.number, x.floor, x.updated_at, x.created_at, b.code AS bcode, b.name AS bname
	FROM pm.phone_extension x JOIN pm.building b ON b.id = x.building_id
	WHERE ` + liveAs("x") + ` AND x.line_status = 'active'
), now_units AS (
	SELECT e.id AS employee_id, array_agg(DISTINCT p.org_unit_id) AS units
	FROM pm.employee e JOIN pm.position p ON (p.holder_employee_id = e.id OR p.acting_employee_id = e.id) AND p.is_active AND NOT p.is_deleted
	GROUP BY e.id
)
SELECT 'holder_inactive', x.code, x.number, x.bcode, x.bname, x.floor, e.code, e.name, NULL::text,
	NULL::text, to_char(coalesce(e.valid_to, e.updated_at::date, e.created_at::date), 'YYYY-MM-DD')
FROM ext x JOIN pm.phone_extension_holder h ON h.phone_extension_id = x.id JOIN pm.employee e ON e.id = h.employee_id
WHERE NOT (` + liveAs("e") + `)
UNION ALL
SELECT 'holder_unplaced', x.code, x.number, x.bcode, x.bname, x.floor, e.code, e.name, NULL, NULL, NULL
FROM ext x JOIN pm.phone_extension_holder h ON h.phone_extension_id = x.id JOIN pm.employee e ON e.id = h.employee_id
LEFT JOIN now_units n ON n.employee_id = e.id
WHERE ` + liveAs("e") + ` AND n.units IS NULL
UNION ALL
SELECT 'holder_moved', x.code, x.number, x.bcode, x.bname, x.floor, e.code, e.name, NULL,
	'Dari ' || coalesce((SELECT string_agg(u.name, ', ' ORDER BY u.name) FROM pm.org_unit u WHERE u.id = ANY(h.unit_ids)), '-') ||
	' ke ' || coalesce((SELECT string_agg(u.name, ', ' ORDER BY u.name) FROM pm.org_unit u WHERE u.id = ANY(n.units)), '-'),
	NULL
FROM ext x JOIN pm.phone_extension_holder h ON h.phone_extension_id = x.id JOIN pm.employee e ON e.id = h.employee_id
JOIN now_units n ON n.employee_id = e.id
WHERE ` + liveAs("e") + ` AND cardinality(h.unit_ids) > 0 AND NOT (h.unit_ids && n.units)
UNION ALL
SELECT 'unheld', x.code, x.number, x.bcode, x.bname, x.floor, NULL, NULL, NULL, NULL, to_char(coalesce(x.updated_at, x.created_at), 'YYYY-MM-DD')
FROM ext x JOIN pm.phone_extension p ON p.id = x.id
WHERE p.org_unit_id IS NULL AND p.service_contact_id IS NULL AND p.meeting_room_id IS NULL AND p.reception_post_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM pm.phone_extension_holder h WHERE h.phone_extension_id = x.id)
UNION ALL
SELECT 'via_unusable', v.code, v.number, b.code, b.name, v.floor, e.code, e.name, d.code,
	'Status ekstensi ' || CASE WHEN v.is_deleted THEN 'dihapus' WHEN v.line_status = 'spare' THEN 'Cadangan'
		WHEN v.line_status = 'inactive' THEN 'Nonaktif' ELSE 'tidak berlaku' END,
	to_char(coalesce(v.deleted_at, v.updated_at, v.created_at), 'YYYY-MM-DD')
FROM pm.directory_exception d JOIN pm.employee e ON e.id = d.employee_id
JOIN pm.phone_extension v ON v.id = d.via_extension_id JOIN pm.building b ON b.id = v.building_id
WHERE ` + liveAs("d") + ` AND ` + inForce("d") + ` AND d.mode = 'via' AND NOT (` + liveAs("v") + ` AND v.line_status = 'active')
UNION ALL
SELECT 'pbx_missing', x.code, x.number, x.bcode, x.bname, x.floor, NULL, NULL, NULL,
	'Tidak ada di file PBX ' || s.name, to_char(up.uploaded_at, 'YYYY-MM-DD')
FROM ext x JOIN pm.phone_extension pe ON pe.id = x.id
JOIN pm.phone_system s ON s.id = coalesce(` + "(SELECT sb.phone_system_id FROM pm.phone_system_building sb WHERE sb.building_id = pe.building_id)" + `,
	(SELECT d.id FROM pm.phone_system d WHERE d.is_default AND NOT d.is_deleted LIMIT 1))
JOIN LATERAL (SELECT u.id, u.uploaded_at FROM pm.phone_pbx_upload u WHERE u.phone_system_id = s.id ORDER BY u.uploaded_at DESC LIMIT 1) up ON true
WHERE NOT EXISTS (SELECT 1 FROM pm.phone_pbx_entry en WHERE en.upload_id = up.id AND en.number = x.number)
UNION ALL
SELECT 'pbx_unknown', NULL, en.number, NULL, NULL, NULL, NULL, NULL, NULL,
	s.name || coalesce(' · nama di PBX: ' || en.pbx_name, ''), to_char(up.uploaded_at, 'YYYY-MM-DD')
FROM pm.phone_system s
JOIN LATERAL (SELECT u.id, u.uploaded_at FROM pm.phone_pbx_upload u WHERE u.phone_system_id = s.id ORDER BY u.uploaded_at DESC LIMIT 1) up ON true
JOIN pm.phone_pbx_entry en ON en.upload_id = up.id
WHERE NOT s.is_deleted AND NOT EXISTS (SELECT 1 FROM pm.phone_extension e WHERE NOT e.is_deleted AND e.line_status <> 'inactive'
	AND e.number = en.number AND ` + effectiveSystem + ` = s.id)`

func ReviewRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/phone-directory/review", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), "pm.phoneExtension", "update"); err != nil {
			return err
		}
		kind, building := r.URL.Query().Get("kind"), r.URL.Query().Get("building")
		if kind != "" && reviewLabels[kind] == "" {
			return apperr.Validation([]apperr.Problem{{Field: "kind", Message: "Jenis tinjauan berisi " + strings.Join(ReviewKinds, ", ") + "."}})
		}
		sc, err := scopeOf(r.Context(), db)
		if err != nil {
			return err
		}
		mine := map[string]bool{}
		for _, b := range sc.Buildings {
			mine[strings.ToLower(b.Code)] = true
		}
		out := Review{Counts: map[string]int{}, Items: []ReviewItem{}}
		for _, k := range ReviewKinds {
			out.Counts[k] = 0
		}
		err = queryEach(r.Context(), db, `SELECT * FROM (`+reviewSQL+`) t ORDER BY 5, 3, 8`, func(rows pgx.Rows) error {
			var it ReviewItem
			if err := rows.Scan(&it.Kind, &it.ExtensionCode, &it.Number, &it.BuildingCode, &it.BuildingName, &it.Floor, &it.EmployeeCode,
				&it.EmployeeName, &it.ExceptionCode, &it.Detail, &it.Since); err != nil {
				return err
			}
			if building != "" && (it.BuildingCode == nil || !strings.EqualFold(*it.BuildingCode, building)) {
				return nil
			}
			if !sc.Central && (it.BuildingCode == nil || !mine[strings.ToLower(*it.BuildingCode)]) {
				return nil // a building administrator sees the items of their buildings
			}
			out.Counts[it.Kind]++
			if kind == "" || kind == it.Kind {
				it.Label = reviewLabels[it.Kind]
				out.Items = append(out.Items, it)
			}
			return nil
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
