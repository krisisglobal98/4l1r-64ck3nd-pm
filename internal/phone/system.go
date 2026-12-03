package phone

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Sistem Telepon (menu pm.phoneSystem): a telephone system (PBX) of the company. Its buildings share one numbering
// (an extension number is unique per system); the default system serves every building no other system lists, so a
// company with one PBX sets nothing. Admins keep the extensions of the system, or of one of its buildings.

// MaxSystemBuildings and MaxSystemAdmins bound the lists of one system.
const (
	MaxSystemBuildings = 200
	MaxSystemAdmins    = 50
)

type SystemBuilding struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type SystemAdmin struct {
	EmployeeCode string  `json:"employeeCode"`
	EmployeeName string  `json:"employeeName"` // read only
	BuildingCode *string `json:"buildingCode"` // nil: every building of the system
	BuildingName *string `json:"buildingName"` // read only
}

type System struct {
	record.Base
	IsDefault     bool             `json:"isDefault"`
	MainNumber    *string          `json:"mainNumber"`
	ExtMinLength  int              `json:"extMinLength"`
	ExtMaxLength  int              `json:"extMaxLength"`
	ExtPrefixes   *string          `json:"extPrefixes"` // "2" or "1, 2, 3": the digits an extension starts with; nil: any
	DidPrefix     *string          `json:"didPrefix"`   // direct dialling: outside number = prefix + extension; nil: main number, then extension
	BuildingCodes []string         `json:"buildingCodes"`
	Buildings     []SystemBuilding `json:"buildings"` // read only, in the order of BuildingCodes
	Admins        []SystemAdmin    `json:"admins"`
	buildingIDs   []string
}

type adminIn struct {
	EmployeeCode, EmployeeID string
	BuildingCode, BuildingID *string
}

type SystemInput struct {
	record.Input
	IsDefault     bool
	MainNumber    *string
	ExtMinLength  int
	ExtMaxLength  int
	ExtPrefixes   *string
	DidPrefix     *string
	BuildingCodes []string
	BuildingIDs   []string
	Admins        []adminIn
}

func lengthOr(v record.Values, key, label string, def int, p *record.Problems) int {
	n := record.OptionalInt(v, key, label, 1, p)
	switch {
	case n == nil:
		return def
	case *n > 8:
		p.Add(key, fmt.Sprintf("%s paling banyak 8 digit.", label))
		return def
	}
	return *n
}

func ParseSystem(v record.Values) (SystemInput, record.Problems) {
	var p record.Problems
	in := SystemInput{Input: record.ParseInput(v, &p)}
	in.IsDefault = record.Bool(v, "isDefault", "Sistem bawaan", false, &p)
	in.MainNumber = record.OptionalPhone(v, "mainNumber", "Nomor kantor", &p)
	in.ExtMinLength = lengthOr(v, "extMinLength", "Panjang nomor terpendek", 3, &p)
	in.ExtMaxLength = lengthOr(v, "extMaxLength", "Panjang nomor terpanjang", 5, &p)
	if !p.Has("extMinLength") && !p.Has("extMaxLength") && in.ExtMaxLength < in.ExtMinLength {
		p.Add("extMaxLength", "Panjang terpanjang tidak boleh kurang dari panjang terpendek.")
	}
	in.ExtPrefixes = parsePrefixes(v, &p)
	in.DidPrefix = record.OptionalText(v, "didPrefix", "Awalan nomor langsung", 20, &p)
	if in.DidPrefix != nil && !p.Has("didPrefix") && !didFormat.MatchString(*in.DidPrefix) {
		p.Add("didPrefix", "Awalan nomor langsung berisi angka, spasi, ( ) atau -, boleh diawali +, mis. +62 411 55.")
	}
	in.BuildingCodes = record.Codes(v, "buildingCodes", "Gedung", &p)
	if len(in.BuildingCodes) > MaxSystemBuildings {
		p.Add("buildingCodes", fmt.Sprintf("Gedung paling banyak %d.", MaxSystemBuildings))
	}
	for i, r := range record.Rows(v, "admins", "Pengelola", MaxSystemAdmins, &p) {
		var q record.Problems
		a := adminIn{EmployeeCode: record.RequiredText(r, "employeeCode", "Karyawan", record.MaxCode, &q),
			BuildingCode: record.OptionalText(r, "buildingCode", "Gedung", record.MaxCode, &q)}
		record.AddRow(&p, "admins", "Pengelola", i, q)
		in.Admins = append(in.Admins, a)
	}
	return in, p
}

