// Package dimension holds the masters "Dimensi" (menu pm.dimension) and "Nilai Dimensi" (menu pm.dimensionValue) of
// Keuangan & Pajak: the analytical dimensions a journal line carries besides its account (Accounting & Finance
// concept, K18: generic for every business). Three core dimensions come with every company: Cost Center (the units of
// the organisation), Profit Center and Proyek. A company adds its own, with a hierarchy where it needs one: a
// plantation Estate > Afdeling > Blok and Aktivitas, a factory Pusat Kerja, a distributor Wilayah Penjualan. A value
// may carry attributes (a block's status TBM/TM, its area) that the Accounting rules read.
package dimension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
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

var (
	Sources      = []string{"org_unit", "list"}
	SourceLabels = map[string]string{"org_unit": "Unit organisasi", "list": "Daftar nilai sendiri"}
	aliasRe      = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// Core are the dimensions every company has (seeded by the tenant provisioning): alias, name, source.
var Core = []struct{ Alias, Name, Source, Description string }{
	{"CC", "Cost Center", "org_unit", "Unit yang bertanggung jawab atas biaya (unit organisasi)."},
	{"PC", "Profit Center", "list", "Tempat laba diukur, mis. cabang atau lini bisnis."},
	{"PRJ", "Proyek", "list", "Inisiatif dengan awal dan akhir, punya anggaran sendiri."},
}

type Dimension struct {
	record.Base
	Alias            string   `json:"alias"`
	Kind             string   `json:"kind"`
	ValueSource      string   `json:"valueSource"`
	ParentID         *string  `json:"parentId"`
	ParentCode       *string  `json:"parentCode"`
	ParentAlias      *string  `json:"parentAlias"`
	SortOrder        int      `json:"sortOrder"`
	AllEntities      bool     `json:"allEntities"`
	LegalEntityCodes []string `json:"legalEntityCodes"`
}

type Input struct {
	record.Input
	Alias, ValueSource string
	ParentCode         *string
	SortOrder          int
	AllEntities        bool
	LegalEntityCodes   []string
	ParentID           *string
	entityIDs          []string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Alias = strings.ToUpper(strings.TrimSpace(record.RequiredText(v, "alias", "Singkatan", 20, &p)))
	if in.Alias != "" && !aliasRe.MatchString(in.Alias) {
		p.Add("alias", "Singkatan diawali huruf besar, lalu huruf besar, angka, atau garis bawah, mis. ESTATE.")
	}
	in.ValueSource = record.ChoiceOr(v, "valueSource", "Sumber nilai", Sources, "list", &p)
	in.ParentCode = record.OptionalText(v, "parentCode", "Dimensi induk", record.MaxCode, &p)
	in.SortOrder = 100
	if n := record.OptionalInt(v, "sortOrder", "Urutan", 0, &p); n != nil {
		in.SortOrder = *n
	}
	in.AllEntities = record.Bool(v, "allEntities", "Semua badan hukum", true, &p)
	in.LegalEntityCodes = record.Codes(v, "legalEntityCodes", "Badan hukum", &p)
	if !in.AllEntities && len(in.LegalEntityCodes) == 0 && !p.Has("legalEntityCodes") {
		p.Add("legalEntityCodes", "Pilih badan hukum yang memakai dimensi ini, atau aktifkan Semua badan hukum.")
	}
	if in.ParentCode != nil && in.ValueSource != "list" {
		p.Add("parentCode", "Dimensi bersumber unit organisasi sudah berhierarki sendiri; dimensi induk hanya untuk daftar nilai sendiri.")
	}
	return in, p
}

func values(x Dimension) record.Values {
	v := record.ValuesOf(x.Base)
	v["alias"], v["valueSource"], v["parentCode"], v["sortOrder"] = x.Alias, x.ValueSource, record.Opt(x.ParentCode), x.SortOrder
	v["allEntities"], v["legalEntityCodes"] = x.AllEntities, x.LegalEntityCodes
	return v
}

func New(db *database.DB) *master.Service[Dimension, Input] {
	return &master.Service[Dimension, Input]{
		Spec: master.Spec[Dimension, Input]{
			Menu: "pm.dimension", Table: "dimension", Noun: "Dimensi", Import: importSpec(db),
			Base: func(x *Dimension) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Dimension, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, stored.ParentID
					if stored.Kind == "core" {
						if in.Alias != stored.Alias {
							p.Add("alias", "Singkatan dimensi inti tidak dapat diubah.")
						}
						if in.ValueSource != stored.ValueSource {
							p.Add("valueSource", "Sumber nilai dimensi inti tidak dapat diubah.")
						}
					}
				}
				if in.Alias != "" && !p.Has("alias") {
					other, err := refs.Duplicate(ctx, db, "dimension", "alias", in.Alias, self, false)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("alias", fmt.Sprintf("Singkatan %s sudah dipakai dimensi %s.", in.Alias, other))
					}
				}
				par, err := refs.Pick(ctx, db, "dimension", "parentCode", "Dimensi induk", in.ParentCode, kept, &p)
				if err != nil {
					return p, err
				}
				if par != nil {
					// The parent must not sit below this dimension (no loop), and must list its own values.
					var source string
					if err := db.Q(ctx).QueryRow(ctx, `SELECT value_source FROM pm.dimension WHERE id = $1`, par.ID).Scan(&source); err != nil {
						return p, err
					}
					loop := par.ID == self
					if !loop && self != "" {
						if err := db.Q(ctx).QueryRow(ctx, `WITH RECURSIVE up AS (SELECT id, parent_dimension_id FROM pm.dimension WHERE id = $1
							UNION ALL SELECT d.id, d.parent_dimension_id FROM pm.dimension d JOIN up ON d.id = up.parent_dimension_id)
							SELECT EXISTS (SELECT 1 FROM up WHERE id = $2)`, par.ID, self).Scan(&loop); err != nil {
							return p, err
						}
					}
					switch {
					case loop:
						p.Add("parentCode", "Dimensi induk tidak boleh dimensi ini sendiri atau dimensi di bawahnya.")
					case source != "list":
						p.Add("parentCode", fmt.Sprintf("%s bersumber unit organisasi; pilih dimensi dengan daftar nilai sendiri.", par.Name))
					default:
						in.ParentID = &par.ID
					}
				}
				in.entityIDs = nil
				if !in.AllEntities {
					for _, c := range in.LegalEntityCodes {
						e, err := refs.Pick(ctx, db, "legal_entity", "legalEntityCodes", "Badan hukum", &c, nil, &p)
						if err != nil {
							return p, err
						}
						if e != nil {
							in.entityIDs = append(in.entityIDs, e.ID)
						}
					}
				}
				return p, nil
			},
			BeforeDelete: func(_ context.Context, stored Dimension) error {
				if stored.Kind == "core" {
					return apperr.Conflict("CORE_DIMENSION", fmt.Sprintf("%s adalah dimensi inti; tidak dapat dihapus. Nonaktifkan saja.", stored.Name))
				}
				return nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.alias, x.kind, x.value_source, x.parent_dimension_id, pa.code, pa.alias, x.sort_order, x.all_entities,
	coalesce((SELECT array_agg(e.code ORDER BY e.code) FROM pm.dimension_entity de JOIN pm.legal_entity e ON e.id = de.legal_entity_id WHERE de.dimension_id = x.id), '{}')
	FROM pm.dimension x LEFT JOIN pm.dimension pa ON pa.id = x.parent_dimension_id`

func scan(row pgx.Row) (Dimension, error) {
	var x Dimension
	return x, x.Scan(row, &x.Alias, &x.Kind, &x.ValueSource, &x.ParentID, &x.ParentCode, &x.ParentAlias, &x.SortOrder, &x.AllEntities, &x.LegalEntityCodes)
}

func (r repo) List(ctx context.Context) ([]Dimension, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.sort_order, x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Dimension, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Dimension, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) saveEntities(ctx context.Context, id string, in Input) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.dimension_entity WHERE dimension_id = $1`, id); err != nil {
		return err
	}
	for _, e := range in.entityIDs {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.dimension_entity (dimension_id, legal_entity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, e); err != nil {
			return err
		}
	}
	return nil
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Dimension, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.dimension (code, name, description, is_active, valid_from, valid_to, created_by,
		alias, kind, value_source, parent_dimension_id, sort_order, all_entities)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, 'custom', $9, $10, $11, $12) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Alias, in.ValueSource, in.ParentID, in.SortOrder, in.AllEntities).Scan(&id); err != nil {
		return Dimension{}, err
	}
	if err := r.saveEntities(ctx, id, in); err != nil {
		return Dimension{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Dimension, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.dimension SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		alias = $7, value_source = $8, parent_dimension_id = $9, sort_order = $10, all_entities = $11, updated_at = now(), updated_by = $12,
		version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Alias, in.ValueSource, in.ParentID, in.SortOrder, in.AllEntities, actor); err != nil {
		return Dimension{}, err
	}
	if err := r.saveEntities(ctx, id, in); err != nil {
		return Dimension{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "dimension", id, actor)
}

func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "alias", Column: "alias"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MDM004"),
			master.NameColumn("Nama Dimensi", "Estate"),
			{Header: "Singkatan", Key: "alias", Required: true, Text: true, Hint: "Huruf besar, angka, garis bawah; dipakai di peristiwa dan laporan.", Example: "ESTATE", Width: 12},
			{Header: "Sumber Nilai", Key: "valueSource", Choices: master.Labels(Sources, SourceLabels), Convert: master.ByLabel(SourceLabels), Hint: "Kosong = Daftar nilai sendiri.", Example: "Daftar nilai sendiri", Width: 20},
			{Header: "Dimensi Induk", Key: "parentCode", Convert: master.Lookup(db, "dimension", "Dimensi induk", "alias", "code"), Hint: "Singkatan dimensi di atasnya, mis. ESTATE untuk AFDELING. Letakkan induk di baris atas.", Example: "", Width: 14},
			{Header: "Urutan", Key: "sortOrder", Convert: master.Integer, Example: "100", Width: 8},
		}, master.TailColumns()),
	}
}

