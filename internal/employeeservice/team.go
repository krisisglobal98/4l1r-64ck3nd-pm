package employeeservice

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// MaxMembers is the most people one team lists.
const MaxMembers = 50

// Team is a "Tim Layanan Karyawan": the HR officers (members, Karyawan) who work the requests of the employees of
// its work locations. The central team works every location no other team covers (decision S19). Being a member
// routes requests and notifications to a person; acting on them still needs the role (menu em.service).
type Team struct {
	record.Base
	WorkLocationCodes []string `json:"workLocationCodes"`
	Central           bool     `json:"central"`
	MemberCodes       []string `json:"memberCodes"`
}

type TeamInput struct {
	record.Input
	WorkLocationCodes []string
	Central           bool
	MemberCodes       []string
}

func ParseTeam(v record.Values) (TeamInput, record.Problems) {
	var p record.Problems
	in := TeamInput{Input: record.ParseInput(v, &p)}
	in.WorkLocationCodes = nonNil(record.Codes(v, "workLocationCodes", "Lokasi kerja", &p))
	in.MemberCodes = nonNil(record.Codes(v, "memberCodes", "Anggota", &p))
	in.Central = record.Bool(v, "central", "Tim pusat", false, &p)
	if len(in.WorkLocationCodes) > MaxScope && !p.Has("workLocationCodes") {
		p.Add("workLocationCodes", fmt.Sprintf("Paling banyak %d lokasi.", MaxScope))
	}
	if len(in.MemberCodes) > MaxMembers && !p.Has("memberCodes") {
		p.Add("memberCodes", fmt.Sprintf("Paling banyak %d anggota.", MaxMembers))
	}
	if !in.Central && len(in.WorkLocationCodes) == 0 && !p.Has("workLocationCodes") {
		p.Add("workLocationCodes", "Pilih lokasi kerja yang dilayani, atau jadikan tim pusat.")
	}
	return in, p
}

func teamValues(x Team) record.Values {
	v := record.ValuesOf(x.Base)
	v["workLocationCodes"], v["memberCodes"], v["central"] = list(x.WorkLocationCodes), list(x.MemberCodes), x.Central
	return v
}

func scanTeam(row pgx.Row) (Team, error) {
	var x Team
	err := x.Scan(row, &x.WorkLocationCodes, &x.Central, &x.MemberCodes)
	x.WorkLocationCodes, x.MemberCodes = nonNil(x.WorkLocationCodes), nonNil(x.MemberCodes)
	return x, err
}

func NewTeams(db *database.DB) *master.Service[Team, TeamInput] {
	return &master.Service[Team, TeamInput]{
		Spec: master.Spec[Team, TeamInput]{
			Menu: "pm.employeeServiceTeam", Table: "employee_service_team", Noun: "Tim layanan karyawan", Import: teamImportSpec(db),
			// One write at a time: a location belongs to one team, and a company has one central team.
			Serialize: true,
			Base:      func(x *Team) *record.Base { return &x.Base }, Values: teamValues, Parse: ParseTeam,
			SetCode: func(in *TeamInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *TeamInput, stored *Team, p record.Problems) (record.Problems, error) {
				var keptLocations, keptMembers []string
				self := ""
				if stored != nil {
					keptLocations, keptMembers, self = stored.WorkLocationCodes, stored.MemberCodes, stored.ID
				}
				var err error
				if !p.Has("workLocationCodes") {
					if in.WorkLocationCodes, err = checkCodes(ctx, db, "work_location", "workLocationCodes", "Lokasi kerja", in.WorkLocationCodes, keptLocations, &p); err != nil {
						return p, err
					}
				}
				if !p.Has("memberCodes") {
					if in.MemberCodes, err = checkCodes(ctx, db, "employee", "memberCodes", "Karyawan", in.MemberCodes, keptMembers, &p); err != nil {
						return p, err
					}
				}
				if !p.Has("workLocationCodes") {
					for _, c := range in.WorkLocationCodes {
						var other string
						err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.employee_service_team WHERE NOT is_deleted AND is_active
							AND id IS DISTINCT FROM $2::uuid AND EXISTS (SELECT 1 FROM unnest(work_location_codes) l WHERE lower(l) = lower($1)) LIMIT 1`, c, nullID(self)).Scan(&other)
						if err == nil {
							p.Add("workLocationCodes", fmt.Sprintf("Lokasi %s sudah dilayani tim %s.", c, other))
							break
						}
						if err != pgx.ErrNoRows {
							return p, err
						}
					}
				}
				if in.Central && !p.Has("central") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.employee_service_team WHERE NOT is_deleted AND central AND id IS DISTINCT FROM $1::uuid LIMIT 1`, nullID(self)).Scan(&other)
					if err == nil {
						p.Add("central", fmt.Sprintf("Tim pusat perusahaan ini sudah ada: %s.", other))
					} else if err != pgx.ErrNoRows {
						return p, err
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "employee_service_team", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Tim %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Team, TeamInput]{DB: db, Table: "employee_service_team", Cols: []string{"work_location_codes", "central", "member_codes"}, Scan: scanTeam,
			Input: func(in *TeamInput) *record.Input { return &in.Input },
			Args:  func(in TeamInput) []any { return []any{in.WorkLocationCodes, in.Central, in.MemberCodes} },
			Order: "central DESC, lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func nullID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}
