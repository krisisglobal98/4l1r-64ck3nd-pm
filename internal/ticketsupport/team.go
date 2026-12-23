package ticketsupport

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Team is a "Tim Penanganan" (T18): the agents who work the tickets of its categories at its work locations. A
// category and a location have one active team; the central team of a category works it at every location no other
// team covers. Members are Karyawan; an agent also needs an Auth account (T9), which the ticket service checks.
// Coordinators are members who assign tickets and receive breaches. The unit's Kalender Kerja times the SLA.
type Team struct {
	record.Base
	CategoryCodes     []string `json:"categoryCodes"`
	WorkLocationCodes []string `json:"workLocationCodes"`
	Central           bool     `json:"central"`
	MemberCodes       []string `json:"memberCodes"`
	CoordinatorCodes  []string `json:"coordinatorCodes"`
	UnitCode          *string  `json:"unitCode"`
}

type TeamInput struct {
	record.Input
	CategoryCodes     []string
	WorkLocationCodes []string
	Central           bool
	MemberCodes       []string
	CoordinatorCodes  []string
	UnitCode          *string
}

func ParseTeam(v record.Values) (TeamInput, record.Problems) {
	var p record.Problems
	in := TeamInput{Input: record.ParseInput(v, &p)}
	in.CategoryCodes = nonNil(record.Codes(v, "categoryCodes", "Kategori", &p))
	in.WorkLocationCodes = nonNil(record.Codes(v, "workLocationCodes", "Lokasi kerja", &p))
	in.Central = record.Bool(v, "central", "Tim pusat", false, &p)
	in.MemberCodes = nonNil(record.Codes(v, "memberCodes", "Anggota", &p))
	in.CoordinatorCodes = nonNil(record.Codes(v, "coordinatorCodes", "Koordinator", &p))
	in.UnitCode = record.OptionalText(v, "unitCode", "Unit kalender kerja", record.MaxCode, &p)
	for _, l := range []struct {
		key   string
		codes []string
		max   int
		what  string
	}{{"categoryCodes", in.CategoryCodes, MaxScope, "kategori"}, {"workLocationCodes", in.WorkLocationCodes, MaxScope, "lokasi"},
		{"memberCodes", in.MemberCodes, MaxMembers, "anggota"}} {
		if len(l.codes) > l.max && !p.Has(l.key) {
			p.Add(l.key, fmt.Sprintf("Paling banyak %d %s.", l.max, l.what))
		}
	}
	if len(in.CategoryCodes) == 0 && !p.Has("categoryCodes") {
		p.Add("categoryCodes", "Pilih kategori yang ditangani tim.")
	}
	switch {
	case p.Has("workLocationCodes") || p.Has("central"):
	case in.Central && len(in.WorkLocationCodes) > 0:
		p.Add("workLocationCodes", "Tim pusat melayani setiap lokasi yang tidak punya tim; kosongkan lokasi kerja.")
	case !in.Central && len(in.WorkLocationCodes) == 0:
		p.Add("workLocationCodes", "Pilih lokasi kerja yang dilayani, atau jadikan tim pusat.")
	}
	if !p.Has("coordinatorCodes") && !p.Has("memberCodes") {
		for _, c := range in.CoordinatorCodes {
			if !containsFold(in.MemberCodes, c) {
				p.Add("coordinatorCodes", fmt.Sprintf("Koordinator %s harus anggota tim.", c))
				break
			}
		}
	}
	return in, p
}

func teamValues(x Team) record.Values {
	v := record.ValuesOf(x.Base)
	v["categoryCodes"], v["workLocationCodes"], v["central"] = list(x.CategoryCodes), list(x.WorkLocationCodes), x.Central
	v["memberCodes"], v["coordinatorCodes"], v["unitCode"] = list(x.MemberCodes), list(x.CoordinatorCodes), record.Opt(x.UnitCode)
	return v
}

var teamCols = []string{"category_codes", "work_location_codes", "central", "member_codes", "coordinator_codes", "unit_code"}

func scanTeam(row pgx.Row) (Team, error) {
	var x Team
	err := x.Scan(row, &x.CategoryCodes, &x.WorkLocationCodes, &x.Central, &x.MemberCodes, &x.CoordinatorCodes, &x.UnitCode)
	x.CategoryCodes, x.WorkLocationCodes = nonNil(x.CategoryCodes), nonNil(x.WorkLocationCodes)
	x.MemberCodes, x.CoordinatorCodes = nonNil(x.MemberCodes), nonNil(x.CoordinatorCodes)
	return x, err
}

