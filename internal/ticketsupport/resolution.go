package ticketsupport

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
)

// Resolution is a "Kode Penyelesaian": how a ticket ended, grouped by outcome for the root-cause report.
type Resolution struct {
	record.Base
	Outcome   string `json:"outcome"`
	SortOrder int    `json:"sortOrder"`
}

type ResolutionInput struct {
	record.Input
	Outcome   string
	SortOrder int
}

func ParseResolution(v record.Values) (ResolutionInput, record.Problems) {
	var p record.Problems
	in := ResolutionInput{Input: record.ParseInput(v, &p)}
	in.Outcome = record.ChoiceOr(v, "outcome", "Kelompok", Outcomes, "resolved", &p)
	in.SortOrder = sortOrder(v, &p)
	return in, p
}

func resolutionValues(x Resolution) record.Values {
	v := record.ValuesOf(x.Base)
	v["outcome"], v["sortOrder"] = x.Outcome, x.SortOrder
	return v
}

func scanResolution(row pgx.Row) (Resolution, error) {
	var x Resolution
	return x, x.Scan(row, &x.Outcome, &x.SortOrder)
}

func NewResolutions(db *database.DB) *master.Service[Resolution, ResolutionInput] {
	return &master.Service[Resolution, ResolutionInput]{
		Spec: master.Spec[Resolution, ResolutionInput]{
			Menu: "pm.ticketResolution", Table: "ticket_resolution", Noun: "Kode penyelesaian", Import: resolutionImportSpec(),
			Base: func(x *Resolution) *record.Base { return &x.Base }, Values: resolutionValues, Parse: ParseResolution,
			SetCode: func(in *ResolutionInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *ResolutionInput, stored *Resolution, p record.Problems) (record.Problems, error) {
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "ticket_resolution", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Kode penyelesaian %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Resolution, ResolutionInput]{DB: db, Table: "ticket_resolution", Cols: []string{"outcome", "sort_order"}, Scan: scanResolution,
			Input: func(in *ResolutionInput) *record.Input { return &in.Input },
			Args:  func(in ResolutionInput) []any { return []any{in.Outcome, in.SortOrder} },
			Order: "sort_order, lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
