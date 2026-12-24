package project

import (
	"context"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Type is a "Jenis Proyek": the kind of project, and the template offered for it.
type Type struct {
	record.Base
	TemplateCode *string `json:"templateCode"`
	SortOrder    int     `json:"sortOrder"`
}

type TypeInput struct {
	record.Input
	TemplateCode *string
	SortOrder    int
}

func ParseType(v record.Values) (TypeInput, record.Problems) {
	var p record.Problems
	in := TypeInput{Input: record.ParseInput(v, &p)}
	in.TemplateCode = record.OptionalText(v, "templateCode", "Template bawaan", record.MaxCode, &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func typeValues(x Type) record.Values {
	v := record.ValuesOf(x.Base)
	v["templateCode"], v["sortOrder"] = record.Opt(x.TemplateCode), x.SortOrder
	return v
}

func scanType(row pgx.Row) (Type, error) {
	var x Type
	return x, x.Scan(row, &x.TemplateCode, &x.SortOrder)
}

func NewTypes(db *database.DB) *master.Service[Type, TypeInput] {
	return &master.Service[Type, TypeInput]{
		Spec: master.Spec[Type, TypeInput]{
			Menu: "pm.projectType", Table: "project_type", Noun: "Jenis proyek", Import: typeImportSpec(db),
			Base: func(x *Type) *record.Base { return &x.Base }, Values: typeValues, Parse: ParseType,
			SetCode: func(in *TypeInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *TypeInput, stored *Type, p record.Problems) (record.Problems, error) {
				self := ""
				var kept []string
				if stored != nil {
					self = stored.ID
					if stored.TemplateCode != nil {
						kept = []string{*stored.TemplateCode}
					}
				}
				if in.TemplateCode != nil && !p.Has("templateCode") {
					got, err := refs.PickCodes(ctx, db, "project_template", "templateCode", "Template proyek", []string{*in.TemplateCode}, kept, &p)
					if err != nil {
						return p, err
					}
					if !p.Has("templateCode") {
						in.TemplateCode = &got[0]
					}
				}
				return uniqueName(ctx, db, "project_type", "Jenis proyek", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Type, TypeInput]{DB: db, Table: "project_type", Cols: []string{"template_code", "sort_order"}, Scan: scanType,
			Input: func(in *TypeInput) *record.Input { return &in.Input },
			Args:  func(in TypeInput) []any { return []any{in.TemplateCode, in.SortOrder} },
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
