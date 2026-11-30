// Package archiveclass is the master "Klasifikasi Arsip" (e-Arsip, menu pm.archiveClass): the company's
// classification tree (fungsi → kegiatan → transaksi), each node with the classification code the archivist types
// (KU.03.01, as on folder labels). A node's retention schedule, security level, protection category and number format
// apply to it and to the nodes under it that set none, up to the top (where the number format is ARS).
package archiveclass

import (
	"context"
	"errors"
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

// DefaultNumbering is the number format of a class whose ancestors name none.
const DefaultNumbering = "ARS"

// MaxDepth is the deepest a tree may go (fungsi, kegiatan, transaksi, and a few more levels).
const MaxDepth = 8

type Class struct {
	record.Base
	ClassCode         string  `json:"classCode"`
	ParentID          *string `json:"parentId"`
	ParentCode        *string `json:"parentCode"`
	RetentionCode     *string `json:"retentionCode"`
	SecurityLevelCode *string `json:"securityLevelCode"`
	ProtectionCode    *string `json:"protectionCode"`
	NumberingDocType  *string `json:"numberingDocType"`
	Vital             bool    `json:"vital"`
	retentionID       *string
	securityID        *string
	protectionID      *string
}

type Input struct {
	record.Input
	ClassCode                                                    string
	ParentCode, RetentionCode, SecurityLevelCode, ProtectionCode *string
	NumberingDocType                                             *string
	Vital                                                        bool
	ParentID, RetentionID, SecurityID, ProtectionID              *string
}

var (
	classCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9./-]*$`)
	docType   = regexp.MustCompile(`^[A-Z][A-Z0-9_.-]{1,39}$`)
)

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.ClassCode = strings.ToUpper(strings.TrimSpace(record.RequiredText(v, "classCode", "Kode klasifikasi", 30, &p)))
	if in.ClassCode != "" && !p.Has("classCode") && !classCode.MatchString(in.ClassCode) {
		p.Add("classCode", "Kode klasifikasi berisi huruf, angka, titik, garis miring, atau tanda hubung, mis. KU.03.01.")
	}
	in.ParentCode = record.OptionalText(v, "parentCode", "Induk klasifikasi", record.MaxCode, &p)
	in.RetentionCode = record.OptionalText(v, "retentionCode", "Jadwal retensi", record.MaxCode, &p)
	in.SecurityLevelCode = record.OptionalText(v, "securityLevelCode", "Tingkat kerahasiaan", record.MaxCode, &p)
	in.ProtectionCode = record.OptionalText(v, "protectionCode", "Kategori perlindungan", record.MaxCode, &p)
	if d := record.OptionalText(v, "numberingDocType", "Format nomor arsip", 40, &p); d != nil {
		u := strings.ToUpper(*d)
		if !docType.MatchString(u) {
			p.Add("numberingDocType", "Format nomor arsip adalah jenis dokumen di Format Penomoran, mis. ARS atau ARS.KTR.")
		} else {
			in.NumberingDocType = &u
		}
	}
	in.Vital = record.Bool(v, "vital", "Arsip vital", false, &p)
	return in, p
}

func values(x Class) record.Values {
	v := record.ValuesOf(x.Base)
	v["classCode"], v["parentCode"], v["retentionCode"] = x.ClassCode, record.Opt(x.ParentCode), record.Opt(x.RetentionCode)
	v["securityLevelCode"], v["protectionCode"], v["numberingDocType"], v["vital"] = record.Opt(x.SecurityLevelCode), record.Opt(x.ProtectionCode), record.Opt(x.NumberingDocType), x.Vital
	return v
}

func New(db *database.DB) *master.Service[Class, Input] {
	return &master.Service[Class, Input]{
		Spec: master.Spec[Class, Input]{
			Menu: "pm.archiveClass", Table: "archive_class", Noun: "Klasifikasi arsip", Import: importSpec(db), Serialize: true,
			Base: func(x *Class) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Class, p record.Problems) (record.Problems, error) {
				self := ""
				var kp, kr, ks, kc *string
				if stored != nil {
					self, kp, kr, ks, kc = stored.ID, stored.ParentID, stored.retentionID, stored.securityID, stored.protectionID
				}
				if in.ClassCode != "" && !p.Has("classCode") {
					var other, name string
					switch err := db.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.archive_class WHERE lower(class_code) = lower($1) AND NOT is_deleted AND id::text <> $2`,
						in.ClassCode, self).Scan(&other, &name); {
					case err == nil:
						p.Add("classCode", fmt.Sprintf("Kode klasifikasi %s sudah dipakai %s (%s).", in.ClassCode, name, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				par, err := refs.Pick(ctx, db, "archive_class", "parentCode", "Induk klasifikasi", in.ParentCode, kp, &p)
				if err != nil {
					return p, err
				}
				if par != nil {
					// The parent must not be the class itself or a class under it, and the tree stays at most MaxDepth deep.
					var cycle bool
					var depth int
					if err := db.Q(ctx).QueryRow(ctx, `WITH RECURSIVE up AS (
							SELECT id, parent_id, 1 AS depth FROM pm.archive_class WHERE id = $1
							UNION ALL SELECT c.id, c.parent_id, up.depth + 1 FROM pm.archive_class c JOIN up ON c.id = up.parent_id WHERE up.depth < 50)
						SELECT coalesce(bool_or(id::text = $2), false), coalesce(max(depth), 0) FROM up`, par.ID, self).Scan(&cycle, &depth); err != nil {
						return p, err
					}
					var below int
					if self != "" {
						if err := db.Q(ctx).QueryRow(ctx, `WITH RECURSIVE down AS (
								SELECT id, 0 AS depth FROM pm.archive_class WHERE id = $1
								UNION ALL SELECT c.id, down.depth + 1 FROM pm.archive_class c JOIN down ON c.parent_id = down.id WHERE NOT c.is_deleted AND down.depth < 50)
							SELECT coalesce(max(depth), 0) FROM down`, self).Scan(&below); err != nil {
							return p, err
						}
					}
					switch {
					case cycle:
						p.Add("parentCode", "Induk tidak boleh klasifikasi ini sendiri atau klasifikasi di bawahnya.")
					case depth+1+below > MaxDepth:
						p.Add("parentCode", fmt.Sprintf("Klasifikasi paling dalam %d tingkat.", MaxDepth))
					default:
						in.ParentID = &par.ID
					}
				}
				if r, err := refs.Pick(ctx, db, "retention_schedule", "retentionCode", "Jadwal retensi", in.RetentionCode, kr, &p); err != nil {
					return p, err
				} else if r != nil {
					in.RetentionID = &r.ID
				}
				if r, err := refs.Pick(ctx, db, "security_level", "securityLevelCode", "Tingkat kerahasiaan", in.SecurityLevelCode, ks, &p); err != nil {
					return p, err
				} else if r != nil {
					in.SecurityID = &r.ID
				}
				if r, err := refs.Pick(ctx, db, "protection_category", "protectionCode", "Kategori perlindungan", in.ProtectionCode, kc, &p); err != nil {
					return p, err
				} else if r != nil {
					in.ProtectionID = &r.ID
				}
				if in.NumberingDocType != nil && !p.Has("numberingDocType") {
					var ok bool
					if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.doc_numbering WHERE doc_type = $1 AND NOT is_deleted)`, *in.NumberingDocType).Scan(&ok); err != nil {
						return p, err
					}
					if !ok {
						p.Add("numberingDocType", fmt.Sprintf("Format nomor %s belum ada di Format Penomoran Dokumen.", *in.NumberingDocType))
					}
				}
				// A top class must say how long its records are kept: nothing above it could.
				if in.ParentID == nil && in.ParentCode == nil && in.RetentionCode == nil && !p.Has("retentionCode") {
					p.Add("retentionCode", "Klasifikasi teratas wajib punya jadwal retensi; klasifikasi di bawahnya boleh mengikuti induknya.")
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var sel = `SELECT ` + record.ColumnsAs("x") + `, x.class_code, x.parent_id, pa.code, rs.code, sl.code, pc.code, x.numbering_doc_type, x.vital,
	x.retention_schedule_id, x.security_level_id, x.protection_category_id
	FROM pm.archive_class x LEFT JOIN pm.archive_class pa ON pa.id = x.parent_id
	LEFT JOIN pm.retention_schedule rs ON rs.id = x.retention_schedule_id LEFT JOIN pm.security_level sl ON sl.id = x.security_level_id
	LEFT JOIN pm.protection_category pc ON pc.id = x.protection_category_id`

func scan(row pgx.Row) (Class, error) {
	var x Class
	return x, x.Scan(row, &x.ClassCode, &x.ParentID, &x.ParentCode, &x.RetentionCode, &x.SecurityLevelCode, &x.ProtectionCode, &x.NumberingDocType, &x.Vital,
		&x.retentionID, &x.securityID, &x.protectionID)
}

func (r repo) List(ctx context.Context) ([]Class, error) {
	return master.Rows(ctx, r.db, scan, sel+` WHERE NOT x.is_deleted ORDER BY x.class_code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Class, error) {
	q := sel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Class, error) {
	return master.One(ctx, r.db, scan, sel+` WHERE x.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Class, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.archive_class (code, name, description, is_active, valid_from, valid_to, created_by,
		class_code, parent_id, retention_schedule_id, security_level_id, protection_category_id, numbering_doc_type, vital)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.ClassCode, in.ParentID, in.RetentionID, in.SecurityID,
		in.ProtectionID, in.NumberingDocType, in.Vital).Scan(&id); err != nil {
		return Class{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Class, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.archive_class SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		class_code = $7, parent_id = $8, retention_schedule_id = $9, security_level_id = $10, protection_category_id = $11, numbering_doc_type = $12,
		vital = $13, updated_at = now(), updated_by = $14, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.ClassCode, in.ParentID, in.RetentionID, in.SecurityID, in.ProtectionID,
		in.NumberingDocType, in.Vital, actor); err != nil {
		return Class{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "archive_class", id, actor)
}

/* ---------------- What applies to each class (for e-Arsip and every form that picks a class) ---------------- */

// Retention is the schedule that applies to a class.
type Retention struct {
	Code          string  `json:"code"`
	Name          string  `json:"name"`
	ActiveYears   int     `json:"activeYears"`
	InactiveYears int     `json:"inactiveYears"`
	FinalAction   string  `json:"finalAction"`
	Trigger       string  `json:"trigger"`
	TriggerEvent  *string `json:"triggerEvent"`
	LegalBasis    *string `json:"legalBasis"`
}

// Security is the security level that applies to a class.
type Security struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	Rank          int    `json:"rank"`
	AllowDownload bool   `json:"allowDownload"`
	AllowPrint    bool   `json:"allowPrint"`
	Watermark     bool   `json:"watermark"`
}

// Protection is the protection category that applies to a class.
type Protection struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	HolderRoles []string `json:"holderRoles"`
}

// Effective is a class with what applies to it, its own or inherited, and where each came from.
type Effective struct {
	Code       string      `json:"code"`
	ClassCode  string      `json:"classCode"`
	Name       string      `json:"name"`
	ParentCode *string     `json:"parentCode"`
	Path       []string    `json:"path"` // class codes from the top to this one
	Depth      int         `json:"depth"`
	Vital      bool        `json:"vital"`
	Retention  *Retention  `json:"retention"`
	Security   *Security   `json:"security"`
	Protection *Protection `json:"protection"`
	Numbering  string      `json:"numbering"`
	// Inherited names the settings taken from an ancestor: retention, security, protection, numbering.
	Inherited []string `json:"inherited"`
}

type node struct {
	code, classCode, name string
	parentID, parentCode  *string
	vital                 bool
	ret                   *Retention
	sec                   *Security
	prot                  *Protection
	num                   *string
}

// EffectiveAll resolves every active class valid today, by class code.
func EffectiveAll(ctx context.Context, db *database.DB) ([]Effective, error) {
	rows, err := db.Q(ctx).Query(ctx, `SELECT x.id, x.code, x.class_code, x.name, x.parent_id, pa.code, x.vital, x.numbering_doc_type,
			rs.code, rs.name, rs.active_years, rs.inactive_years, rs.final_action, rs.trigger_kind, rs.trigger_event, rs.legal_basis,
			sl.code, sl.name, sl.rank, sl.allow_download, sl.allow_print, sl.watermark,
			pc.code, pc.name, pc.holder_roles
		FROM pm.archive_class x LEFT JOIN pm.archive_class pa ON pa.id = x.parent_id
		LEFT JOIN pm.retention_schedule rs ON rs.id = x.retention_schedule_id AND NOT rs.is_deleted
		LEFT JOIN pm.security_level sl ON sl.id = x.security_level_id AND NOT sl.is_deleted
		LEFT JOIN pm.protection_category pc ON pc.id = x.protection_category_id AND NOT pc.is_deleted
		WHERE x.is_active AND NOT x.is_deleted AND (x.valid_from IS NULL OR x.valid_from <= current_date) AND (x.valid_to IS NULL OR x.valid_to >= current_date)
		ORDER BY x.class_code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[string]*node{}
	var order []string
	for rows.Next() {
		var id string
		var n node
		var rc, rn, rf, rt *string
		var ra, ri *int16
		var re, rl *string
		var sc, sn *string
		var sr *int16
		var sd, sp, sw *bool
		var pcode, pname *string
		var proles []string
		if err := rows.Scan(&id, &n.code, &n.classCode, &n.name, &n.parentID, &n.parentCode, &n.vital, &n.num,
			&rc, &rn, &ra, &ri, &rf, &rt, &re, &rl, &sc, &sn, &sr, &sd, &sp, &sw, &pcode, &pname, &proles); err != nil {
			return nil, err
		}
		if rc != nil {
			n.ret = &Retention{Code: *rc, Name: *rn, ActiveYears: int(*ra), InactiveYears: int(*ri), FinalAction: *rf, Trigger: *rt, TriggerEvent: re, LegalBasis: rl}
		}
		if sc != nil {
			n.sec = &Security{Code: *sc, Name: *sn, Rank: int(*sr), AllowDownload: *sd, AllowPrint: *sp, Watermark: *sw}
		}
		if pcode != nil {
			if proles == nil {
				proles = []string{}
			}
			n.prot = &Protection{Code: *pcode, Name: *pname, HolderRoles: proles}
		}
		byID[id] = &n
		order = append(order, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Effective, 0, len(order))
	for _, id := range order {
		n := byID[id]
		e := Effective{Code: n.code, ClassCode: n.classCode, Name: n.name, ParentCode: n.parentCode, Vital: n.vital, Inherited: []string{}}
		var chain []*node // this class, then its active ancestors
		for cur, seen := n, 0; cur != nil && seen <= MaxDepth+1; seen++ {
			chain = append(chain, cur)
			if cur.parentID == nil {
				break
			}
			cur = byID[*cur.parentID] // an inactive ancestor ends the chain
		}
		for i := len(chain) - 1; i >= 0; i-- {
			e.Path = append(e.Path, chain[i].classCode)
		}
		e.Depth = len(chain)
		for i, c := range chain {
			if e.Retention == nil && c.ret != nil {
				e.Retention = c.ret
				if i > 0 {
					e.Inherited = append(e.Inherited, "retention")
				}
			}
			if e.Security == nil && c.sec != nil {
				e.Security = c.sec
				if i > 0 {
					e.Inherited = append(e.Inherited, "security")
				}
			}
			if e.Protection == nil && c.prot != nil {
				e.Protection = c.prot
				if i > 0 {
					e.Inherited = append(e.Inherited, "protection")
				}
			}
			if e.Numbering == "" && c.num != nil {
				e.Numbering = *c.num
				if i > 0 {
					e.Inherited = append(e.Inherited, "numbering")
				}
			}
		}
		if e.Numbering == "" {
			e.Numbering = DefaultNumbering
			e.Inherited = append(e.Inherited, "numbering")
		}
		out = append(out, e)
	}
	return out, nil
}

// ReadRoutes serves the classes in use, with what applies to each, to every signed-in user (e-Arsip, Persuratan and
// every form that picks a class), whatever their rights on the master:
//
//	GET /pm/archive-classes          active classes valid today, by class code
//	GET /pm/archive-classes/{code}   one of them, by record code or class code
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	signed := func(r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		return nil
	}
	mux.Handle("GET /pm/archive-classes", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signed(r); err != nil {
			return err
		}
		xs, err := EffectiveAll(r.Context(), db)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, xs)
	}))
	mux.Handle("GET /pm/archive-classes/{code}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signed(r); err != nil {
			return err
		}
		xs, err := EffectiveAll(r.Context(), db)
		if err != nil {
			return err
		}
		want := r.PathValue("code")
		for _, x := range xs {
			if strings.EqualFold(x.Code, want) || strings.EqualFold(x.ClassCode, want) {
				return httpx.JSON(w, http.StatusOK, x)
			}
		}
		return apperr.NotFound()
	}))
}
