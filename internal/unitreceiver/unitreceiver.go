// Package unitreceiver is the master "Penerima Tamu Unit" (Buku Tamu, menu pm.unitReceiver): who receives a visitor who
// asks for a unit (Unit Organisasi) rather than a person — "Pengadaan", "HRD" — in order: the Buku Tamu service tells the
// first and, when nobody answers in time, the next. One live record per unit; an empty name becomes the unit's name.
package unitreceiver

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

// MaxReceivers is the most receivers of one unit.
const MaxReceivers = 20

type Receiver struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type UnitReceiver struct {
	record.Base
	UnitID        string     `json:"unitId"`
	UnitCode      string     `json:"unitCode"`
	UnitName      string     `json:"unitName"` // read only
	ReceiverCodes []string   `json:"receiverCodes"`
	Receivers     []Receiver `json:"receivers"` // read only, in order
	receiverIDs   []string
}

type Input struct {
	record.Input
	AutoName      bool // the name was left empty: the unit's name
	UnitCode      string
	UnitID        string
	ReceiverCodes []string
	ReceiverIDs   []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	auto := false
	if s, ok := v["name"].(string); v["name"] == nil || ok && strings.TrimSpace(s) == "" {
		auto = true
		c := make(record.Values, len(v)+1)
		for k, x := range v {
			c[k] = x
		}
		c["name"] = "x"
		v = c
	}
	in := Input{Input: record.ParseInput(v, &p), AutoName: auto}
	in.UnitCode = record.RequiredText(v, "unitCode", "Unit", record.MaxCode, &p)
	in.ReceiverCodes = record.Codes(v, "receiverCodes", "Penerima", &p)
	switch {
	case p.Has("receiverCodes"):
	case len(in.ReceiverCodes) == 0:
		p.Add("receiverCodes", "Pilih minimal satu penerima.")
	case len(in.ReceiverCodes) > MaxReceivers:
		p.Add("receiverCodes", fmt.Sprintf("Penerima paling banyak %d orang.", MaxReceivers))
	}
	return in, p
}

func values(x UnitReceiver) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.ReceiverCodes))
	for i, c := range x.ReceiverCodes {
		codes[i] = c
	}
	v["unitCode"], v["receiverCodes"] = x.UnitCode, codes
	return v
}

