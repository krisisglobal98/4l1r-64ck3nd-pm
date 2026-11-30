// Package agendatype is the master "Jenis Agenda" (Kalender Perusahaan, menu pm.agendaType): the kinds of calendar
// events — Rapat, Training, Workshop, Town Hall, Kegiatan HR, … — with the colour and icon the calendar draws them in.
// A restricted kind (agenda HR, acara resmi perusahaan) is used only by whoever manages company agendas
// (calendar.agenda); the calendar service checks it.
package agendatype

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Colors of the calendar's palette and Icons the pages can draw, in form order.
var (
	Colors = []string{"blue", "green", "orange", "red", "purple", "teal", "yellow", "gray"}
	Icons  = []string{"calendar", "people", "presentation", "training", "flag", "building", "star", "megaphone", "heart", "car"}
)

// ColorLabels and IconLabels name them as the form and the Excel template show them.
var (
	ColorLabels = map[string]string{"blue": "Biru", "green": "Hijau", "orange": "Oranye", "red": "Merah", "purple": "Ungu", "teal": "Toska",
		"yellow": "Kuning", "gray": "Abu-abu"}
	IconLabels = map[string]string{"calendar": "Kalender", "people": "Rapat / orang", "presentation": "Presentasi", "training": "Pelatihan",
		"flag": "Target / milestone", "building": "Perusahaan", "star": "Acara penting", "megaphone": "Pengumuman", "heart": "Kegiatan sosial", "car": "Perjalanan"}
)

type AgendaType struct {
	record.Base
	Color      string `json:"color"`
	Icon       string `json:"icon"`
	Restricted bool   `json:"restricted"`
	// CreatorRoles: Auth role codes that may create events of the type, as the form writes them ("hrd, sekretaris");
	// empty = every calendar user. Approval: none | required (published beyond the owner, it waits for approval).
	CreatorRoles string `json:"creatorRoles"`
	Approval     string `json:"approval"`
	roles        []string
}

type Input struct {
	record.Input
	Color        string
	Icon         string
	Restricted   bool
	CreatorRoles []string
	Approval     string
}

// Approvals of an agenda type.
var Approvals = []string{"none", "required"}

var roleCode = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// MaxCreatorRoles is the most roles one agenda type names.
const MaxCreatorRoles = 20

// parseRoles reads role codes from "a, b" or a list.
func parseRoles(v record.Values, p *record.Problems) []string {
	var raw []string
	switch x := v["creatorRoles"].(type) {
	case nil:
	case string:
		raw = strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
	case []any:
		for _, y := range x {
			if s, ok := y.(string); ok {
				raw = append(raw, s)
			} else {
				p.Add("creatorRoles", "Peran pembuat berupa kode peran, mis. hrd, sekretaris.")
				return nil
			}
		}
	default:
		p.Add("creatorRoles", "Peran pembuat berupa kode peran, mis. hrd, sekretaris.")
		return nil
	}
	out := []string{}
	for _, r := range raw {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" || slices.Contains(out, r) {
			continue
		}
		if len(r) > 40 || !roleCode.MatchString(r) {
			p.Add("creatorRoles", fmt.Sprintf("\"%s\" bukan kode peran; pakai kode di Peran & Hak Akses, mis. hrd.", r))
			return nil
		}
		out = append(out, r)
	}
	if len(out) > MaxCreatorRoles {
		p.Add("creatorRoles", fmt.Sprintf("Paling banyak %d peran pembuat.", MaxCreatorRoles))
	}
	return out
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Color = record.ChoiceOr(v, "color", "Warna", Colors, "blue", &p)
	in.Icon = record.ChoiceOr(v, "icon", "Ikon", Icons, "calendar", &p)
	in.Restricted = record.Bool(v, "restricted", "Khusus pengelola agenda", false, &p)
	in.CreatorRoles = parseRoles(v, &p)
	in.Approval = record.ChoiceOr(v, "approval", "Persetujuan", Approvals, "none", &p)
	return in, p
}

func values(x AgendaType) record.Values {
	v := record.ValuesOf(x.Base)
	v["color"], v["icon"], v["restricted"], v["creatorRoles"], v["approval"] = x.Color, x.Icon, x.Restricted, x.CreatorRoles, x.Approval
	return v
}

var cols = []string{"color", "icon", "restricted", "creator_roles", "approval"}

func scan(row pgx.Row) (AgendaType, error) {
	var x AgendaType
	err := x.Scan(row, &x.Color, &x.Icon, &x.Restricted, &x.roles, &x.Approval)
	if x.roles == nil {
		x.roles = []string{}
	}
	x.CreatorRoles = strings.Join(x.roles, ", ")
	return x, err
}

func New(db *database.DB) *master.Service[AgendaType, Input] {
	return &master.Service[AgendaType, Input]{
		Spec: master.Spec[AgendaType, Input]{
			Menu: "pm.agendaType", Table: "agenda_type", Noun: "Jenis agenda", Import: importSpec(),
			Base: func(x *AgendaType) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *AgendaType, p record.Problems) (record.Problems, error) {
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "agenda_type", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Jenis agenda %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[AgendaType, Input]{DB: db, Table: "agenda_type", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				if in.CreatorRoles == nil {
					in.CreatorRoles = []string{}
				}
				return []any{in.Color, in.Icon, in.Restricted, in.CreatorRoles, in.Approval}
			},
			Order: "lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// ReadRoutes serves the agenda types in use to every signed-in user (the calendar's event form and the calendar
// service), whatever their rights on the master itself:
//
//	GET /pm/agenda-types   active types valid today, by name: [{code, name, color, icon, restricted, creatorRoles, approval}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/agenda-types", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		type item struct {
			Code         string   `json:"code"`
			Name         string   `json:"name"`
			Color        string   `json:"color"`
			Icon         string   `json:"icon"`
			Restricted   bool     `json:"restricted"`
			CreatorRoles []string `json:"creatorRoles"`
			Approval     string   `json:"approval"`
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT code, name, color, icon, restricted, creator_roles, approval FROM pm.agenda_type
			WHERE is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)
			ORDER BY lower(name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []item{}
		for rows.Next() {
			var x item
			if err := rows.Scan(&x.Code, &x.Name, &x.Color, &x.Icon, &x.Restricted, &x.CreatorRoles, &x.Approval); err != nil {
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
