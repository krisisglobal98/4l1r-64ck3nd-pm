package phone

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// Who keeps which building (decision P10, Tahap 4): the directory's central administrators hold pm.phoneSystem
// (update) and keep every building. A building administrator holds Nomor Ekstensi (update) without it, and keeps the
// buildings their Karyawan is assigned to in Sistem Telepon (a row of Pengelola: one building, or every building of
// the system). They change the extensions and Kontak Layanan of those buildings only, and see their review items and
// correction reports; a Kontak Layanan of every building is the central administrators'.
//
//	GET /pm/phone-directory/my-scope   {central, buildings[{code, name}]} for any signed-in user (ALIR_PHONE_SERVICE
//	                                   filters its report queue with it)

type BuildingRef struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type Scope struct {
	Central   bool          `json:"central"`
	Buildings []BuildingRef `json:"buildings"` // the buildings kept (every building when central: not listed)
	ids       map[string]bool
}

// has reports whether the scope keeps building id (nil: every building, the central administrators' only).
func (s Scope) has(id *string) bool {
	if s.Central {
		return true
	}
	return id != nil && s.ids[*id]
}

// scopeOf is the caller's scope.
func scopeOf(ctx context.Context, db *database.DB) (Scope, error) {
	sc := Scope{Buildings: []BuildingRef{}, ids: map[string]bool{}}
	u, ok := access.UserFrom(ctx)
	if !ok {
		return sc, nil
	}
	if access.Can(u, "pm.phoneSystem", "update") {
		sc.Central = true
		return sc, nil
	}
	if u.Employee == "" {
		return sc, nil
	}
	err := queryEach(ctx, db, `SELECT DISTINCT b.id::text, b.code, b.name FROM pm.phone_system_admin a
		JOIN pm.phone_system s ON s.id = a.phone_system_id AND NOT s.is_deleted AND s.is_active
		JOIN pm.building b ON NOT b.is_deleted AND (b.id = a.building_id OR (a.building_id IS NULL AND (
			b.id IN (SELECT sb.building_id FROM pm.phone_system_building sb WHERE sb.phone_system_id = s.id)
			OR (s.is_default AND NOT EXISTS (SELECT 1 FROM pm.phone_system_building x WHERE x.building_id = b.id)))))
		WHERE a.employee_id::text = $1 ORDER BY b.name`, func(r pgx.Rows) error {
		var id string
		var b BuildingRef
		if err := r.Scan(&id, &b.Code, &b.Name); err != nil {
			return err
		}
		sc.ids[id] = true
		sc.Buildings = append(sc.Buildings, b)
		return nil
	}, u.Employee)
	return sc, err
}

// mayManage refuses a change to a record of building id (nil: every building) outside the caller's scope.
func mayManage(ctx context.Context, db *database.DB, id *string) error {
	sc, err := scopeOf(ctx, db)
	if err != nil || sc.has(id) {
		return err
	}
	msg := "Anda mengelola ekstensi gedung tertentu saja; data ini di luar gedung yang ditugaskan kepada Anda di Sistem Telepon."
	switch {
	case len(sc.Buildings) == 0:
		msg = "Anda belum ditugaskan sebagai pengelola gedung mana pun di Sistem Telepon; minta admin direktori menambahkan Anda sebagai Pengelola."
	case id == nil:
		msg = "Data untuk semua gedung dikelola admin direktori pusat."
	}
	return &apperr.Error{Status: http.StatusForbidden, Code: "OUT_OF_SCOPE", Message: msg}
}

func ScopeRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/phone-directory/my-scope", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		sc, err := scopeOf(r.Context(), db)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, sc)
	}))
}
