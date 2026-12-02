// Package receptionpost is the master "Pos Penerimaan" (Buku Tamu, menu pm.receptionPost): a reception desk or guard
// post of a building (Gedung & Kantor) where visitors are registered and checked in and out, with its hours on the
// building's clock (the day's closing starts at the closing time), whether a group may be recorded as its leader and a
// head count, and the employees on duty there. An employee on duty at a post registers and checks visitors at it; the
// Buku Tamu service reads the posts at GET /pm/reception-posts.
package receptionpost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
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

// Kinds of posts: a reception desk in the lobby, a guard post, or another place.
var Kinds = []string{"lobby", "security", "other"}

// KindLabels name the kinds as the form and the Excel template show them.
var KindLabels = map[string]string{"lobby": "Lobi / resepsionis", "security": "Pos security", "other": "Lainnya"}

// MaxOfficers is the most employees on duty at one post.
const MaxOfficers = 100

var clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):(00|15|30|45)$`)

func minutes(hhmm string) int {
	h, _ := strconv.Atoi(hhmm[:2])
	m, _ := strconv.Atoi(hhmm[3:])
	return h*60 + m
}

type Officer struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type Post struct {
	record.Base
	BuildingID     string    `json:"buildingId"`
	BuildingCode   string    `json:"buildingCode"`
	BuildingName   string    `json:"buildingName"` // read only
	TimeZone       string    `json:"timeZone"`     // read only: the building's clock
	Kind           string    `json:"kind"`
	Floor          *string   `json:"floor"`
	OpenTime       string    `json:"openTime"`  // HH:MM on the building's clock
	CloseTime      string    `json:"closeTime"` // HH:MM, after OpenTime
	GroupHeadcount bool      `json:"groupHeadcount"`
	OfficerCodes   []string  `json:"officerCodes"`
	Officers       []Officer `json:"officers"` // read only, in the order of OfficerCodes
	officerIDs     []string
}

type Input struct {
	record.Input
	BuildingCode   string
	BuildingID     string
	Kind           string
	Floor          *string
	OpenTime       string
	CloseTime      string
	GroupHeadcount bool
	OfficerCodes   []string
	OfficerIDs     []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.BuildingCode = record.RequiredText(v, "buildingCode", "Gedung", record.MaxCode, &p)
	in.Kind = record.ChoiceOr(v, "kind", "Jenis pos", Kinds, "lobby", &p)
	in.Floor = record.OptionalText(v, "floor", "Lantai", 20, &p)
	for _, f := range []struct {
		key, label, def string
		to              *string
	}{{"openTime", "Jam buka", "08:00", &in.OpenTime}, {"closeTime", "Jam tutup", "17:00", &in.CloseTime}} {
		*f.to = f.def
		if s := record.OptionalText(v, f.key, f.label, 5, &p); s != nil && !p.Has(f.key) {
			*f.to = *s
			if !clock.MatchString(*s) {
				p.Add(f.key, fmt.Sprintf("%s berformat HH:MM dengan menit 00, 15, 30 atau 45, mis. 08:00.", f.label))
			}
		}
	}
	if !p.Has("openTime") && !p.Has("closeTime") && minutes(in.CloseTime) <= minutes(in.OpenTime) {
		p.Add("closeTime", "Jam tutup harus setelah jam buka.")
	}
	in.GroupHeadcount = record.Bool(v, "groupHeadcount", "Rombongan boleh ketua + jumlah", false, &p)
	in.OfficerCodes = record.Codes(v, "officerCodes", "Petugas", &p)
	if len(in.OfficerCodes) > MaxOfficers {
		p.Add("officerCodes", fmt.Sprintf("Petugas paling banyak %d orang.", MaxOfficers))
	}
	return in, p
}

func values(x Post) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.OfficerCodes))
	for i, c := range x.OfficerCodes {
		codes[i] = c
	}
	v["buildingCode"], v["kind"], v["floor"], v["openTime"], v["closeTime"] = x.BuildingCode, x.Kind, record.Opt(x.Floor), x.OpenTime, x.CloseTime
	v["groupHeadcount"], v["officerCodes"] = x.GroupHeadcount, codes
	return v
}

func New(db *database.DB) *master.Service[Post, Input] {
	return &master.Service[Post, Input]{
		Spec: master.Spec[Post, Input]{
			Menu: "pm.receptionPost", Table: "reception_post", Noun: "Pos penerimaan", Import: importSpec(db),
			Base: func(x *Post) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Post, p record.Problems) (record.Problems, error) {
				return check(ctx, db, in, stored, p)
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func check(ctx context.Context, db *database.DB, in *Input, stored *Post, p record.Problems) (record.Problems, error) {
	self := ""
	var keptBuilding *string
	var keptOfficers []string
	if stored != nil {
		self, keptBuilding, keptOfficers = stored.ID, &stored.BuildingID, stored.officerIDs
	}
	var code *string
	if in.BuildingCode != "" {
		code = &in.BuildingCode
	}
	b, err := refs.Pick(ctx, db, "building", "buildingCode", "Gedung", code, keptBuilding, &p)
	if err != nil {
		return p, err
	}
	in.OfficerIDs = nil
	for _, c := range in.OfficerCodes {
		var keep *string
		if r, err := refs.Lookup(ctx, db, "employee", c); err == nil && slices.Contains(keptOfficers, r.ID) {
			keep = &r.ID
		}
		code := c
		e, err := refs.Pick(ctx, db, "employee", "officerCodes", "Petugas", &code, keep, &p)
		if err != nil {
			return p, err
		}
		if e != nil && !slices.Contains(in.OfficerIDs, e.ID) {
			in.OfficerIDs = append(in.OfficerIDs, e.ID)
		}
	}
	if b == nil {
		return p, nil
	}
	in.BuildingID = b.ID
	if in.Floor != nil && !p.Has("floor") {
		var floors *int16
		if err := db.Q(ctx).QueryRow(ctx, `SELECT floors FROM pm.building WHERE id = $1`, b.ID).Scan(&floors); err != nil {
			return p, err
		}
		if n, err := strconv.Atoi(*in.Floor); err == nil && floors != nil && (n < 0 || n > int(*floors)) {
			p.Add("floor", fmt.Sprintf("Gedung %s hanya %d lantai.", b.Name, *floors))
		}
	}
	if in.Name == "" || p.Has("name") {
		return p, nil
	}
	var other string
	err = db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.reception_post WHERE building_id = $1 AND lower(name) = lower($2) AND NOT is_deleted
		AND id::text <> $3`, b.ID, in.Name, self).Scan(&other)
	switch {
	case err == nil:
		p.Add("name", fmt.Sprintf("Pos %s di %s sudah ada (%s).", in.Name, b.Name, other))
	case !errors.Is(err, pgx.ErrNoRows):
		return p, err
	}
	return p, nil
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.building_id, b.code, b.name, b.time_zone, x.kind, x.floor,
	to_char(x.open_time, 'HH24:MI'), to_char(x.close_time, 'HH24:MI'), x.group_headcount,
	coalesce(array_agg(e.code ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.name ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
	coalesce(array_agg(e.id::text ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}')
	FROM pm.reception_post x JOIN pm.building b ON b.id = x.building_id
	LEFT JOIN pm.reception_post_officer o ON o.reception_post_id = x.id LEFT JOIN pm.employee e ON e.id = o.employee_id`

const groupBy = ` GROUP BY x.id, b.code, b.name, b.time_zone`

func scan(row pgx.Row) (Post, error) {
	var x Post
	var names []string
	if err := x.Scan(row, &x.BuildingID, &x.BuildingCode, &x.BuildingName, &x.TimeZone, &x.Kind, &x.Floor, &x.OpenTime, &x.CloseTime,
		&x.GroupHeadcount, &x.OfficerCodes, &names, &x.officerIDs); err != nil {
		return x, err
	}
	x.Officers = make([]Officer, len(x.OfficerCodes))
	for i, c := range x.OfficerCodes {
		x.Officers[i] = Officer{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r repo) List(ctx context.Context) ([]Post, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted`+groupBy+` ORDER BY lower(b.name), lower(x.name)`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Post, error) {
	if forUpdate { // lock the row first: FOR UPDATE does not go with GROUP BY
		var id string
		if err := r.db.Q(ctx).QueryRow(ctx, `SELECT id FROM pm.reception_post WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`, code).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Post{}, master.ErrNotFound
			}
			return Post{}, err
		}
	}
	return master.One(ctx, r.db, scan, sel+` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`+groupBy, code)
}

