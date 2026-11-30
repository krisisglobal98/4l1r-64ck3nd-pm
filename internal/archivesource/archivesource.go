// Package archivesource holds the masters of Serah Arsip (e-Arsip Tahap 2B):
//
//   - "Sumber Arsip" (menu pm.archiveSource): a module allowed to hand its final documents over to e-Arsip —
//     Persuratan, Freight Forwarding, HR, … — by the key it proves itself with at e-Arsip, and the link back to its
//     transaction. A module not registered (or inactive) for the company is refused by e-Arsip.
//   - "Peta Klasifikasi Sumber" (menu pm.archiveSourceMap): per source and source document type the class its records
//     get, a stricter security level if any, and whether e-Arsip declares them at once. A document type without a map
//     waits in e-Arsip's Kotak Serah Terima for an archivist to classify.
package archivesource

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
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

/* ---------------- Sumber Arsip ---------------- */

type Source struct {
	record.Base
	SourceKey   string  `json:"sourceKey"`
	LinkPattern *string `json:"linkPattern"`
}

type SourceInput struct {
	record.Input
	SourceKey   string
	LinkPattern *string
}

var (
	keyRe     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	docTypeRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]*$`)
	linkRe    = regexp.MustCompile(`^(/|https?://)\S*$`)
)

func ParseSource(v record.Values) (SourceInput, record.Problems) {
	var p record.Problems
	in := SourceInput{Input: record.ParseInput(v, &p)}
	in.SourceKey = strings.ToLower(record.RequiredText(v, "sourceKey", "Kunci sumber", 30, &p))
	switch {
	case in.SourceKey == "" || p.Has("sourceKey"):
	case !keyRe.MatchString(in.SourceKey):
		p.Add("sourceKey", "Kunci sumber berisi huruf kecil, angka dan tanda hubung, diawali huruf, mis. ff atau correspondence.")
	case in.SourceKey == "manual":
		p.Add("sourceKey", "Kunci manual dipakai arsip yang didaftarkan langsung di e-Arsip; pilih kunci lain.")
	}
	if in.LinkPattern = record.OptionalText(v, "linkPattern", "Tautan ke transaksi", 300, &p); in.LinkPattern != nil {
		if !linkRe.MatchString(*in.LinkPattern) || !strings.Contains(*in.LinkPattern, "{ref}") {
			p.Add("linkPattern", "Tautan diawali / (halaman ALIR) atau http(s):// dan memuat {ref} untuk nomor transaksi, mis. /ff/invoices/{ref}.")
		}
	}
	return in, p
}

func sourceValues(x Source) record.Values {
	v := record.ValuesOf(x.Base)
	v["sourceKey"], v["linkPattern"] = x.SourceKey, record.Opt(x.LinkPattern)
	return v
}

