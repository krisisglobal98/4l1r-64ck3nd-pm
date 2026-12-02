// Package visitpurpose is the master "Tujuan Kunjungan" (Buku Tamu, menu pm.visitPurpose): why people come — a
// meeting, an audit, a delivery, an interview, maintenance, … — optionally only for some kinds of visitors (Jenis
// Tamu), so the desk offers an interview to candidates and an audit to auditors. None named: every kind.
package visitpurpose

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// MaxTypes is the most kinds of visitor one purpose names.
const MaxTypes = 30

type VisitorType struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type Purpose struct {
	record.Base
	VisitorTypeCodes []string      `json:"visitorTypeCodes"`
	VisitorTypes     []VisitorType `json:"visitorTypes"` // read only, in the order of VisitorTypeCodes
	typeIDs          []string
}

type Input struct {
	record.Input
	VisitorTypeCodes []string
	VisitorTypeIDs   []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.VisitorTypeCodes = record.Codes(v, "visitorTypeCodes", "Jenis tamu", &p)
	if len(in.VisitorTypeCodes) > MaxTypes {
		p.Add("visitorTypeCodes", fmt.Sprintf("Jenis tamu paling banyak %d.", MaxTypes))
	}
	return in, p
}

func values(x Purpose) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.VisitorTypeCodes))
	for i, c := range x.VisitorTypeCodes {
		codes[i] = c
	}
	v["visitorTypeCodes"] = codes
	return v
}

func New(db *database.DB) *master.Service[Purpose, Input] {
	return &master.Service[Purpose, Input]{
		Spec: master.Spec[Purpose, Input]{
			Menu: "pm.visitPurpose", Table: "visit_purpose", Noun: "Tujuan kunjungan", Import: importSpec(db),
			Base: func(x *Purpose) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Purpose, p record.Problems) (record.Problems, error) {
				self := ""
				var kept []string
				if stored != nil {
					self, kept = stored.ID, stored.typeIDs
				}
				in.VisitorTypeIDs = nil
				for _, c := range in.VisitorTypeCodes {
					var keep *string
					if r, err := refs.Lookup(ctx, db, "visitor_type", c); err == nil && slices.Contains(kept, r.ID) {
						keep = &r.ID
					}
					code := c
					t, err := refs.Pick(ctx, db, "visitor_type", "visitorTypeCodes", "Jenis tamu", &code, keep, &p)
					if err != nil {
						return p, err
					}
					if t != nil && !slices.Contains(in.VisitorTypeIDs, t.ID) {
						in.VisitorTypeIDs = append(in.VisitorTypeIDs, t.ID)
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "visit_purpose", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Tujuan kunjungan %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `,
	coalesce(array_agg(t.code ORDER BY pt.seq) FILTER (WHERE t.id IS NOT NULL), '{}'),
	coalesce(array_agg(t.name ORDER BY pt.seq) FILTER (WHERE t.id IS NOT NULL), '{}'),
	coalesce(array_agg(t.id::text ORDER BY pt.seq) FILTER (WHERE t.id IS NOT NULL), '{}')
	FROM pm.visit_purpose x LEFT JOIN pm.visit_purpose_type pt ON pt.visit_purpose_id = x.id LEFT JOIN pm.visitor_type t ON t.id = pt.visitor_type_id`

const groupBy = ` GROUP BY x.id`

func scan(row pgx.Row) (Purpose, error) {
	var x Purpose
	var names []string
	if err := x.Scan(row, &x.VisitorTypeCodes, &names, &x.typeIDs); err != nil {
		return x, err
	}
	x.VisitorTypes = make([]VisitorType, len(x.VisitorTypeCodes))
	for i, c := range x.VisitorTypeCodes {
		x.VisitorTypes[i] = VisitorType{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r repo) List(ctx context.Context) ([]Purpose, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted`+groupBy+` ORDER BY lower(x.name)`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Purpose, error) {
	if forUpdate { // lock the row first: FOR UPDATE does not go with GROUP BY
		var id string
		if err := r.db.Q(ctx).QueryRow(ctx, `SELECT id FROM pm.visit_purpose WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`, code).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Purpose{}, master.ErrNotFound
			}
			return Purpose{}, err
		}
	}
	return master.One(ctx, r.db, scan, sel+` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`+groupBy, code)
}

func (r repo) byID(ctx context.Context, id string) (Purpose, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`+groupBy, id)
}

func (r repo) saveTypes(ctx context.Context, id string, ids []string) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.visit_purpose_type WHERE visit_purpose_id = $1`, id); err != nil {
		return err
	}
	for i, t := range ids {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.visit_purpose_type (visit_purpose_id, visitor_type_id, seq) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, t, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Purpose, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.visit_purpose (code, name, description, is_active, valid_from, valid_to, created_by)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7) RETURNING id`, in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor).Scan(&id); err != nil {
		return Purpose{}, err
	}
	if err := r.saveTypes(ctx, id, in.VisitorTypeIDs); err != nil {
		return Purpose{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Purpose, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.visit_purpose SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		updated_at = now(), updated_by = $7, version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active,
		in.ValidFrom, in.ValidTo, actor); err != nil {
		return Purpose{}, err
	}
	if err := r.saveTypes(ctx, id, in.VisitorTypeIDs); err != nil {
		return Purpose{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "visit_purpose", id, actor)
}

// types reads several Jenis Tamu in one cell (codes or names, separated by a comma, semicolon or line).
func types(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "visitor_type", "Jenis tamu", "code", "name")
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

// importSpec is the Excel import of Tujuan Kunjungan.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTU001"),
			master.NameColumn("Nama Tujuan", "Audit / Inspeksi"),
			{Header: "Jenis Tamu", Key: "visitorTypeCodes", Convert: types(db), Hint: "Kode atau nama Jenis Tamu yang memakai tujuan ini, pisahkan dengan koma (sheet Jenis Tamu). Kosong: semua jenis tamu.", Example: "Auditor, Regulator / Instansi Pemerintah", Width: 40},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			t, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.visitor_type WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Jenis Tamu", Header: []string{"Kode", "Nama"}, Rows: t}}, nil
		},
	}
}

// ReadRoutes serves the purposes in use to every signed-in user (the desk's form and the Buku Tamu service):
//
//	GET /pm/visit-purposes   active purposes valid today, by name: [{code, name, visitorTypeCodes}] (empty: every kind)
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/visit-purposes", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		type item struct {
			Code             string   `json:"code"`
			Name             string   `json:"name"`
			VisitorTypeCodes []string `json:"visitorTypeCodes"`
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT x.code, x.name,
			coalesce(array_agg(t.code ORDER BY pt.seq) FILTER (WHERE t.id IS NOT NULL AND t.is_active AND NOT t.is_deleted), '{}')
			FROM pm.visit_purpose x LEFT JOIN pm.visit_purpose_type pt ON pt.visit_purpose_id = x.id LEFT JOIN pm.visitor_type t ON t.id = pt.visitor_type_id
			WHERE x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)
			GROUP BY x.id ORDER BY lower(x.name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []item{}
		for rows.Next() {
			var x item
			if err := rows.Scan(&x.Code, &x.Name, &x.VisitorTypeCodes); err != nil {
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
