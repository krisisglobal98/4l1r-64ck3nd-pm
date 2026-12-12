// Package taxregistration is the master "Tempat Kegiatan Usaha" (Keuangan & Pajak, menu pm.taxRegistration): the tax
// registrations of a legal entity (Accounting & Finance concept, K2 scenario S3). The head office (pusat) has the
// entity's NPWP; each branch has its NITKU (ID TKU Coretax: the NPWP followed by six digits), or an NPWP of the old
// format kept for reference. One legal entity keeps one set of books; its tax documents and tax reconciliation are
// split per registration.
package taxregistration

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/legalentity"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

var Kinds = []string{"pusat", "cabang"}

var KindLabels = map[string]string{"pusat": "Kantor pusat", "cabang": "Cabang"}

type Registration struct {
	record.Base
	EntityID       string  `json:"legalEntityId"`
	EntityCode     string  `json:"legalEntityCode"`
	EntityName     string  `json:"legalEntityName"`
	Kind           string  `json:"kind"`
	NITKU          *string `json:"nitku"`
	OldNPWP        *string `json:"oldNpwp"`
	Address        *string `json:"address"`
	City           *string `json:"city"`
	PKP            bool    `json:"pkp"`
	PPNCentralized bool    `json:"ppnCentralized"`
}

type Input struct {
	record.Input
	EntityCode, Kind    string
	NITKU, OldNPWP      *string
	Address, City       *string
	PKP, PPNCentralized bool
	EntityID            string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.EntityCode = record.RequiredText(v, "legalEntityCode", "Badan hukum", record.MaxCode, &p)
	in.Kind = record.Choice(v, "kind", "Jenis", Kinds, &p)
	if n := record.OptionalText(v, "nitku", "NITKU", 40, &p); n != nil {
		d := legalentity.Digits(*n)
		if len(d) != 22 {
			p.Add("nitku", "NITKU 22 angka: NPWP 16 angka + 6 angka kode tempat usaha.")
		} else {
			in.NITKU = &d
		}
	}
	in.OldNPWP = record.OptionalText(v, "oldNpwp", "NPWP cabang (format lama)", 20, &p)
	in.Address = record.OptionalText(v, "address", "Alamat", 500, &p)
	in.City = record.OptionalText(v, "city", "Kota", 100, &p)
	in.PKP = record.Bool(v, "pkp", "PKP", true, &p)
	in.PPNCentralized = record.Bool(v, "ppnCentralized", "PPN dipusatkan", true, &p)
	return in, p
}

func values(x Registration) record.Values {
	v := record.ValuesOf(x.Base)
	v["legalEntityCode"], v["kind"], v["nitku"], v["oldNpwp"] = x.EntityCode, x.Kind, record.Opt(x.NITKU), record.Opt(x.OldNPWP)
	v["address"], v["city"], v["pkp"], v["ppnCentralized"] = record.Opt(x.Address), record.Opt(x.City), x.PKP, x.PPNCentralized
	return v
}