/* ---------------- Nilai Dimensi ---------------- */

type Value struct {
	record.Base
	DimensionID    string            `json:"dimensionId"`
	DimensionCode  string            `json:"dimensionCode"`
	DimensionAlias string            `json:"dimensionAlias"`
	ParentID       *string           `json:"parentId"`
	ParentCode     *string           `json:"parentCode"`
	ParentName     *string           `json:"parentName"`
	Attributes     map[string]string `json:"attributes"`
	AttributeText  string            `json:"attributeText"`
}

type ValueInput struct {
	record.Input
	DimensionCode string
	ParentCode    *string
	Attributes    map[string]string
	DimensionID   string
	ParentID      *string
}

var attrKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}$`)

// ParseAttributes reads "status=TBM; luas_ha=24.5" (or one pair per line) into a map.
func ParseAttributes(s string) (map[string]string, string) {
	out := map[string]string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		if !ok || !attrKey.MatchString(k) || v == "" || len(v) > 100 {
			return nil, fmt.Sprintf("Atribut \"%s\" tidak terbaca. Tulis kunci=nilai dipisah titik koma, mis. status=TBM; luas_ha=24.5.", part)
		}
		out[k] = v
	}
	if len(out) > 20 {
		return nil, "Paling banyak 20 atribut."
	}
	return out, ""
}

// AttributeText writes attributes back as "a=1; b=2" in key order.
func AttributeText(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, "; ")
}

func ParseValue(v record.Values) (ValueInput, record.Problems) {
	var p record.Problems
	in := ValueInput{Input: record.ParseInput(v, &p)}
	in.DimensionCode = record.RequiredText(v, "dimensionCode", "Dimensi", record.MaxCode, &p)
	in.ParentCode = record.OptionalText(v, "parentCode", "Nilai induk", record.MaxCode, &p)
	in.Attributes = map[string]string{}
	if t := record.OptionalText(v, "attributeText", "Atribut", 2000, &p); t != nil {
		m, why := ParseAttributes(*t)
		if why != "" {
			p.Add("attributeText", why)
		} else {
			in.Attributes = m
		}
	}
	return in, p
}

func valueValues(x Value) record.Values {
	v := record.ValuesOf(x.Base)
	v["dimensionCode"], v["parentCode"], v["attributeText"] = x.DimensionCode, record.Opt(x.ParentCode), x.AttributeText
	return v
}

func NewValues(db *database.DB) *master.Service[Value, ValueInput] {
	return &master.Service[Value, ValueInput]{
		Spec: master.Spec[Value, ValueInput]{
			Menu: "pm.dimensionValue", Table: "dimension_value", Noun: "Nilai dimensi", Import: valueImport(db),
			Base: func(x *Value) *record.Base { return &x.Base }, Values: valueValues, Parse: ParseValue,
			SetCode: func(in *ValueInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *ValueInput, stored *Value, p record.Problems) (record.Problems, error) {
				self := ""
				var keptDim, keptParent *string
				if stored != nil {
					self, keptDim, keptParent = stored.ID, &stored.DimensionID, stored.ParentID
				}
				var dc *string
				if strings.TrimSpace(in.DimensionCode) != "" {
					dc = &in.DimensionCode
				}
				d, err := refs.Pick(ctx, db, "dimension", "dimensionCode", "Dimensi", dc, keptDim, &p)
				if err != nil || d == nil {
					return p, err
				}
				var source string
				var parentDim *string
				if err := db.Q(ctx).QueryRow(ctx, `SELECT value_source, parent_dimension_id FROM pm.dimension WHERE id = $1`, d.ID).Scan(&source, &parentDim); err != nil {
					return p, err
				}
				if source != "list" {
					p.Add("dimensionCode", fmt.Sprintf("Nilai %s diambil dari Unit Organisasi; tidak diisi di sini.", d.Name))
					return p, nil
				}
				in.DimensionID = d.ID
				if stored != nil && stored.DimensionID != d.ID {
					p.Add("dimensionCode", "Dimensi sebuah nilai tidak dapat dipindah; buat nilai baru di dimensi lain.")
				}
				par, err := refs.Pick(ctx, db, "dimension_value", "parentCode", "Nilai induk", in.ParentCode, keptParent, &p)
				if err != nil {
					return p, err
				}
				switch {
				case parentDim != nil && par == nil && !p.Has("parentCode"):
					p.Add("parentCode", fmt.Sprintf("Dimensi %s berinduk; pilih nilai induknya.", d.Name))
				case parentDim == nil && par != nil:
					p.Add("parentCode", fmt.Sprintf("Dimensi %s tidak berinduk; kosongkan nilai induk.", d.Name))
				case par != nil:
					var pd string
					if err := db.Q(ctx).QueryRow(ctx, `SELECT dimension_id FROM pm.dimension_value WHERE id = $1`, par.ID).Scan(&pd); err != nil {
						return p, err
					}
					if pd != *parentDim {
						p.Add("parentCode", fmt.Sprintf("%s bukan nilai dari dimensi induk %s.", par.Name, d.Name))
					} else {
						in.ParentID = &par.ID
					}
				}
				if in.Name != "" && !p.Has("name") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.dimension_value WHERE dimension_id = $1 AND lower(btrim(name)) = lower(btrim($2))
						AND NOT is_deleted AND id::text <> $3`, d.ID, in.Name, self).Scan(&other)
					if err == nil {
						p.Add("name", fmt.Sprintf("Nama %s sudah dipakai nilai %s di dimensi ini.", in.Name, other))
					} else if !errors.Is(err, pgx.ErrNoRows) {
						return p, err
					}
				}
				return p, nil
			},
		},
		Repo: valueRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type valueRepo struct{ db *database.DB }

