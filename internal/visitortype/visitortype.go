// Package visitortype is the master "Jenis Tamu" (Buku Tamu, menu pm.visitorType): the kinds of visitors — vendor,
// customer, auditor, regulator, contractor, … — with the rules each brings to the desk: whether an identity document is
// seen, whether the visitor's company must be filled, whether the visitor may walk alone, and how many days a pass
// lasts. Visits live in the Buku Tamu service (ALIR_MVISIT_SERVICE), which reads the kinds at GET /pm/visitor-types.
package visitortype

import (
	"context"
	"fmt"
	"net/http"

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

// Origins: external visitors have no ALIR account; internal ones are employees from another place of the company.
var Origins = []string{"external", "internal"}

// Colors of the badge and the board (the calendar's palette).
var Colors = []string{"blue", "green", "orange", "red", "purple", "teal", "yellow", "gray"}

// Labels as the form and the Excel template show them.
var (
	OriginLabels = map[string]string{"external": "Eksternal", "internal": "Internal (karyawan lokasi lain)"}
	ColorLabels  = map[string]string{"blue": "Biru", "green": "Hijau", "orange": "Oranye", "red": "Merah", "purple": "Ungu", "teal": "Toska",
		"yellow": "Kuning", "gray": "Abu-abu"}
)

// MaxPassDays is the longest pass (a contractor's job of several weeks gets a new visit after it).
const MaxPassDays = 31

type VisitorType struct {
	record.Base
	Origin          string `json:"origin"`
	Color           string `json:"color"`
	CheckIdentity   bool   `json:"checkIdentity"`
	CompanyRequired bool   `json:"companyRequired"`
	EscortRequired  bool   `json:"escortRequired"`
	PassDays        int    `json:"passDays"`
}

type Input struct {
	record.Input
	Origin          string
	Color           string
	CheckIdentity   bool
	CompanyRequired bool
	EscortRequired  bool
	PassDays        int
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Origin = record.ChoiceOr(v, "origin", "Asal tamu", Origins, "external", &p)
	in.Color = record.ChoiceOr(v, "color", "Warna", Colors, "blue", &p)
	in.CheckIdentity = record.Bool(v, "checkIdentity", "Periksa identitas", in.Origin == "external", &p)
	in.CompanyRequired = record.Bool(v, "companyRequired", "Perusahaan wajib diisi", false, &p)
	in.EscortRequired = record.Bool(v, "escortRequired", "Wajib didampingi", false, &p)
	in.PassDays = 1
	if d := record.OptionalInt(v, "passDays", "Masa berlaku pass", 1, &p); d != nil && !p.Has("passDays") {
		if *d > MaxPassDays {
			p.Add("passDays", fmt.Sprintf("Masa berlaku pass paling lama %d hari.", MaxPassDays))
		}
		in.PassDays = *d
	}
	return in, p
}

func values(x VisitorType) record.Values {
	v := record.ValuesOf(x.Base)
	v["origin"], v["color"], v["checkIdentity"], v["companyRequired"], v["escortRequired"], v["passDays"] =
		x.Origin, x.Color, x.CheckIdentity, x.CompanyRequired, x.EscortRequired, x.PassDays
	return v
}

var cols = []string{"origin", "color", "check_identity", "company_required", "escort_required", "pass_days"}

func scan(row pgx.Row) (VisitorType, error) {
	var x VisitorType
	var days int16
	err := x.Scan(row, &x.Origin, &x.Color, &x.CheckIdentity, &x.CompanyRequired, &x.EscortRequired, &days)
	x.PassDays = int(days)
	return x, err
}

func New(db *database.DB) *master.Service[VisitorType, Input] {
	return &master.Service[VisitorType, Input]{
		Spec: master.Spec[VisitorType, Input]{
			Menu: "pm.visitorType", Table: "visitor_type", Noun: "Jenis tamu", Import: importSpec(),
			Base: func(x *VisitorType) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *VisitorType, p record.Problems) (record.Problems, error) {
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "visitor_type", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Jenis tamu %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[VisitorType, Input]{DB: db, Table: "visitor_type", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				return []any{in.Origin, in.Color, in.CheckIdentity, in.CompanyRequired, in.EscortRequired, in.PassDays}
			},
			Order: "lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// ReadRoutes serves the kinds in use to every signed-in user (the desk's form and the Buku Tamu service), whatever
// their rights on the master itself:
//
//	GET /pm/visitor-types   active kinds valid today, by name:
//	                        [{code, name, origin, color, checkIdentity, companyRequired, escortRequired, passDays}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/visitor-types", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		type item struct {
			Code            string `json:"code"`
			Name            string `json:"name"`
			Origin          string `json:"origin"`
			Color           string `json:"color"`
			CheckIdentity   bool   `json:"checkIdentity"`
			CompanyRequired bool   `json:"companyRequired"`
			EscortRequired  bool   `json:"escortRequired"`
			PassDays        int    `json:"passDays"`
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT code, name, origin, color, check_identity, company_required, escort_required, pass_days
			FROM pm.visitor_type WHERE is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date)
			AND (valid_to IS NULL OR valid_to >= current_date) ORDER BY lower(name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []item{}
		for rows.Next() {
			var x item
			var days int16
			if err := rows.Scan(&x.Code, &x.Name, &x.Origin, &x.Color, &x.CheckIdentity, &x.CompanyRequired, &x.EscortRequired, &days); err != nil {
				return err
			}
			x.PassDays = int(days)
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