func New(db *database.DB) *master.Service[Registration, Input] {
	return &master.Service[Registration, Input]{
		Spec: master.Spec[Registration, Input]{
			Menu: "pm.taxRegistration", Table: "tax_registration", Noun: "Tempat kegiatan usaha", Import: importSpec(db),
			Base: func(x *Registration) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Registration, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, &stored.EntityID
				}
				var code *string
				if strings.TrimSpace(in.EntityCode) != "" {
					code = &in.EntityCode
				}
				e, err := refs.Pick(ctx, db, "legal_entity", "legalEntityCode", "Badan hukum", code, kept, &p)
				if err != nil || e == nil {
					return p, err
				}
				in.EntityID = e.ID
				var npwp *string
				if err := db.Q(ctx).QueryRow(ctx, `SELECT npwp FROM pm.legal_entity WHERE id = $1`, e.ID).Scan(&npwp); err != nil {
					return p, err
				}
				if in.NITKU != nil && npwp != nil && !strings.HasPrefix(*in.NITKU, *npwp) && !p.Has("nitku") {
					p.Add("nitku", fmt.Sprintf("NITKU diawali NPWP badan hukumnya (%s).", *npwp))
				}
				if in.Kind == "pusat" && !p.Has("kind") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.tax_registration WHERE legal_entity_id = $1 AND kind = 'pusat' AND NOT is_deleted AND id::text <> $2`, e.ID, self).Scan(&other)
					if err == nil {
						p.Add("kind", fmt.Sprintf("%s sudah punya kantor pusat: %s.", e.Name, other))
					} else if err != pgx.ErrNoRows {
						return p, err
					}
					// The head office's NITKU is the NPWP followed by 000000 (Coretax).
					if in.NITKU == nil && npwp != nil {
						n := *npwp + "000000"
						in.NITKU = &n
					}
				}
				if in.NITKU != nil && !p.Has("nitku") {
					other, err := refs.Duplicate(ctx, db, "tax_registration", "nitku", *in.NITKU, self, false)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("nitku", fmt.Sprintf("NITKU ini sudah dipakai %s.", other))
					}
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.legal_entity_id, e.code, e.name, x.kind, x.nitku, x.old_npwp, x.address, x.city, x.is_pkp, x.ppn_centralized
	FROM pm.tax_registration x JOIN pm.legal_entity e ON e.id = x.legal_entity_id`

func scan(row pgx.Row) (Registration, error) {
	var x Registration
	return x, x.Scan(row, &x.EntityID, &x.EntityCode, &x.EntityName, &x.Kind, &x.NITKU, &x.OldNPWP, &x.Address, &x.City, &x.PKP, &x.PPNCentralized)
}

func (r repo) List(ctx context.Context) ([]Registration, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY e.code, x.kind DESC, x.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Registration, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Registration, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Registration, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.tax_registration (code, name, description, is_active, valid_from, valid_to, created_by,
		legal_entity_id, kind, nitku, old_npwp, address, city, is_pkp, ppn_centralized)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.EntityID, in.Kind, in.NITKU, in.OldNPWP, in.Address, in.City,
		in.PKP, in.PPNCentralized).Scan(&id); err != nil {
		return Registration{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Registration, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.tax_registration SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		legal_entity_id = $7, kind = $8, nitku = $9, old_npwp = $10, address = $11, city = $12, is_pkp = $13, ppn_centralized = $14,
		updated_at = now(), updated_by = $15, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.EntityID, in.Kind, in.NITKU, in.OldNPWP, in.Address, in.City, in.PKP, in.PPNCentralized, actor); err != nil {
		return Registration{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "tax_registration", id, actor)
}

func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "nitku", Column: "nitku"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKU001"),
			master.NameColumn("Nama Tempat Usaha", "Kantor Pusat Jakarta"),
			{Header: "Badan Hukum", Key: "legalEntityCode", Required: true, Convert: master.Lookup(db, "legal_entity", "Badan hukum", "abbreviation", "code"), Hint: "Singkatan atau kode badan hukum.", Example: "GEX", Width: 14},
			{Header: "Jenis", Key: "kind", Required: true, Choices: master.Labels(Kinds, KindLabels), Convert: master.ByLabel(KindLabels), Hint: "Kantor pusat (satu per badan hukum) atau Cabang.", Example: "Kantor pusat", Width: 14},
			{Header: "NITKU", Key: "nitku", Text: true, Hint: "22 angka. Kantor pusat boleh kosong: NPWP + 000000.", Example: "", Width: 26},
			{Header: "NPWP Cabang (lama)", Key: "oldNpwp", Text: true, Hint: "Hanya bila cabang masih punya NPWP format lama.", Example: "", Width: 22},
			{Header: "Alamat", Key: "address", Hint: "Alamat tempat usaha.", Example: "Jl. Pluit Raya No. 1", Width: 30},
			{Header: "Kota", Key: "city", Example: "Jakarta Utara", Width: 16},
			{Header: "PKP", Key: "pkp", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Kosong = Ya.", Example: "Ya", Width: 8},
			{Header: "PPN Dipusatkan", Key: "ppnCentralized", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "PPN dilaporkan kantor pusat. Kosong = Ya.", Example: "Ya", Width: 10},
		}, master.TailColumns()),
	}
}