func New(db *database.DB) *master.Service[UnitReceiver, Input] {
	return &master.Service[UnitReceiver, Input]{
		Spec: master.Spec[UnitReceiver, Input]{
			Menu: "pm.unitReceiver", Table: "unit_receiver", Noun: "Penerima tamu unit", Import: importSpec(db),
			Base: func(x *UnitReceiver) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *UnitReceiver, p record.Problems) (record.Problems, error) {
				return check(ctx, db, in, stored, p)
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func check(ctx context.Context, db *database.DB, in *Input, stored *UnitReceiver, p record.Problems) (record.Problems, error) {
	self := ""
	var keptUnit *string
	var kept []string
	if stored != nil {
		self, keptUnit, kept = stored.ID, &stored.UnitID, stored.receiverIDs
	}
	var code *string
	if in.UnitCode != "" {
		code = &in.UnitCode
	}
	u, err := refs.Pick(ctx, db, "org_unit", "unitCode", "Unit", code, keptUnit, &p)
	if err != nil {
		return p, err
	}
	in.ReceiverIDs = nil
	for _, c := range in.ReceiverCodes {
		var keep *string
		if r, err := refs.Lookup(ctx, db, "employee", c); err == nil && slices.Contains(kept, r.ID) {
			keep = &r.ID
		}
		code := c
		e, err := refs.Pick(ctx, db, "employee", "receiverCodes", "Penerima", &code, keep, &p)
		if err != nil {
			return p, err
		}
		if e != nil && !slices.Contains(in.ReceiverIDs, e.ID) {
			in.ReceiverIDs = append(in.ReceiverIDs, e.ID)
		}
	}
	if u == nil {
		return p, nil
	}
	in.UnitID = u.ID
	if in.AutoName {
		in.Name = u.Name
		if r := []rune(in.Name); len(r) > record.MaxName {
			in.Name = string(r[:record.MaxName])
		}
	}
	var other string
	err = db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.unit_receiver WHERE org_unit_id = $1 AND NOT is_deleted AND id::text <> $2`, u.ID, self).Scan(&other)
	switch {
	case err == nil:
		p.Add("unitCode", fmt.Sprintf("Unit %s sudah punya penerima tamu (%s); ubah yang itu.", u.Name, other))
	case !errors.Is(err, pgx.ErrNoRows):
		return p, err
	}
	return p, nil
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.org_unit_id, u.code, u.name,
	coalesce(array_agg(e.code ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.name ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.id::text ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}')
	FROM pm.unit_receiver x JOIN pm.org_unit u ON u.id = x.org_unit_id
	LEFT JOIN pm.unit_receiver_member m ON m.unit_receiver_id = x.id LEFT JOIN pm.employee e ON e.id = m.employee_id`

const groupBy = ` GROUP BY x.id, u.code, u.name`

func scan(row pgx.Row) (UnitReceiver, error) {
	var x UnitReceiver
	var names []string
	if err := x.Scan(row, &x.UnitID, &x.UnitCode, &x.UnitName, &x.ReceiverCodes, &names, &x.receiverIDs); err != nil {
		return x, err
	}
	x.Receivers = make([]Receiver, len(x.ReceiverCodes))
	for i, c := range x.ReceiverCodes {
		x.Receivers[i] = Receiver{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r repo) List(ctx context.Context) ([]UnitReceiver, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted`+groupBy+` ORDER BY lower(u.name)`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (UnitReceiver, error) {
	if forUpdate { // lock the row first: FOR UPDATE does not go with GROUP BY
		var id string
		if err := r.db.Q(ctx).QueryRow(ctx, `SELECT id FROM pm.unit_receiver WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`, code).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return UnitReceiver{}, master.ErrNotFound
			}
			return UnitReceiver{}, err
		}
	}
	return master.One(ctx, r.db, scan, sel+` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`+groupBy, code)
}

func (r repo) byID(ctx context.Context, id string) (UnitReceiver, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`+groupBy, id)
}

func (r repo) saveReceivers(ctx context.Context, id string, ids []string) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.unit_receiver_member WHERE unit_receiver_id = $1`, id); err != nil {
		return err
	}
	for i, e := range ids {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.unit_receiver_member (unit_receiver_id, employee_id, seq) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, e, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (UnitReceiver, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.unit_receiver (code, name, description, is_active, valid_from, valid_to, created_by, org_unit_id)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8) RETURNING id`, in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor,
		in.UnitID).Scan(&id); err != nil {
		return UnitReceiver{}, err
	}
	if err := r.saveReceivers(ctx, id, in.ReceiverIDs); err != nil {
		return UnitReceiver{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (UnitReceiver, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.unit_receiver SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		org_unit_id = $7, updated_at = now(), updated_by = $8, version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description,
		in.Active, in.ValidFrom, in.ValidTo, in.UnitID, actor); err != nil {
		return UnitReceiver{}, err
	}
	if err := r.saveReceivers(ctx, id, in.ReceiverIDs); err != nil {
		return UnitReceiver{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "unit_receiver", id, actor)
}

// receivers reads several Karyawan in one cell, in order (codes, NIK or names, separated by a comma, semicolon or line).
func receivers(db *database.DB) func(context.Context, string) (any, string, error) {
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

// importSpec is the Excel import of Penerima Tamu Unit.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPU001"),
			{Header: "Nama", Key: "name", Hint: "Opsional, maks. 150 karakter. Kosong: nama unit.", Example: "Penerima Tamu Pengadaan", Width: 26},
			{Header: "Unit", Key: "unitCode", Required: true, Convert: master.Lookup(db, "org_unit", "Unit", "code", "name"), Hint: "Kode atau nama Unit Organisasi (sheet Unit). Satu unit satu baris.", Example: "MUO012", Width: 20},
			{Header: "Penerima", Key: "receiverCodes", Required: true, Convert: receivers(db), Hint: "Kode, NIK, atau nama Karyawan, berurutan (yang pertama diberi tahu lebih dulu), pisahkan dengan koma (sheet Karyawan).", Example: "MKY0003, MKY0007", Width: 40},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			u, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.org_unit WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			e, err := master.ListRows(ctx, db, `SELECT code, nik, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY name`, 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Unit", Header: []string{"Kode", "Nama"}, Rows: u}, {Sheet: "Karyawan", Header: []string{"Kode", "NIK", "Nama"}, Rows: e}}, nil
		},
	}
}

// ReadRoutes serves the receivers of the units to every signed-in user (the Buku Tamu service tells them in order):
//
//	GET /pm/unit-receivers   active records valid today, by unit name: [{unitCode, unitName, receivers[{id, code, name}]}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/unit-receivers", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		type person struct {
			ID   string `json:"id"`
			Code string `json:"code"`
			Name string `json:"name"`
		}
		type item struct {
			UnitCode  string   `json:"unitCode"`
			UnitName  string   `json:"unitName"`
			Receivers []person `json:"receivers"`
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT u.code, u.name,
			coalesce(array_agg(e.id::text ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
			coalesce(array_agg(e.code ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
			coalesce(array_agg(e.name ORDER BY m.seq) FILTER (WHERE e.id IS NOT NULL), '{}')
			FROM pm.unit_receiver x JOIN pm.org_unit u ON u.id = x.org_unit_id
			LEFT JOIN pm.unit_receiver_member m ON m.unit_receiver_id = x.id
			LEFT JOIN pm.employee e ON e.id = m.employee_id AND e.is_active AND NOT e.is_deleted
			WHERE x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)
			GROUP BY x.id, u.code, u.name ORDER BY lower(u.name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []item{}
		for rows.Next() {
			var x item
			var ids, codes, names []string
			if err := rows.Scan(&x.UnitCode, &x.UnitName, &ids, &codes, &names); err != nil {
				return err
			}
			x.Receivers = make([]person, len(ids))
			for i := range ids {
				x.Receivers[i] = person{ID: ids[i], Code: codes[i], Name: names[i]}
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