var didFormat = regexp.MustCompile(`^\+?[0-9][0-9 ()-]{0,18}$`)

// parsePrefixes reads the leading digits allowed for extensions: one to three digits each, separated by commas or
// spaces, written back as "1, 2, 3"; nil when blank.
func parsePrefixes(v record.Values, p *record.Problems) *string {
	s := record.OptionalText(v, "extPrefixes", "Awalan nomor ekstensi", 30, p)
	if s == nil || p.Has("extPrefixes") {
		return nil
	}
	var out []string
	for _, x := range strings.FieldsFunc(*s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if !digits.MatchString(x) || len(x) > 3 {
			p.Add("extPrefixes", "Awalan nomor ekstensi berisi angka 1–3 digit, pisahkan dengan koma, mis. 2 atau 1, 2, 3.")
			return nil
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return nil
	}
	joined := strings.Join(out, ", ")
	return &joined
}

// prefixesOf splits a stored "1, 2, 3".
func prefixesOf(s *string) []string {
	if s == nil {
		return nil
	}
	return strings.Split(*s, ", ")
}

func systemValues(x System) record.Values {
	v := record.ValuesOf(x.Base)
	codes := make([]any, len(x.BuildingCodes))
	for i, c := range x.BuildingCodes {
		codes[i] = c
	}
	admins := make([]any, len(x.Admins))
	for i, a := range x.Admins {
		admins[i] = map[string]any{"employeeCode": a.EmployeeCode, "buildingCode": record.Opt(a.BuildingCode)}
	}
	v["isDefault"], v["mainNumber"], v["extMinLength"], v["extMaxLength"] = x.IsDefault, record.Opt(x.MainNumber), x.ExtMinLength, x.ExtMaxLength
	v["extPrefixes"], v["didPrefix"] = record.Opt(x.ExtPrefixes), record.Opt(x.DidPrefix)
	v["buildingCodes"], v["admins"] = codes, admins
	return v
}

func NewSystems(db *database.DB) *master.Service[System, SystemInput] {
	return &master.Service[System, SystemInput]{
		Spec: master.Spec[System, SystemInput]{
			Menu: "pm.phoneSystem", Table: "phone_system", Noun: "Sistem telepon", Import: systemImport(db),
			Base: func(x *System) *record.Base { return &x.Base }, Values: systemValues, Parse: ParseSystem,
			SetCode: func(in *SystemInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *SystemInput, stored *System, p record.Problems) (record.Problems, error) {
				return checkSystem(ctx, db, in, stored, p)
			},
			BeforeDelete: func(ctx context.Context, x System) error {
				if x.IsDefault {
					return apperr.Conflict("DEFAULT_SYSTEM", fmt.Sprintf("%s adalah sistem bawaan dan tidak dapat dihapus. Jadikan sistem lain bawaan lebih dulu.", x.Name))
				}
				return nil
			},
		},
		Repo: systemRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func checkSystem(ctx context.Context, db *database.DB, in *SystemInput, stored *System, p record.Problems) (record.Problems, error) {
	self := ""
	var kept []string
	if stored != nil {
		self, kept = stored.ID, stored.buildingIDs
	}
	if stored != nil && stored.IsDefault && !in.IsDefault {
		p.Add("isDefault", "Sistem bawaan tidak dapat dilepas begitu saja; jadikan sistem lain bawaan, maka sistem ini ikut lepas.")
	}
	if (in.IsDefault || stored != nil && stored.IsDefault) && !in.Active {
		p.Add("active", "Sistem bawaan tidak dapat dinonaktifkan.")
	}
	if !in.IsDefault && len(in.BuildingCodes) == 0 && !p.Has("buildingCodes") {
		p.Add("buildingCodes", "Pilih gedung yang dilayani sistem ini (sistem bawaan melayani semua gedung yang tidak dipilih di sistem lain).")
	}
	in.BuildingIDs = nil
	names := map[string]string{} // building id → name, of this system's buildings
	for _, c := range in.BuildingCodes {
		var keep *string
		if r, err := refs.Lookup(ctx, db, "building", c); err == nil && slices.Contains(kept, r.ID) {
			keep = &r.ID
		}
		code := c
		b, err := refs.Pick(ctx, db, "building", "buildingCodes", "Gedung", &code, keep, &p)
		if err != nil {
			return p, err
		}
		if b == nil || slices.Contains(in.BuildingIDs, b.ID) {
			continue
		}
		var other string
		err = db.Q(ctx).QueryRow(ctx, `SELECT s.name FROM pm.phone_system_building sb JOIN pm.phone_system s ON s.id = sb.phone_system_id
			WHERE sb.building_id = $1 AND s.id::text <> $2 AND NOT s.is_deleted`, b.ID, self).Scan(&other)
		switch {
		case err == nil:
			p.Add("buildingCodes", fmt.Sprintf("Gedung %s sudah dilayani %s; lepaskan dari sana lebih dulu.", b.Name, other))
		case !errors.Is(err, pgx.ErrNoRows):
			return p, err
		}
		in.BuildingIDs = append(in.BuildingIDs, b.ID)
		names[b.ID] = b.Name
	}
	for i := range in.Admins {
		a := &in.Admins[i]
		code := a.EmployeeCode
		if code != "" {
			e, err := refs.Pick(ctx, db, "employee", record.RowField("admins", i, "employeeCode"), "Karyawan", &code, nil, &p)
			if err != nil {
				return p, err
			}
			if e != nil {
				a.EmployeeID = e.ID
			}
		}
		if a.BuildingCode == nil {
			continue
		}
		field := record.RowField("admins", i, "buildingCode")
		b, err := refs.Pick(ctx, db, "building", field, "Gedung", a.BuildingCode, nil, &p)
		if err != nil {
			return p, err
		}
		if b == nil {
			continue
		}
		a.BuildingID = &b.ID
		if _, mine := names[b.ID]; mine {
			continue
		}
		if !in.IsDefault {
			p.Add(field, fmt.Sprintf("Pengelola baris %d: gedung %s tidak dilayani sistem ini.", i+1, b.Name))
			continue
		}
		var listed bool // the default system serves the buildings no other system lists
		if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.phone_system_building sb JOIN pm.phone_system s ON s.id = sb.phone_system_id
			WHERE sb.building_id = $1 AND s.id::text <> $2 AND NOT s.is_deleted)`, b.ID, self).Scan(&listed); err != nil {
			return p, err
		}
		if listed {
			p.Add(field, fmt.Sprintf("Pengelola baris %d: gedung %s dilayani sistem lain.", i+1, b.Name))
		}
	}
	seen := map[string]int{}
	for i, a := range in.Admins {
		key := a.EmployeeID + "/"
		if a.BuildingID != nil {
			key += *a.BuildingID
		}
		if j, dup := seen[key]; dup && a.EmployeeID != "" {
			p.Add(record.RowField("admins", i, "employeeCode"), fmt.Sprintf("Pengelola baris %d sama dengan baris %d.", i+1, j+1))
		}
		seen[key] = i
	}
	if in.Name != "" && !p.Has("name") {
		other, err := refs.Duplicate(ctx, db, "phone_system", "name", in.Name, self, true)
		if err != nil {
			return p, err
		}
		if other != "" {
			p.Add("name", fmt.Sprintf("Nama %s sudah dipakai sistem telepon lain.", in.Name))
		}
	}
	return p, nil
}

type systemRepo struct{ db *database.DB }

var systemSel = `SELECT ` + record.ColumnsAs("x") + `, x.is_default, x.main_number, x.ext_min_length, x.ext_max_length, x.ext_prefixes, x.did_prefix,
	coalesce((SELECT array_agg(b.code ORDER BY sb.seq) FROM pm.phone_system_building sb JOIN pm.building b ON b.id = sb.building_id WHERE sb.phone_system_id = x.id), '{}'),
	coalesce((SELECT array_agg(b.name ORDER BY sb.seq) FROM pm.phone_system_building sb JOIN pm.building b ON b.id = sb.building_id WHERE sb.phone_system_id = x.id), '{}'),
	coalesce((SELECT array_agg(b.id::text ORDER BY sb.seq) FROM pm.phone_system_building sb JOIN pm.building b ON b.id = sb.building_id WHERE sb.phone_system_id = x.id), '{}'),
	coalesce((SELECT json_agg(json_build_object('employeeCode', e.code, 'employeeName', e.name, 'buildingCode', b.code, 'buildingName', b.name) ORDER BY a.seq)
		FROM pm.phone_system_admin a JOIN pm.employee e ON e.id = a.employee_id LEFT JOIN pm.building b ON b.id = a.building_id
		WHERE a.phone_system_id = x.id), '[]')
	FROM pm.phone_system x`

func scanSystem(row pgx.Row) (System, error) {
	var x System
	var names []string
	if err := x.Scan(row, &x.IsDefault, &x.MainNumber, &x.ExtMinLength, &x.ExtMaxLength, &x.ExtPrefixes, &x.DidPrefix, &x.BuildingCodes, &names, &x.buildingIDs, &x.Admins); err != nil {
		return x, err
	}
	x.Buildings = make([]SystemBuilding, len(x.BuildingCodes))
	for i, c := range x.BuildingCodes {
		x.Buildings[i] = SystemBuilding{Code: c, Name: names[i]}
	}
	return x, nil
}

func (r systemRepo) List(ctx context.Context) ([]System, error) {
	return master.Rows(ctx, r.db, scanSystem, systemSel+` WHERE NOT x.is_deleted ORDER BY x.is_default DESC, lower(x.name)`)
}

func (r systemRepo) Get(ctx context.Context, code string, forUpdate bool) (System, error) {
	q := systemSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanSystem, q, code)
}

func (r systemRepo) byID(ctx context.Context, id string) (System, error) {
	return master.One(ctx, r.db, scanSystem, systemSel+` WHERE x.id = $1`, id)
}

// save writes the lists of system id, makes it the only default when asked, and refuses the change when two
// extensions would then share a number in one system.
func (r systemRepo) save(ctx context.Context, id string, in SystemInput) error {
	if in.IsDefault {
		if _, err := r.db.Q(ctx).Exec(ctx, `UPDATE pm.phone_system SET is_default = false, updated_at = now(), version = version + 1
			WHERE is_default AND id <> $1 AND NOT is_deleted`, id); err != nil {
			return err
		}
		if _, err := r.db.Q(ctx).Exec(ctx, `UPDATE pm.phone_system SET is_default = true WHERE id = $1`, id); err != nil {
			return err
		}
	}
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.phone_system_building WHERE phone_system_id = $1`, id); err != nil {
		return err
	}
	for i, b := range in.BuildingIDs {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_system_building (phone_system_id, building_id, seq) VALUES ($1, $2, $3)`, id, b, i+1); err != nil {
			return err
		}
	}
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.phone_system_admin WHERE phone_system_id = $1`, id); err != nil {
		return err
	}
	for i, a := range in.Admins {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_system_admin (phone_system_id, seq, employee_id, building_id) VALUES ($1, $2, $3, $4)`,
			id, i+1, a.EmployeeID, a.BuildingID); err != nil {
			return err
		}
	}
	return clashes(ctx, r.db)
}

// clashes refuses a state where two live extensions share a number in one system (after buildings move between
// systems, or another system becomes the default).
func clashes(ctx context.Context, db *database.DB) error {
	rows, err := db.Q(ctx).Query(ctx, `WITH eff AS (SELECT e.code, e.number, `+effectiveSystem+` AS sys FROM pm.phone_extension e
		WHERE NOT e.is_deleted AND e.line_status <> 'inactive')
		SELECT number, string_agg(code, ', ' ORDER BY code) FROM eff GROUP BY sys, number HAVING count(*) > 1 ORDER BY number LIMIT 5`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var number, codes string
		if err := rows.Scan(&number, &codes); err != nil {
			return err
		}
		found = append(found, fmt.Sprintf("%s (%s)", number, codes))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(found) > 0 {
		return apperr.Validation(record.Problems{{Field: "buildingCodes", Message: fmt.Sprintf(
			"Perubahan ini membuat nomor ekstensi bentrok dalam satu sistem: %s. Ubah nomor ekstensinya dulu.", strings.Join(found, "; "))}})
	}
	return nil
}

func (r systemRepo) Insert(ctx context.Context, in SystemInput, actor string) (System, error) {
	if err := serialize(ctx, r.db); err != nil {
		return System{}, err
	}
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.phone_system (code, name, description, is_active, valid_from, valid_to, created_by,
		main_number, ext_min_length, ext_max_length, ext_prefixes, did_prefix) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.MainNumber, in.ExtMinLength, in.ExtMaxLength, in.ExtPrefixes,
		in.DidPrefix).Scan(&id); err != nil {
		return System{}, err
	}
	if err := r.save(ctx, id, in); err != nil {
		return System{}, err
	}
	return r.byID(ctx, id)
}

func (r systemRepo) Update(ctx context.Context, id string, in SystemInput, actor string) (System, error) {
	if err := serialize(ctx, r.db); err != nil {
		return System{}, err
	}
	if err := master.Exec(ctx, r.db, `UPDATE pm.phone_system SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		main_number = $7, ext_min_length = $8, ext_max_length = $9, ext_prefixes = $11, did_prefix = $12, updated_at = now(), updated_by = $10,
		version = version + 1 WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.MainNumber, in.ExtMinLength,
		in.ExtMaxLength, actor, in.ExtPrefixes, in.DidPrefix); err != nil {
		return System{}, err
	}
	if err := r.save(ctx, id, in); err != nil {
		return System{}, err
	}
	return r.byID(ctx, id)
}

// SoftDelete frees the system's buildings (the default system serves them again) and drops its admins.
func (r systemRepo) SoftDelete(ctx context.Context, id, actor string) error {
	if err := serialize(ctx, r.db); err != nil {
		return err
	}
	if err := master.SoftDelete(ctx, r.db, "phone_system", id, actor); err != nil {
		return err
	}
	for _, t := range []string{"phone_system_building", "phone_system_admin"} {
		if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.`+t+` WHERE phone_system_id = $1`, id); err != nil {
			return err
		}
	}
	return clashes(ctx, r.db)
}

// buildingsCell reads several Gedung in one cell (codes or names, separated by a comma, semicolon or line).
func buildingsCell(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "building", "Gedung", "code", "name")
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

func systemImport(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTL001"),
			master.NameColumn("Nama Sistem", "PBX Kantor Pusat"),
			{Header: "Sistem Bawaan", Key: "isDefault", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: melayani semua gedung yang tidak dipilih di sistem lain. Hanya satu sistem bawaan; memilih Ya melepas yang lama. Kosong berarti Tidak.", Example: "Tidak", Width: 14},
			{Header: "Nomor Kantor", Key: "mainNumber", Text: true, Hint: "Nomor yang diputar dari luar sebelum ekstensi, mis. +62 761 123456. Opsional.", Example: "+62 761 123456", Width: 18},
			{Header: "Panjang Terpendek", Key: "extMinLength", Convert: master.Integer, Hint: "Digit nomor ekstensi paling sedikit, 1–8. Kosong berarti 3.", Example: "3", Width: 12},
			{Header: "Panjang Terpanjang", Key: "extMaxLength", Convert: master.Integer, Hint: "Digit nomor ekstensi paling banyak, 1–8. Kosong berarti 5.", Example: "4", Width: 12},
			{Header: "Awalan Ekstensi", Key: "extPrefixes", Text: true, Hint: "Digit awal nomor ekstensi sistem ini, pisahkan dengan koma, mis. 2 atau 1, 2, 3. Kosong: bebas.", Example: "2", Width: 14},
			{Header: "Awalan Nomor Langsung", Key: "didPrefix", Text: true, Hint: "Bila PBX mendukung panggilan langsung dari luar: awalan + ekstensi, mis. +62 411 55 (3301 → +62 411 553301). Opsional.", Example: "", Width: 20},
			{Header: "Gedung", Key: "buildingCodes", Convert: buildingsCell(db), Hint: "Kode atau nama gedung yang dilayani, pisahkan dengan koma (sheet Gedung). Mengganti seluruh daftar. Pengelola diatur di form.", Example: "MGD001, MGD002", Width: 30},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			b, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.building WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Gedung", Header: []string{"Kode", "Nama"}, Rows: b}}, nil
		},
	}
}
