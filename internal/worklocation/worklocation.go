// Package worklocation is the master "Lokasi Kerja" (Employee Management, menu pm.workLocation): where people work —
// the head office, a branch, a plantation or mill site, a warehouse, or remote work — with its city, address, the unit
// it belongs to and the Gedung inside it (a building is in one location at most). An employee's work location
// (Karyawan, and later the assignments of Employee Management) points here; the directory and the reports group by it.
package worklocation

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

// Kinds of location.
var Kinds = []string{"head_office", "office", "site", "plant", "warehouse", "remote", "other"}

// KindLabels name the kinds as the form and the Excel template show them.
var KindLabels = map[string]string{"head_office": "Kantor pusat", "office": "Kantor cabang / perwakilan", "site": "Lokasi operasional (kebun, tambang, proyek)",
	"plant": "Pabrik", "warehouse": "Gudang", "remote": "Kerja jarak jauh", "other": "Lainnya"}

// MaxBuildings is the most buildings one location lists.
const MaxBuildings = 50

// Building is a building of the location (read only, in the order of BuildingCodes).
type Building struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type Location struct {
	record.Base
	Kind          string     `json:"kind"`
	CityCode      *string    `json:"cityCode"`
	CityName      *string    `json:"cityName"` // read only
	Address       *string    `json:"address"`
	UnitCode      *string    `json:"unitCode"`
	UnitName      *string    `json:"unitName"` // read only
	BuildingCodes []string   `json:"buildingCodes"`
	Buildings     []Building `json:"buildings"`
	cityID        *string
	unitID        *string
	buildingIDs   []string
}

type Input struct {
	record.Input
	Kind          string
	CityCode      *string
	CityID        *string
	Address       *string
	UnitCode      *string
	UnitID        *string
	BuildingCodes []string
	BuildingIDs   []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Kind = record.ChoiceOr(v, "kind", "Jenis lokasi", Kinds, "office", &p)
	in.CityCode = record.OptionalText(v, "cityCode", "Kota", record.MaxCode, &p)
	in.Address = record.OptionalText(v, "address", "Alamat", 500, &p)
	in.UnitCode = record.OptionalText(v, "unitCode", "Unit organisasi", record.MaxCode, &p)
	in.BuildingCodes = record.Codes(v, "buildingCodes", "Gedung", &p)
	if len(in.BuildingCodes) > MaxBuildings {
		p.Add("buildingCodes", fmt.Sprintf("Gedung paling banyak %d.", MaxBuildings))
	}
	if in.Kind != "remote" && in.CityCode == nil && !p.Has("cityCode") {
		p.Add("cityCode", "Pilih kota lokasi kerja (kosong hanya untuk kerja jarak jauh).")
	}
	return in, p
}

func values(x Location) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.BuildingCodes))
	for i, c := range x.BuildingCodes {
		codes[i] = c
	}
	v["kind"], v["cityCode"], v["address"], v["unitCode"], v["buildingCodes"] = x.Kind, record.Opt(x.CityCode), record.Opt(x.Address), record.Opt(x.UnitCode), codes
	return v
}