var valueSel = `SELECT ` + record.ColumnsAs("x") + `, x.dimension_id, d.code, d.alias, x.parent_value_id, pv.code, pv.name, x.attributes
	FROM pm.dimension_value x JOIN pm.dimension d ON d.id = x.dimension_id LEFT JOIN pm.dimension_value pv ON pv.id = x.parent_value_id`

func scanValue(row pgx.Row) (Value, error) {
	var x Value
	var raw []byte
	if err := x.Scan(row, &x.DimensionID, &x.DimensionCode, &x.DimensionAlias, &x.ParentID, &x.ParentCode, &x.ParentName, &raw); err != nil {
		return x, err
	}
	x.Attributes = map[string]string{}
	_ = json.Unmarshal(raw, &x.Attributes)
	x.AttributeText = AttributeText(x.Attributes)
	return x, nil
}

func (r valueRepo) List(ctx context.Context) ([]Value, error) {
	return master.Rows(ctx, r.db, scanValue, valueSel+` WHERE NOT x.is_deleted ORDER BY d.sort_order, d.code, x.name`)
}

func (r valueRepo) Get(ctx context.Context, code string, forUpdate bool) (Value, error) {
	q := valueSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanValue, q, code)
}

func (r valueRepo) byID(ctx context.Context, id string) (Value, error) {
	return master.One(ctx, r.db, scanValue, valueSel+` WHERE x.id = $1`, id)
}

