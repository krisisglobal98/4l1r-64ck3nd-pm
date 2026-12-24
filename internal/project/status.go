package project

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
	"alir.local/pm-service/internal/visitortype"
)

// Status is a "Status Tugas": a step of the board, always in one category.
type Status struct {
	record.Base
	Category  string `json:"category"`
	Color     string `json:"color"`
	SortOrder int    `json:"sortOrder"`
}

type StatusInput struct {
	record.Input
	Category  string
	Color     string
	SortOrder int
}

func ParseStatus(v record.Values) (StatusInput, record.Problems) {
	var p record.Problems
	in := StatusInput{Input: record.ParseInput(v, &p)}
	in.Category = record.Choice(v, "category", "Kategori", Categories, &p)
	in.Color = record.ChoiceOr(v, "color", "Warna", visitortype.Colors, "gray", &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func statusValues(x Status) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["color"], v["sortOrder"] = x.Category, x.Color, x.SortOrder
	return v
}

func scanStatus(row pgx.Row) (Status, error) {
	var x Status
	return x, x.Scan(row, &x.Category, &x.Color, &x.SortOrder)
}

func NewStatuses(db *database.DB) *master.Service[Status, StatusInput] {
	return &master.Service[Status, StatusInput]{
		Spec: master.Spec[Status, StatusInput]{
			Menu: "pm.projectStatus", Table: "project_status", Noun: "Status tugas", Import: statusImportSpec(),
			Base: func(x *Status) *record.Base { return &x.Base }, Values: statusValues, Parse: ParseStatus,
			SetCode: func(in *StatusInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *StatusInput, stored *Status, p record.Problems) (record.Problems, error) {
				self := ""
				if stored != nil {
					self = stored.ID
					// The boards rest on the category (every template ends in a finished status): it stays while one uses it.
					if in.Category != stored.Category && !p.Has("category") {
						used, err := refs.UsedBy(ctx, db, "project_status", stored.ID)
						if err != nil {
							return p, err
						}
						if len(used) > 0 {
							p.Add("category", "Kategori tidak dapat diubah selama status ini dipakai Template Proyek. Buat status baru, atau keluarkan dari template lebih dulu.")
						}
					}
				}
				return uniqueName(ctx, db, "project_status", "Status tugas", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Status, StatusInput]{DB: db, Table: "project_status", Cols: []string{"category", "color", "sort_order"}, Scan: scanStatus,
			Input: func(in *StatusInput) *record.Input { return &in.Input },
			Args:  func(in StatusInput) []any { return []any{in.Category, in.Color, in.SortOrder} },
			Order: byOrder(""),
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// uniqueName refuses a name another live record of table has.
func uniqueName(ctx context.Context, db *database.DB, table, noun, name, self string, p record.Problems) (record.Problems, error) {
	if name == "" || p.Has("name") {
		return p, nil
	}
	other, err := refs.Duplicate(ctx, db, table, "name", name, self, true)
	if other != "" {
		p.Add("name", fmt.Sprintf("%s %s sudah ada.", noun, other))
	}
	return p, err
}