func New(db *database.DB) *master.Service[Location, Input] {
	return &master.Service[Location, Input]{
		Spec: master.Spec[Location, Input]{
			Menu: "pm.workLocation", Table: "work_location", Noun: "Lokasi kerja", Import: importSpec(db),
			// Two locations taking the same building check, then insert: one line of writes keeps the second out.
			Serialize: true,
			Base:      func(x *Location) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Location, p record.Problems) (record.Problems, error) {
				return check(ctx, db, in, stored, p)
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func check(ctx context.Context, db *database.DB, in *Input, stored *Location, p record.Problems) (record.Problems, error) {
	self := ""
	var keptCity, keptUnit *string
	var keptBuildings []string
	if stored != nil {
		self, keptCity, keptUnit, keptBuildings = stored.ID, stored.cityID, stored.unitID, stored.buildingIDs
	}
	c, err := refs.Pick(ctx, db, "city", "cityCode", "Kota", in.CityCode, keptCity, &p)
	if err != nil {
		return p, err
	}
	if c != nil {
		in.CityID = &c.ID
	}
	u, err := refs.Pick(ctx, db, "org_unit", "unitCode", "Unit organisasi", in.UnitCode, keptUnit, &p)
	if err != nil {
		return p, err
	}
	if u != nil {
		in.UnitID = &u.ID
	}
	seen := map[string]bool{}
	for _, code := range in.BuildingCodes {
		if p.Has("buildingCodes") {
			break
		}
		r, err := refs.Lookup(ctx, db, "building", code)
		switch {
		case errors.Is(err, refs.ErrNotFound):
			p.Add("buildingCodes", fmt.Sprintf("Gedung \"%s\" tidak ditemukan.", code))
			continue
		case err != nil:
			return p, err
		}
		kept := false
		for _, id := range keptBuildings {
			kept = kept || id == r.ID
		}
		if !r.Active && !kept {
			p.Add("buildingCodes", fmt.Sprintf("Gedung %s nonaktif; lepaskan dari daftar.", r.Name))
			continue
		}
		if seen[r.ID] {
			p.Add("buildingCodes", fmt.Sprintf("Gedung %s tercantum dua kali.", r.Name))
			continue
		}
		seen[r.ID] = true
		var other string
		err = db.Q(ctx).QueryRow(ctx, `SELECT l.name FROM pm.work_location_building lb JOIN pm.work_location l ON l.id = lb.work_location_id
			WHERE lb.building_id = $1 AND NOT l.is_deleted AND l.id::text <> $2`, r.ID, self).Scan(&other)
		switch {
		case err == nil:
			p.Add("buildingCodes", fmt.Sprintf("Gedung %s sudah termasuk lokasi kerja %s; lepaskan dari sana lebih dulu.", r.Name, other))
			continue
		case !errors.Is(err, pgx.ErrNoRows):
			return p, err
		}
		in.BuildingIDs = append(in.BuildingIDs, r.ID)
	}
	if in.Name != "" && !p.Has("name") {
		other, err := refs.Duplicate(ctx, db, "work_location", "name", in.Name, self, true)
		if err != nil {
			return p, err
		}
		if other != "" {
			p.Add("name", fmt.Sprintf("Lokasi kerja %s sudah ada.", in.Name))
		}
	}
	return p, nil
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.kind, c.code, c.name, x.address, u.code, u.name, x.city_id, x.org_unit_id,
	coalesce((SELECT array_agg(b.code ORDER BY lb.seq) FROM pm.work_location_building lb JOIN pm.building b ON b.id = lb.building_id WHERE lb.work_location_id = x.id), '{}'),
	coalesce((SELECT array_agg(b.name ORDER BY lb.seq) FROM pm.work_location_building lb JOIN pm.building b ON b.id = lb.building_id WHERE lb.work_location_id = x.id), '{}'),
	coalesce((SELECT array_agg(b.id::text ORDER BY lb.seq) FROM pm.work_location_building lb JOIN pm.building b ON b.id = lb.building_id WHERE lb.work_location_id = x.id), '{}')
	FROM pm.work_location x LEFT JOIN pm.city c ON c.id = x.city_id LEFT JOIN pm.org_unit u ON u.id = x.org_unit_id`

func scan(row pgx.Row) (Location, error) {
	var x Location
	var names []string
	if err := x.Scan(row, &x.Kind, &x.CityCode, &x.CityName, &x.Address, &x.UnitCode, &x.UnitName, &x.cityID, &x.unitID,
		&x.BuildingCodes, &names, &x.buildingIDs); err != nil {
		return x, err
	}
	x.Buildings = make([]Building, len(x.BuildingCodes))
	for i, c := range x.BuildingCodes {
		x.Buildings[i] = Building{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r repo) List(ctx context.Context) ([]Location, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY lower(x.name)`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Location, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Location, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) buildings(ctx context.Context, id string, ids []string) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.work_location_building WHERE work_location_id = $1`, id); err != nil {
		return err
	}
	for i, b := range ids {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.work_location_building (work_location_id, building_id, seq) VALUES ($1, $2, $3)`, id, b, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Location, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.work_location (code, name, description, is_active, valid_from, valid_to, created_by,
		kind, city_id, address, org_unit_id) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Kind, in.CityID, in.Address, in.UnitID).Scan(&id); err != nil {
		return Location{}, err
	}
	if err := r.buildings(ctx, id, in.BuildingIDs); err != nil {
		return Location{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Location, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.work_location SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		kind = $7, city_id = $8, address = $9, org_unit_id = $10, updated_at = now(), updated_by = $11, version = version + 1
		WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Kind, in.CityID, in.Address, in.UnitID, actor); err != nil {
		return Location{}, err
	}
	if err := r.buildings(ctx, id, in.BuildingIDs); err != nil {
		return Location{}, err
	}
	return r.byID(ctx, id)
}

// SoftDelete frees the location's buildings for another location.
func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	if err := master.SoftDelete(ctx, r.db, "work_location", id, actor); err != nil {
		return err
	}
	_, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.work_location_building WHERE work_location_id = $1`, id)
	return err
}