func NewTeams(db *database.DB) *master.Service[Team, TeamInput] {
	return &master.Service[Team, TeamInput]{
		Spec: master.Spec[Team, TeamInput]{
			Menu: "pm.ticketTeam", Table: "ticket_team", Noun: "Tim penanganan", Import: teamImportSpec(db),
			// One write at a time: a category and a location belong to one team, a category to one central team.
			Serialize: true,
			Base:      func(x *Team) *record.Base { return &x.Base }, Values: teamValues, Parse: ParseTeam,
			SetCode: func(in *TeamInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *TeamInput, stored *Team, p record.Problems) (record.Problems, error) {
				self := ""
				var keptCategories, keptLocations, keptMembers, keptUnit []string
				if stored != nil {
					self, keptCategories, keptLocations, keptMembers = stored.ID, stored.CategoryCodes, stored.WorkLocationCodes, stored.MemberCodes
					if stored.UnitCode != nil {
						keptUnit = []string{*stored.UnitCode}
					}
				}
				var err error
				for _, l := range []struct {
					table, field, label string
					codes               *[]string
					kept                []string
				}{
					{"ticket_category", "categoryCodes", "Kategori", &in.CategoryCodes, keptCategories},
					{"work_location", "workLocationCodes", "Lokasi kerja", &in.WorkLocationCodes, keptLocations},
					{"employee", "memberCodes", "Karyawan", &in.MemberCodes, keptMembers},
				} {
					if p.Has(l.field) {
						continue
					}
					if *l.codes, err = refs.PickCodes(ctx, db, l.table, l.field, l.label, *l.codes, l.kept, &p); err != nil {
						return p, err
					}
				}
				// Coordinators take the members' stored spelling (they are members).
				if !p.Has("memberCodes") && !p.Has("coordinatorCodes") {
					for i, c := range in.CoordinatorCodes {
						for _, m := range in.MemberCodes {
							if containsFold([]string{m}, c) {
								in.CoordinatorCodes[i] = m
							}
						}
					}
				}
				if in.UnitCode != nil && !p.Has("unitCode") {
					got, err := refs.PickCodes(ctx, db, "org_unit", "unitCode", "Unit organisasi", []string{*in.UnitCode}, keptUnit, &p)
					if err != nil {
						return p, err
					}
					if !p.Has("unitCode") {
						in.UnitCode = &got[0]
					}
				}
				if in.Active && !p.Has("categoryCodes") && !p.Has("workLocationCodes") {
					if err := checkCoverage(ctx, db, in, self, &p); err != nil {
						return p, err
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "ticket_team", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Tim %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Team, TeamInput]{DB: db, Table: "ticket_team", Cols: teamCols, Scan: scanTeam,
			Input: func(in *TeamInput) *record.Input { return &in.Input },
			Args: func(in TeamInput) []any {
				return []any{in.CategoryCodes, in.WorkLocationCodes, in.Central, in.MemberCodes, in.CoordinatorCodes, in.UnitCode}
			},
			Order: "central DESC, lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// checkCoverage refuses a second active team for a category at a location, and a second central team for a category.
func checkCoverage(ctx context.Context, db *database.DB, in *TeamInput, self string, p *record.Problems) error {
	var other, category, location string
	if in.Central {
		err := db.Q(ctx).QueryRow(ctx, `SELECT t.name, c FROM pm.ticket_team t, unnest(t.category_codes) c WHERE NOT t.is_deleted AND t.is_active AND t.central
			AND t.id::text <> $2 AND lower(c) = ANY($1::text[]) ORDER BY lower(t.name) LIMIT 1`, lower(in.CategoryCodes), self).Scan(&other, &category)
		switch {
		case err == nil:
			p.Add("categoryCodes", fmt.Sprintf("Kategori %s sudah punya tim pusat: %s.", category, other))
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		return nil
	}
	err := db.Q(ctx).QueryRow(ctx, `SELECT t.name, c, l FROM pm.ticket_team t, unnest(t.category_codes) c, unnest(t.work_location_codes) l
		WHERE NOT t.is_deleted AND t.is_active AND t.id::text <> $3 AND lower(c) = ANY($1::text[]) AND lower(l) = ANY($2::text[])
		ORDER BY lower(t.name) LIMIT 1`, lower(in.CategoryCodes), lower(in.WorkLocationCodes), self).Scan(&other, &category, &location)
	switch {
	case err == nil:
		p.Add("workLocationCodes", fmt.Sprintf("Kategori %s di lokasi %s sudah ditangani tim %s.", category, location, other))
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	return nil
}