func NewSources(db *database.DB) *master.Service[Source, SourceInput] {
	return &master.Service[Source, SourceInput]{
		Spec: master.Spec[Source, SourceInput]{
			Menu: "pm.archiveSource", Table: "archive_source", Noun: "Sumber arsip", Import: sourceImport(),
			Base: func(x *Source) *record.Base { return &x.Base }, Values: sourceValues, Parse: ParseSource,
			SetCode: func(in *SourceInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *SourceInput, stored *Source, p record.Problems) (record.Problems, error) {
				if in.SourceKey == "" || p.Has("sourceKey") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "archive_source", "source_key", in.SourceKey, self, false)
				if other != "" {
					p.Add("sourceKey", fmt.Sprintf("Kunci %s sudah dipakai %s.", in.SourceKey, other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Source, SourceInput]{DB: db, Table: "archive_source", Cols: []string{"source_key", "link_pattern"},
			Scan: func(row pgx.Row) (Source, error) {
				var x Source
				return x, x.Scan(row, &x.SourceKey, &x.LinkPattern)
			},
			Input: func(in *SourceInput) *record.Input { return &in.Input },
			Args:  func(in SourceInput) []any { return []any{in.SourceKey, in.LinkPattern} },
			Order: "lower(name)"},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func sourceImport() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "sourceKey", Column: "source_key"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MSA001"),
			master.NameColumn("Nama Sumber", "Freight Forwarding"),
			{Header: "Kunci Sumber", Key: "sourceKey", Required: true, Hint: "Kunci modul di e-Arsip (ARCHIVE_SOURCE_KEYS): huruf kecil, angka, tanda hubung; diawali huruf. Wajib.", Example: "ff", Width: 16},
			{Header: "Tautan ke Transaksi", Key: "linkPattern", Hint: "Diawali / (halaman ALIR) atau http(s)://, memuat {ref} untuk nomor transaksi. Kosong: tanpa tautan.", Example: "/ff/invoices/{ref}", Width: 32},
		}, master.TailColumns()),
	}
}

/* ---------------- Peta Klasifikasi Sumber ---------------- */

type Map struct {
	record.Base
	SourceCode        string  `json:"sourceCode"`
	SourceKey         string  `json:"sourceKey"`
	DocType           string  `json:"docType"`
	ClassCode         string  `json:"classCode"`      // record code of the class (MKA0001)
	ClassClassCode    string  `json:"classClassCode"` // classification code (KU.03.01)
	ClassName         string  `json:"className"`
	SecurityLevelCode *string `json:"securityLevelCode"`
	AutoDeclare       bool    `json:"autoDeclare"`
	sourceID, classID string
	securityID        *string
}

type MapInput struct {
	record.Input
	SourceCode, DocType, ClassCode string
	SecurityLevelCode              *string
	AutoDeclare                    bool
	SourceID, ClassID              string
	SecurityID                     *string
}

func ParseMap(v record.Values) (MapInput, record.Problems) {
	var p record.Problems
	in := MapInput{Input: record.ParseInput(v, &p)}
	in.SourceCode = record.RequiredText(v, "sourceCode", "Sumber arsip", record.MaxCode, &p)
	in.DocType = strings.ToLower(record.RequiredText(v, "docType", "Jenis dokumen sumber", 40, &p))
	if in.DocType != "" && !p.Has("docType") && !docTypeRe.MatchString(in.DocType) {
		p.Add("docType", "Jenis dokumen sumber ditulis seperti dikirim modulnya: huruf kecil, angka, titik, garis bawah, tanda hubung, mis. invoice.")
	}
	in.ClassCode = record.RequiredText(v, "classCode", "Klasifikasi", record.MaxCode, &p)
	in.SecurityLevelCode = record.OptionalText(v, "securityLevelCode", "Tingkat kerahasiaan", record.MaxCode, &p)
	in.AutoDeclare = record.Bool(v, "autoDeclare", "Langsung ditetapkan", true, &p)
	return in, p
}

func mapValues(x Map) record.Values {
	v := record.ValuesOf(x.Base)
	v["sourceCode"], v["docType"], v["classCode"] = x.SourceCode, x.DocType, x.ClassCode
	v["securityLevelCode"], v["autoDeclare"] = record.Opt(x.SecurityLevelCode), x.AutoDeclare
	return v
}

func NewMaps(db *database.DB) *master.Service[Map, MapInput] {
	return &master.Service[Map, MapInput]{
		Spec: master.Spec[Map, MapInput]{
			Menu: "pm.archiveSourceMap", Table: "archive_source_map", Noun: "Peta klasifikasi sumber", Import: mapImport(db),
			Base: func(x *Map) *record.Base { return &x.Base }, Values: mapValues, Parse: ParseMap,
			SetCode: func(in *MapInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *MapInput, stored *Map, p record.Problems) (record.Problems, error) {
				self := ""
				var ks, kc, kl *string
				if stored != nil {
					self, ks, kc, kl = stored.ID, &stored.sourceID, &stored.classID, stored.securityID
				}
				src, err := refs.Pick(ctx, db, "archive_source", "sourceCode", "Sumber arsip", ptrOr(in.SourceCode), ks, &p)
				if err != nil {
					return p, err
				}
				if src != nil {
					in.SourceID = src.ID
				}
				cls, err := refs.Pick(ctx, db, "archive_class", "classCode", "Klasifikasi", ptrOr(in.ClassCode), kc, &p)
				if err != nil {
					return p, err
				}
				if cls != nil {
					in.ClassID = cls.ID
				}
				lvl, err := refs.Pick(ctx, db, "security_level", "securityLevelCode", "Tingkat kerahasiaan", in.SecurityLevelCode, kl, &p)
				if err != nil {
					return p, err
				}
				if lvl != nil {
					in.SecurityID = &lvl.ID
				}
				if src != nil && in.DocType != "" && !p.Has("docType") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.archive_source_map WHERE archive_source_id = $1 AND doc_type = $2 AND NOT is_deleted AND id::text <> $3`,
						src.ID, in.DocType, self).Scan(&other)
					switch {
					case err == nil:
						p.Add("docType", fmt.Sprintf("Jenis dokumen %s dari %s sudah dipetakan di %s.", in.DocType, src.Name, other))
					case err != pgx.ErrNoRows:
						return p, err
					}
				}
				return p, nil
			},
		},
		Repo: mapRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func ptrOr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type mapRepo struct{ db *database.DB }

var mapSel = `SELECT ` + record.ColumnsAs("x") + `, s.code, s.source_key, x.doc_type, c.code, c.class_code, c.name, l.code, x.auto_declare,
	x.archive_source_id, x.archive_class_id, x.security_level_id
	FROM pm.archive_source_map x JOIN pm.archive_source s ON s.id = x.archive_source_id JOIN pm.archive_class c ON c.id = x.archive_class_id
	LEFT JOIN pm.security_level l ON l.id = x.security_level_id`

func scanMap(row pgx.Row) (Map, error) {
	var x Map
	return x, x.Scan(row, &x.SourceCode, &x.SourceKey, &x.DocType, &x.ClassCode, &x.ClassClassCode, &x.ClassName, &x.SecurityLevelCode, &x.AutoDeclare,
		&x.sourceID, &x.classID, &x.securityID)
}

func (r mapRepo) List(ctx context.Context) ([]Map, error) {
	return master.Rows(ctx, r.db, scanMap, mapSel+` WHERE NOT x.is_deleted ORDER BY lower(s.name), x.doc_type`)
}

func (r mapRepo) Get(ctx context.Context, code string, forUpdate bool) (Map, error) {
	q := mapSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanMap, q, code)
}

func (r mapRepo) byID(ctx context.Context, id string) (Map, error) {
	return master.One(ctx, r.db, scanMap, mapSel+` WHERE x.id = $1`, id)
}

func (r mapRepo) Insert(ctx context.Context, in MapInput, actor string) (Map, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.archive_source_map (code, name, description, is_active, valid_from, valid_to, created_by,
		archive_source_id, doc_type, archive_class_id, security_level_id, auto_declare)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.SourceID, in.DocType, in.ClassID, in.SecurityID, in.AutoDeclare).Scan(&id); err != nil {
		return Map{}, err
	}
	return r.byID(ctx, id)
}

func (r mapRepo) Update(ctx context.Context, id string, in MapInput, actor string) (Map, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.archive_source_map SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		archive_source_id = $7, doc_type = $8, archive_class_id = $9, security_level_id = $10, auto_declare = $11,
		updated_at = now(), updated_by = $12, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.SourceID, in.DocType, in.ClassID, in.SecurityID, in.AutoDeclare, actor); err != nil {
		return Map{}, err
	}
	return r.byID(ctx, id)
}

func (r mapRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "archive_source_map", id, actor)
}

func mapImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPA0001"),
			master.NameColumn("Nama Jenis Dokumen", "Invoice Penjualan"),
			{Header: "Sumber Arsip", Key: "sourceCode", Required: true, Convert: master.Lookup(db, "archive_source", "Sumber arsip", "source_key", "name", "code"), Hint: "Kunci, nama, atau kode sumber (sheet Sumber). Wajib.", Example: "ff", Width: 18},
			{Header: "Jenis Dokumen Sumber", Key: "docType", Required: true, Hint: "Seperti dikirim modulnya: huruf kecil, angka, titik, garis bawah, tanda hubung. Wajib.", Example: "invoice", Width: 18},
			{Header: "Kode Klasifikasi", Key: "classCode", Text: true, Required: true, Convert: master.Lookup(db, "archive_class", "Klasifikasi", "class_code", "code"), Hint: "Kode klasifikasi (sheet Klasifikasi). Wajib.", Example: "KU.03.01", Width: 14},
			{Header: "Tingkat Kerahasiaan", Key: "securityLevelCode", Convert: master.Lookup(db, "security_level", "Tingkat kerahasiaan", "name", "code"), Hint: "Hanya bila lebih ketat dari klasifikasinya. Kosong: mengikuti klasifikasi.", Example: "", Width: 16},
			{Header: "Langsung Ditetapkan", Key: "autoDeclare", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: arsip langsung ditetapkan dan bernomor. Tidak: masuk sebagai draf untuk diperiksa unit. Kosong berarti Ya.", Example: "Ya", Width: 12},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			src, err := master.ListRows(ctx, db, `SELECT source_key, name FROM pm.archive_source WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			if err != nil {
				return nil, err
			}
			cls, err := master.ListRows(ctx, db, `SELECT class_code, name FROM pm.archive_class WHERE is_active AND NOT is_deleted ORDER BY class_code`, 2)
			if err != nil {
				return nil, err
			}
			sl, err := master.ListRows(ctx, db, `SELECT name, code FROM pm.security_level WHERE is_active AND NOT is_deleted ORDER BY rank`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{
				{Sheet: "Sumber", Header: []string{"Kunci", "Nama"}, Rows: src},
				{Sheet: "Klasifikasi", Header: []string{"Kode Klasifikasi", "Nama"}, Rows: cls},
				{Sheet: "Tingkat Kerahasiaan", Header: []string{"Nama", "Kode"}, Rows: sl},
			}, nil
		},
	}
}

/* ---------------- What e-Arsip reads ---------------- */

// Level is a security level as e-Arsip applies it.
type Level struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	Rank          int    `json:"rank"`
	AllowDownload bool   `json:"allowDownload"`
	AllowPrint    bool   `json:"allowPrint"`
	Watermark     bool   `json:"watermark"`
}

// Rule is how one source document type is classified.
type Rule struct {
	DocType     string `json:"docType"`
	Name        string `json:"name"`
	ClassCode   string `json:"classCode"` // record code; e-Arsip reads its effective settings from /pm/archive-classes
	AutoDeclare bool   `json:"autoDeclare"`
	Security    *Level `json:"security"`
}

// Registered is an active source of the company with its maps and the company's security levels.
type Registered struct {
	Key         string  `json:"key"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	LinkPattern *string `json:"linkPattern"`
	Maps        []Rule  `json:"maps"`
	Levels      []Level `json:"levels"` // for a source that sends a stricter level itself
}

const live = `is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)`

// ReadRoutes serves a registered source to every signed-in user (e-Arsip asks with the token of the person whose
// action handed the document over):
//
//	GET /pm/archive-sources/{key}   404 when the company has no active source with that key
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/archive-sources/{key}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		ctx := r.Context()
		var id string
		var out Registered
		err := db.Q(ctx).QueryRow(ctx, `SELECT id, source_key, code, name, link_pattern FROM pm.archive_source WHERE source_key = $1 AND `+live,
			strings.ToLower(r.PathValue("key"))).Scan(&id, &out.Key, &out.Code, &out.Name, &out.LinkPattern)
		if err == pgx.ErrNoRows {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		rows, err := db.Q(ctx).Query(ctx, `SELECT m.doc_type, m.name, c.code, m.auto_declare, l.code, l.name, l.rank, l.allow_download, l.allow_print, l.watermark
			FROM pm.archive_source_map m JOIN pm.archive_class c ON c.id = m.archive_class_id
			LEFT JOIN pm.security_level l ON l.id = m.security_level_id AND NOT l.is_deleted
			WHERE m.archive_source_id = $1 AND m.is_active AND NOT m.is_deleted AND (m.valid_from IS NULL OR m.valid_from <= current_date)
			  AND (m.valid_to IS NULL OR m.valid_to >= current_date) ORDER BY m.doc_type`, id)
		if err != nil {
			return err
		}
		out.Maps = []Rule{}
		for rows.Next() {
			var x Rule
			var lc, ln *string
			var lr *int
			var ld, lp, lw *bool
			if err := rows.Scan(&x.DocType, &x.Name, &x.ClassCode, &x.AutoDeclare, &lc, &ln, &lr, &ld, &lp, &lw); err != nil {
				rows.Close()
				return err
			}
			if lc != nil {
				x.Security = &Level{Code: *lc, Name: *ln, Rank: *lr, AllowDownload: *ld, AllowPrint: *lp, Watermark: *lw}
			}
			out.Maps = append(out.Maps, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		lrows, err := db.Q(ctx).Query(ctx, `SELECT code, name, rank, allow_download, allow_print, watermark FROM pm.security_level WHERE `+live+` ORDER BY rank`)
		if err != nil {
			return err
		}
		defer lrows.Close()
		out.Levels = []Level{}
		for lrows.Next() {
			var l Level
			if err := lrows.Scan(&l.Code, &l.Name, &l.Rank, &l.AllowDownload, &l.AllowPrint, &l.Watermark); err != nil {
				return err
			}
			out.Levels = append(out.Levels, l)
		}
		if err := lrows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