func (r valueRepo) Insert(ctx context.Context, in ValueInput, actor string) (Value, error) {
	attrs, _ := json.Marshal(in.Attributes)
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.dimension_value (code, name, description, is_active, valid_from, valid_to, created_by,
		dimension_id, parent_value_id, attributes) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.DimensionID, in.ParentID, attrs).Scan(&id); err != nil {
		return Value{}, err
	}
	return r.byID(ctx, id)
}

func (r valueRepo) Update(ctx context.Context, id string, in ValueInput, actor string) (Value, error) {
	attrs, _ := json.Marshal(in.Attributes)
	if err := master.Exec(ctx, r.db, `UPDATE pm.dimension_value SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		parent_value_id = $7, attributes = $8, updated_at = now(), updated_by = $9, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.ParentID, attrs, actor); err != nil {
		return Value{}, err
	}
	return r.byID(ctx, id)
}

func (r valueRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "dimension_value", id, actor)
}

func valueImport(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name", Scope: "dimensionCode", ScopeColumn: "dimension_id", ScopeTable: "dimension"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MND00001"),
			master.NameColumn("Nama Nilai", "Blok C-12"),
			{Header: "Dimensi", Key: "dimensionCode", Required: true, Convert: master.Lookup(db, "dimension", "Dimensi", "alias", "code"), Hint: "Singkatan dimensi, mis. BLOK.", Example: "BLOK", Width: 12},
			{Header: "Kode Nilai Induk", Key: "parentCode", Hint: "Kode nilai di dimensi induk (mis. afdeling dari blok). Letakkan induk di baris atas atau unggah dulu.", Example: "MND00003", Width: 16},
			{Header: "Atribut", Key: "attributeText", Hint: "kunci=nilai dipisah titik koma, mis. status=TBM; luas_ha=24.5", Example: "status=TM; luas_ha=24.5", Width: 30},
		}, master.TailColumns()),
	}
}