func (r repo) byID(ctx context.Context, id string) (Post, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`+groupBy, id)
}

func (r repo) saveOfficers(ctx context.Context, id string, ids []string) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.reception_post_officer WHERE reception_post_id = $1`, id); err != nil {
		return err
	}
	for i, e := range ids {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.reception_post_officer (reception_post_id, employee_id, seq) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, e, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Post, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.reception_post (code, name, description, is_active, valid_from, valid_to, created_by,
		building_id, kind, floor, open_time, close_time, group_headcount)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11::time, $12::time, $13) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.BuildingID, in.Kind, in.Floor, in.OpenTime, in.CloseTime,
		in.GroupHeadcount).Scan(&id); err != nil {
		return Post{}, err
	}
	if err := r.saveOfficers(ctx, id, in.OfficerIDs); err != nil {
		return Post{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Post, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.reception_post SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		building_id = $7, kind = $8, floor = $9, open_time = $10::time, close_time = $11::time, group_headcount = $12,
		updated_at = now(), updated_by = $13, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.BuildingID, in.Kind, in.Floor, in.OpenTime, in.CloseTime,
		in.GroupHeadcount, actor); err != nil {
		return Post{}, err
	}
	if err := r.saveOfficers(ctx, id, in.OfficerIDs); err != nil {
		return Post{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "reception_post", id, actor)
}

// officers reads several Karyawan in one cell (codes, NIK or names, separated by a comma, semicolon or line).
func officers(db *database.DB) func(context.Context, string) (any, string, error) {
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

// importSpec is the Excel import of Pos Penerimaan.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name", Scope: "buildingCode", ScopeColumn: "building_id", ScopeTable: "building"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPT001"),
			{Header: "Nama Pos", Key: "name", Required: true, Hint: "Maks. 150 karakter. Tidak boleh sama dalam satu gedung.", Example: "Lobi Utama", Width: 22},
			{Header: "Gedung", Key: "buildingCode", Required: true, Convert: master.Lookup(db, "building", "Gedung", "code", "name"), Hint: "Kode atau nama di Gedung & Kantor (sheet Gedung).", Example: "Kantor Pusat", Width: 20},
			{Header: "Jenis Pos", Key: "kind", Choices: master.Labels(Kinds, KindLabels), Convert: master.ByLabel(KindLabels), Hint: "Kosong berarti Lobi / resepsionis.", Example: "Lobi / resepsionis", Width: 18},
			{Header: "Lantai", Key: "floor", Text: true, Hint: "Opsional, maks. 20 karakter.", Example: "1", Width: 8},
			{Header: "Jam Buka", Key: "openTime", Text: true, Hint: "HH:MM jam gedung, menit 00/15/30/45. Kosong berarti 08:00.", Example: "08:00", Width: 10},
			{Header: "Jam Tutup", Key: "closeTime", Text: true, Hint: "HH:MM jam gedung, setelah jam buka. Penutupan hari dimulai di jam ini. Kosong berarti 17:00.", Example: "17:00", Width: 10},
			{Header: "Rombongan Ketua + Jumlah", Key: "groupHeadcount", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: rombongan boleh dicatat ketua dan jumlah orang saja (nama anggota menyusul). Kosong berarti Tidak: nama setiap anggota wajib.", Example: "Tidak", Width: 16},
			{Header: "Petugas", Key: "officerCodes", Convert: officers(db), Hint: "Kode, NIK, atau nama Karyawan yang bertugas di pos ini, pisahkan dengan koma (sheet Karyawan). Mengganti seluruh petugas.", Example: "MKY0001, MKY0002", Width: 40},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			b, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.building WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			e, err := master.ListRows(ctx, db, `SELECT code, nik, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY name`, 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Gedung", Header: []string{"Kode", "Nama"}, Rows: b}, {Sheet: "Karyawan", Header: []string{"Kode", "NIK", "Nama"}, Rows: e}}, nil
		},
	}
}

// ReadRoutes serves the posts in use to every signed-in user (the Buku Tamu service places its officers with it):
//
//	GET /pm/reception-posts   active posts valid today, by building and name: [{code, name, kind, floor, openTime,
//	                          closeTime, groupHeadcount, building{code, name, timeZone}, officers[{id, code, name}]}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/reception-posts", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		type person struct {
			ID   string `json:"id"`
			Code string `json:"code"`
			Name string `json:"name"`
		}
		type building struct {
			Code     string `json:"code"`
			Name     string `json:"name"`
			TimeZone string `json:"timeZone"`
		}
		type item struct {
			Code           string   `json:"code"`
			Name           string   `json:"name"`
			Kind           string   `json:"kind"`
			Floor          *string  `json:"floor"`
			OpenTime       string   `json:"openTime"`
			CloseTime      string   `json:"closeTime"`
			GroupHeadcount bool     `json:"groupHeadcount"`
			Building       building `json:"building"`
			Officers       []person `json:"officers"`
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT x.code, x.name, x.kind, x.floor, to_char(x.open_time, 'HH24:MI'), to_char(x.close_time, 'HH24:MI'),
			x.group_headcount, b.code, b.name, b.time_zone,
			coalesce(array_agg(e.id::text ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
			coalesce(array_agg(e.code ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}'),
			coalesce(array_agg(e.name ORDER BY o.seq) FILTER (WHERE e.id IS NOT NULL), '{}')
			FROM pm.reception_post x JOIN pm.building b ON b.id = x.building_id
			LEFT JOIN pm.reception_post_officer o ON o.reception_post_id = x.id
			LEFT JOIN pm.employee e ON e.id = o.employee_id AND e.is_active AND NOT e.is_deleted
			WHERE x.is_active AND NOT x.is_deleted AND b.is_active AND NOT b.is_deleted
			AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)
			GROUP BY x.id, b.code, b.name, b.time_zone ORDER BY lower(b.name), lower(x.name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []item{}
		for rows.Next() {
			var x item
			var ids, codes, names []string
			if err := rows.Scan(&x.Code, &x.Name, &x.Kind, &x.Floor, &x.OpenTime, &x.CloseTime, &x.GroupHeadcount, &x.Building.Code, &x.Building.Name,
				&x.Building.TimeZone, &ids, &codes, &names); err != nil {
				return err
			}
			x.Officers = make([]person, len(ids))
			for i := range ids {
				x.Officers[i] = person{ID: ids[i], Code: codes[i], Name: names[i]}
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
