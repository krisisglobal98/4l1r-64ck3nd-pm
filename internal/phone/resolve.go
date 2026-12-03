package phone

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// POST /pm/phone-directory/resolve   {items:[{kind, code, positionCode?}]} (at most 200)
//
// What the favourites an account keeps in ALIR_PHONE_SERVICE reach today, in one call: the current result row of each
// (Found), or, for a person no longer in the directory (resigned, moved out, hidden), the one who holds the position
// they held when kept (Replacement), so the page can offer "ganti dengan …" (concept §7, F7). Nothing is said of why
// a person is gone: a hidden person looks the same as one who left.

const MaxResolve = 200

type ResolveItem struct {
	Kind         string `json:"kind"`
	Code         string `json:"code"`
	PositionCode string `json:"positionCode,omitempty"`
}

type Resolved struct {
	Kind        string `json:"kind"`
	Code        string `json:"code"`
	Found       bool   `json:"found"`
	Hit         *Hit   `json:"hit"`
	Replacement *Hit   `json:"replacement"`
}

func resolveRoute(mux *http.ServeMux, db *database.DB, h func(string, func(http.ResponseWriter, *http.Request, *model, *dirPerson) error)) {
	h("POST /pm/phone-directory/resolve", func(w http.ResponseWriter, r *http.Request, m *model, _ *dirPerson) error {
		body, err := httpx.DecodeObject(r)
		if err != nil {
			return err
		}
		raw, ok := body["items"].([]any)
		if !ok {
			return apperr.Validation([]apperr.Problem{{Field: "items", Message: "Isi berupa daftar {kind, code}."}})
		}
		if len(raw) > MaxResolve {
			return apperr.Validation([]apperr.Problem{{Field: "items", Message: fmt.Sprintf("Paling banyak %d butir sekali minta.", MaxResolve)}})
		}
		out := make([]Resolved, 0, len(raw))
		for _, x := range raw {
			it, _ := x.(map[string]any)
			kind, _ := it["kind"].(string)
			code, _ := it["code"].(string)
			pos, _ := it["positionCode"].(string)
			res, err := m.resolve(r.Context(), db, ResolveItem{Kind: kind, Code: code, PositionCode: pos})
			if err != nil {
				return err
			}
			out = append(out, res)
		}
		return httpx.JSON(w, http.StatusOK, out)
	})
}

func (m *model) resolve(ctx context.Context, db *database.DB, it ResolveItem) (Resolved, error) {
	res := Resolved{Kind: it.Kind, Code: it.Code}
	found := func(h Hit) (Resolved, error) {
		res.Found, res.Hit = true, &h
		return res, nil
	}
	switch it.Kind {
	case "person":
		if p := m.personByCode(it.Code); p.visible() {
			return found(m.personHit(p))
		}
		if it.PositionCode == "" {
			return res, nil
		}
		var holder, acting *string
		err := db.Q(ctx).QueryRow(ctx, `SELECT holder_employee_id::text, acting_employee_id::text FROM pm.position
			WHERE lower(code) = lower($1) AND is_active AND NOT is_deleted`, it.PositionCode).Scan(&holder, &acting)
		if errors.Is(err, pgx.ErrNoRows) {
			return res, nil
		}
		if err != nil {
			return res, err
		}
		for _, id := range []*string{holder, acting} {
			if id == nil {
				continue
			}
			if p := m.people[*id]; p.visible() && !strings.EqualFold(p.Code, it.Code) {
				h := m.personHit(p)
				res.Replacement = &h
				break
			}
		}
	case "unit":
		if u := m.unitByCode(it.Code); u != nil {
			return found(m.unitHit(u))
		}
	case "service":
		for _, s := range m.services {
			if strings.EqualFold(s.Code, it.Code) {
				return found(m.serviceHit(s))
			}
		}
	case "extension":
		for _, x := range m.exts {
			if strings.EqualFold(x.Code, it.Code) && x.shows() {
				return found(m.extensionHit(x))
			}
		}
	}
	return res, nil
}
