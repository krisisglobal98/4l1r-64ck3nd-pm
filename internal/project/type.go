package project

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Type is a "Jenis Proyek": the kind of project, the template offered for it, and the extra fields of its items.
type Type struct {
	record.Base
	TemplateCode *string    `json:"templateCode"`
	Fields       []FieldRow `json:"fields"`
	SortOrder    int        `json:"sortOrder"`

	fields []Field
}

type TypeInput struct {
	record.Input
	TemplateCode *string
	Fields       []Field
	SortOrder    int
}

func ParseType(v record.Values) (TypeInput, record.Problems) {
	var p record.Problems
	in := TypeInput{Input: record.ParseInput(v, &p)}
	in.TemplateCode = record.OptionalText(v, "templateCode", "Template bawaan", record.MaxCode, &p)
	in.Fields = readFields(v, &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func typeValues(x Type) record.Values {
	v := record.ValuesOf(x.Base)
	fields := make([]any, len(x.Fields))
	for i, f := range x.Fields {
		fields[i] = map[string]any{"key": f.Key, "name": f.Name, "kind": f.Kind, "options": record.Opt(f.Options)}
	}
	v["templateCode"], v["fields"], v["sortOrder"] = record.Opt(x.TemplateCode), fields, x.SortOrder
	return v
}

func scanType(row pgx.Row) (Type, error) {
	var x Type
	var raw []byte
	err := x.Scan(row, &x.TemplateCode, &raw, &x.SortOrder)
	if err != nil {
		return x, err
	}
	x.fields, err = fieldsOf(raw)
	x.Fields = fieldRows(x.fields)
	return x, err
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
				var had []Field
				if stored != nil {
					self, had = stored.ID, stored.fields
					if stored.TemplateCode != nil {
						kept = []string{*stored.TemplateCode}
					}
				}
				keyFields(in.Fields, had)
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
		Repo: master.TableRepo[Type, TypeInput]{DB: db, Table: "project_type", Cols: []string{"template_code", "fields", "sort_order"}, Scan: scanType,
			Input: func(in *TypeInput) *record.Input { return &in.Input },
			Args: func(in TypeInput) []any {
				fields, _ := json.Marshal(in.Fields)
				return []any{in.TemplateCode, fields, in.SortOrder}
			},
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
