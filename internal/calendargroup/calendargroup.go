// Package calendargroup is the master "Grup Kalender" (Kalender Perusahaan, menu pm.calendarGroup): a team across
// departments and units — a project team, a committee — whose members are employees (Karyawan). Events published to a
// group are seen by its members; the calendar service reads the caller's groups from GET /pm/org/me.
package calendargroup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// MaxMembers is the largest group.
const MaxMembers = 500

type Member struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type Group struct {
	record.Base
	MemberCodes []string `json:"memberCodes"`
	Members     []Member `json:"members"` // read only, for lists and headers
	memberIDs   []string
}

type Input struct {
	record.Input
	MemberCodes []string
	MemberIDs   []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.MemberCodes = record.Codes(v, "memberCodes", "Anggota", &p)
	switch {
	case p.Has("memberCodes"):
	case len(in.MemberCodes) == 0:
		p.Add("memberCodes", "Pilih minimal satu anggota.")
	case len(in.MemberCodes) > MaxMembers:
		p.Add("memberCodes", fmt.Sprintf("Anggota grup paling banyak %d orang.", MaxMembers))
	}
	return in, p
}

func values(x Group) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.MemberCodes))
	for i, c := range x.MemberCodes {
		codes[i] = c
	}
	v["memberCodes"] = codes
	return v
}

func New(db *database.DB) *master.Service[Group, Input] {
	return &master.Service[Group, Input]{
		Spec: master.Spec[Group, Input]{
			Menu: "pm.calendarGroup", Table: "calendar_group", Noun: "Grup kalender", Import: importSpec(db),
			Base: func(x *Group) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Group, p record.Problems) (record.Problems, error) {
				self := ""
				var kept []string
				if stored != nil {
					self, kept = stored.ID, stored.memberIDs
				}
				in.MemberIDs = nil
				for _, c := range in.MemberCodes {
					var keep *string
					if r, err := refs.Lookup(ctx, db, "employee", c); err == nil && slices.Contains(kept, r.ID) {
						keep = &r.ID
					}
					code := c
					e, err := refs.Pick(ctx, db, "employee", "memberCodes", "Anggota", &code, keep, &p)
					if err != nil {
						return p, err
					}
					if e != nil && !slices.Contains(in.MemberIDs, e.ID) {
						in.MemberIDs = append(in.MemberIDs, e.ID)
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "calendar_group", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Grup %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `,
	coalesce(array_agg(e.code ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.name ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.id::text ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}')
	FROM pm.calendar_group x LEFT JOIN pm.calendar_group_member m ON m.calendar_group_id = x.id LEFT JOIN pm.employee e ON e.id = m.employee_id`

const groupBy = ` GROUP BY x.id`

func scan(row pgx.Row) (Group, error) {
	var x Group
	var names []string
	if err := x.Scan(row, &x.MemberCodes, &names, &x.memberIDs); err != nil {
		return x, err
	}
	x.Members = make([]Member, len(x.MemberCodes))
	for i, c := range x.MemberCodes {
		x.Members[i] = Member{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r repo) List(ctx context.Context) ([]Group, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted`+groupBy+` ORDER BY lower(x.name)`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Group, error) {
	if forUpdate { // lock the row first: FOR UPDATE does not go with GROUP BY
		var id string
		if err := r.db.Q(ctx).QueryRow(ctx, `SELECT id FROM pm.calendar_group WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`, code).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Group{}, master.ErrNotFound
			}
			return Group{}, err
		}
	}
	return master.One(ctx, r.db, scan, sel+` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`+groupBy, code)
}

func (r repo) byID(ctx context.Context, id string) (Group, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`+groupBy, id)
}

func (r repo) saveMembers(ctx context.Context, id string, ids []string) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.calendar_group_member WHERE calendar_group_id = $1`, id); err != nil {
		return err
	}
	for i, e := range ids {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.calendar_group_member (calendar_group_id, employee_id, seq) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, e, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Group, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.calendar_group (code, name, description, is_active, valid_from, valid_to, created_by)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7) RETURNING id`, in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor).Scan(&id); err != nil {
		return Group{}, err
	}
	if err := r.saveMembers(ctx, id, in.MemberIDs); err != nil {
		return Group{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Group, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.calendar_group SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		updated_at = now(), updated_by = $7, version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active,
		in.ValidFrom, in.ValidTo, actor); err != nil {
		return Group{}, err
	}
	if err := r.saveMembers(ctx, id, in.MemberIDs); err != nil {
		return Group{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "calendar_group", id, actor)
}

// members reads several Karyawan in one cell (codes, NIK or names, separated by a comma, semicolon or line).
func members(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "employee", "Karyawan", "code", "nik", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		out := []any{}
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			x, problem, err := one(ctx, strings.TrimSpace(part))
			if problem != "" || err != nil {
				return nil, problem, err
			}
			out = append(out, x)
		}
		return out, "", nil
	}
}

// importSpec is the Excel import of Grup Kalender.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MGK001"),
			master.NameColumn("Nama Grup", "Tim Proyek ERP"),
			{Header: "Anggota", Key: "memberCodes", Required: true, Convert: members(db), Hint: "Kode, NIK, atau nama Karyawan, pisahkan dengan koma (sheet Karyawan). Mengganti seluruh anggota grup.", Example: "MKY0001, MKY0002", Width: 40},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			e, err := master.ListRows(ctx, db, `SELECT code, nik, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY name`, 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Karyawan", Header: []string{"Kode", "NIK", "Nama"}, Rows: e}}, nil
		},
	}
}
