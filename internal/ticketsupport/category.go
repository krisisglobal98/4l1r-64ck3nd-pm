package ticketsupport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/employeeservice"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Field is one extra field of a category's form (the same form language as Jenis Layanan Karyawan).
type Field = employeeservice.Field

// Category is a "Kategori Tiket": a top-level category, or a subcategory of one (two levels).
type Category struct {
	record.Base
	ParentCode      *string `json:"parentCode"`
	Kind            string  `json:"kind"`
	ModuleKey       *string `json:"moduleKey"`
	Approval        string  `json:"approval"`
	Confidential    bool    `json:"confidential"`
	PriorityCode    *string `json:"priorityCode"`
	ResponseMinutes *int    `json:"responseMinutes"`
	ResolveMinutes  *int    `json:"resolveMinutes"`
	Fields          []Field `json:"fields"`
	FormSpec        string  `json:"formSpec"`
	SortOrder       int     `json:"sortOrder"`
}

type CategoryInput struct {
	record.Input
	ParentCode      *string
	Kind            string
	ModuleKey       *string
	Approval        string
	Confidential    bool
	PriorityCode    *string
	ResponseMinutes *int
	ResolveMinutes  *int
	Fields          []Field
	SortOrder       int
}

func ParseCategory(v record.Values) (CategoryInput, record.Problems) {
	var p record.Problems
	in := CategoryInput{Input: record.ParseInput(v, &p)}
	in.ParentCode = record.OptionalText(v, "parentCode", "Induk kategori", record.MaxCode, &p)
	in.Kind = record.ChoiceOr(v, "kind", "Jenis", Kinds, "incident", &p)
	in.ModuleKey = record.OptionalText(v, "moduleKey", "Modul ALIR", 40, &p)
	if in.ModuleKey != nil && !p.Has("moduleKey") {
		key := strings.ToLower(*in.ModuleKey)
		if !containsFold(Modules, key) {
			p.Add("moduleKey", "Pilih modul ALIR dari daftar.")
		}
		in.ModuleKey = &key
	}
	in.Approval = record.ChoiceOr(v, "approval", "Persetujuan", Approvals, "none", &p)
	if in.Approval != "none" && in.Kind != "request" && !p.Has("approval") && !p.Has("kind") {
		p.Add("approval", "Persetujuan hanya untuk kategori Permintaan.")
	}
	in.Confidential = record.Bool(v, "confidential", "Rahasia", false, &p)
	in.PriorityCode = record.OptionalText(v, "priorityCode", "Prioritas bawaan", record.MaxCode, &p)
	in.ResponseMinutes = minutes(v, "responseMinutes", "Target tanggap (menit)", &p)
	in.ResolveMinutes = minutes(v, "resolveMinutes", "Target selesai (menit)", &p)
	if in.ResponseMinutes != nil && in.ResolveMinutes != nil && *in.ResolveMinutes < *in.ResponseMinutes && !p.Has("resolveMinutes") {
		p.Add("resolveMinutes", "Target selesai tidak boleh lebih cepat dari target tanggap.")
	}
	in.Fields = []Field{}
	if spec := record.OptionalText(v, "formSpec", "Isian tambahan", 4000, &p); spec != nil && !p.Has("formSpec") {
		fields, problem := employeeservice.ParseForm(*spec)
		if problem != "" {
			p.Add("formSpec", problem)
		} else {
			in.Fields = fields
		}
	}
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

// minutes reads an optional target of 1..MaxMinutes minutes.
func minutes(v record.Values, key, label string, p *record.Problems) *int {
	n := record.OptionalInt(v, key, label, 1, p)
	if n != nil && *n > MaxMinutes {
		p.Add(key, fmt.Sprintf("%s paling lama %d menit.", label, MaxMinutes))
		return nil
	}
	return n
}

func sortOrder(v record.Values, p *record.Problems) int {
	n := record.OptionalInt(v, "sortOrder", "Urutan tampil", 0, p)
	switch {
	case n == nil:
		return 0
	case *n > MaxSort:
		p.Add("sortOrder", fmt.Sprintf("Urutan tampil paling besar %d.", MaxSort))
		return 0
	}
	return *n
}

func optInt(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

func categoryValues(x Category) record.Values {
	v := record.ValuesOf(x.Base)
	v["parentCode"], v["kind"], v["moduleKey"], v["approval"] = record.Opt(x.ParentCode), x.Kind, record.Opt(x.ModuleKey), x.Approval
	v["confidential"], v["priorityCode"], v["responseMinutes"], v["resolveMinutes"] = x.Confidential, record.Opt(x.PriorityCode), optInt(x.ResponseMinutes), optInt(x.ResolveMinutes)
	v["formSpec"], v["sortOrder"] = x.FormSpec, x.SortOrder
	return v
}

var categoryCols = []string{"parent_code", "kind", "module_key", "approval", "confidential", "priority_code", "response_minutes", "resolve_minutes", "fields", "sort_order"}

func scanCategory(row pgx.Row) (Category, error) {
	var x Category
	var fields []byte
	if err := x.Scan(row, &x.ParentCode, &x.Kind, &x.ModuleKey, &x.Approval, &x.Confidential, &x.PriorityCode, &x.ResponseMinutes, &x.ResolveMinutes,
		&fields, &x.SortOrder); err != nil {
		return x, err
	}
	x.Fields = []Field{}
	if len(fields) > 0 {
		if err := json.Unmarshal(fields, &x.Fields); err != nil {
			return x, err
		}
	}
	x.FormSpec = employeeservice.FormatForm(x.Fields)
	return x, nil
}

// categoryOrder lists each top-level category (by its order) followed by its subcategories.
const categoryOrder = `coalesce((SELECT p.sort_order FROM pm.ticket_category p WHERE lower(p.code) = lower(ticket_category.parent_code) AND NOT p.is_deleted), sort_order),
	lower(coalesce(parent_code, code)), parent_code IS NOT NULL, sort_order, lower(name)`

func NewCategories(db *database.DB) *master.Service[Category, CategoryInput] {
	return &master.Service[Category, CategoryInput]{
		Spec: master.Spec[Category, CategoryInput]{
			Menu: "pm.ticketCategory", Table: "ticket_category", Noun: "Kategori tiket", Import: categoryImportSpec(db),
			// One write at a time: two categories cannot each be moved under the other.
			Serialize: true,
			Base:      func(x *Category) *record.Base { return &x.Base }, Values: categoryValues, Parse: ParseCategory,
			SetCode: func(in *CategoryInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *CategoryInput, stored *Category, p record.Problems) (record.Problems, error) {
				self, code := "", in.Code
				var keptParent, keptPriority []string
				if stored != nil {
					self, code = stored.ID, stored.Code
					if stored.ParentCode != nil {
						keptParent = []string{*stored.ParentCode}
					}
					if stored.PriorityCode != nil {
						keptPriority = []string{*stored.PriorityCode}
					}
				}
				if in.ParentCode != nil && !p.Has("parentCode") {
					if code != "" && strings.EqualFold(*in.ParentCode, code) {
						p.Add("parentCode", "Induk tidak boleh kategori ini sendiri.")
					} else if err := checkParent(ctx, db, in, self, keptParent, &p); err != nil {
						return p, err
					}
				}
				if in.PriorityCode != nil && !p.Has("priorityCode") {
					got, err := refs.PickCodes(ctx, db, "ticket_priority", "priorityCode", "Prioritas", []string{*in.PriorityCode}, keptPriority, &p)
					if err != nil {
						return p, err
					}
					if !p.Has("priorityCode") {
						in.PriorityCode = &got[0]
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				var other string
				err := db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.ticket_category WHERE lower(name) = lower($1) AND NOT is_deleted AND id::text <> $2
					AND lower(coalesce(parent_code, '')) = lower(coalesce($3::text, ''))`, in.Name, self, in.ParentCode).Scan(&other)
				switch {
				case err == nil:
					p.Add("name", fmt.Sprintf("Kategori %s sudah memakai nama ini di induk yang sama.", other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: master.TableRepo[Category, CategoryInput]{DB: db, Table: "ticket_category", Cols: categoryCols, Scan: scanCategory,
			Input: func(in *CategoryInput) *record.Input { return &in.Input },
			Args: func(in CategoryInput) []any {
				fields, _ := json.Marshal(in.Fields)
				return []any{in.ParentCode, in.Kind, in.ModuleKey, in.Approval, in.Confidential, in.PriorityCode, in.ResponseMinutes, in.ResolveMinutes, fields, in.SortOrder}
			},
			Order: categoryOrder,
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// checkParent keeps the tree at two levels: the parent is a top-level category, and a category with subcategories
// stays at the top.
func checkParent(ctx context.Context, db *database.DB, in *CategoryInput, self string, kept []string, p *record.Problems) error {
	got, err := refs.PickCodes(ctx, db, "ticket_category", "parentCode", "Induk kategori", []string{*in.ParentCode}, kept, p)
	if err != nil || p.Has("parentCode") {
		return err
	}
	in.ParentCode = &got[0]
	var grand *string
	if err := db.Q(ctx).QueryRow(ctx, `SELECT parent_code FROM pm.ticket_category WHERE lower(code) = lower($1) AND NOT is_deleted`, got[0]).Scan(&grand); err != nil {
		return err
	}
	if grand != nil {
		p.Add("parentCode", fmt.Sprintf("Kategori %s sudah subkategori; induk harus kategori teratas (dua tingkat).", got[0]))
		return nil
	}
	if self == "" {
		return nil
	}
	var children int
	if err := db.Q(ctx).QueryRow(ctx, `SELECT count(*) FROM pm.ticket_category c, pm.ticket_category x WHERE x.id = $1 AND NOT c.is_deleted
		AND lower(c.parent_code) = lower(x.code)`, self).Scan(&children); err != nil {
		return err
	}
	if children > 0 {
		p.Add("parentCode", fmt.Sprintf("Kategori ini punya %d subkategori, jadi tetap di tingkat teratas.", children))
	}
	return nil
}
