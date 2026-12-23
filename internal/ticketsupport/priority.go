package ticketsupport

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
	"alir.local/pm-service/internal/visitortype"
)

// Priority is a "Prioritas & SLA": the targets of tickets of a priority, and the cells of the impact × urgency
// matrix that give it. Targets are in working minutes of the team's Kalender Kerja, or around the clock.
type Priority struct {
	record.Base
	Rank             int      `json:"rank"`
	Color            string   `json:"color"`
	ResponseMinutes  int      `json:"responseMinutes"`
	ResolveMinutes   int      `json:"resolveMinutes"`
	AroundClock      bool     `json:"aroundClock"`
	WarnPercent      int      `json:"warnPercent"`
	Escalate1Minutes *int     `json:"escalate1Minutes"`
	Escalate2Minutes *int     `json:"escalate2Minutes"`
	MatrixCells      []string `json:"matrixCells"`
}

type PriorityInput struct {
	record.Input
	Rank             int
	Color            string
	ResponseMinutes  int
	ResolveMinutes   int
	AroundClock      bool
	WarnPercent      int
	Escalate1Minutes *int
	Escalate2Minutes *int
	MatrixCells      []string
}

func ParsePriority(v record.Values) (PriorityInput, record.Problems) {
	var p record.Problems
	in := PriorityInput{Input: record.ParseInput(v, &p)}
	in.Rank = record.RequiredInt(v, "rank", "Urutan", 1, &p)
	if in.Rank > 9 && !p.Has("rank") {
		p.Add("rank", "Urutan 1 sampai 9 (1 paling mendesak).")
	}
	in.Color = record.ChoiceOr(v, "color", "Warna", visitortype.Colors, "blue", &p)
	in.ResponseMinutes = requiredMinutes(v, "responseMinutes", "Target tanggap (menit)", &p)
	in.ResolveMinutes = requiredMinutes(v, "resolveMinutes", "Target selesai (menit)", &p)
	if !p.Has("responseMinutes") && !p.Has("resolveMinutes") && in.ResolveMinutes < in.ResponseMinutes {
		p.Add("resolveMinutes", "Target selesai tidak boleh lebih cepat dari target tanggap.")
	}
	in.AroundClock = record.Bool(v, "aroundClock", "Layanan 24×7", false, &p)
	in.WarnPercent = 75
	if n := record.OptionalInt(v, "warnPercent", "Peringatan (%)", 50, &p); n != nil {
		if *n > 95 {
			p.Add("warnPercent", "Peringatan 50 sampai 95 persen.")
		}
		in.WarnPercent = *n
	}
	in.Escalate1Minutes = minutes(v, "escalate1Minutes", "Eskalasi 1 (menit)", &p)
	in.Escalate2Minutes = minutes(v, "escalate2Minutes", "Eskalasi 2 (menit)", &p)
	switch {
	case in.Escalate2Minutes == nil || p.Has("escalate2Minutes"):
	case in.Escalate1Minutes == nil:
		p.Add("escalate2Minutes", "Isi eskalasi 1 lebih dulu.")
	case *in.Escalate2Minutes <= *in.Escalate1Minutes:
		p.Add("escalate2Minutes", "Eskalasi 2 harus sesudah eskalasi 1.")
	}
	in.MatrixCells = nonNil(record.Codes(v, "matrixCells", "Sel matriks", &p))
	for i, c := range in.MatrixCells {
		c = strings.ToLower(c)
		if !containsFold(Cells, c) {
			p.Add("matrixCells", "Sel matriks berbentuk <dampak>:<urgensi>, dampak person, unit, atau company; urgensi low, medium, atau high.")
			break
		}
		in.MatrixCells[i] = c
	}
	return in, p
}

func requiredMinutes(v record.Values, key, label string, p *record.Problems) int {
	n := record.RequiredInt(v, key, label, 1, p)
	if n > MaxMinutes && !p.Has(key) {
		p.Add(key, fmt.Sprintf("%s paling lama %d menit.", label, MaxMinutes))
	}
	return n
}

func priorityValues(x Priority) record.Values {
	v := record.ValuesOf(x.Base)
	v["rank"], v["color"], v["responseMinutes"], v["resolveMinutes"] = x.Rank, x.Color, x.ResponseMinutes, x.ResolveMinutes
	v["aroundClock"], v["warnPercent"], v["escalate1Minutes"], v["escalate2Minutes"] = x.AroundClock, x.WarnPercent, optInt(x.Escalate1Minutes), optInt(x.Escalate2Minutes)
	v["matrixCells"] = list(x.MatrixCells)
	return v
}

var priorityCols = []string{"rank", "color", "response_minutes", "resolve_minutes", "around_clock", "warn_percent", "escalate1_minutes", "escalate2_minutes", "matrix_cells"}

func scanPriority(row pgx.Row) (Priority, error) {
	var x Priority
	var rank, warn int16
	err := x.Scan(row, &rank, &x.Color, &x.ResponseMinutes, &x.ResolveMinutes, &x.AroundClock, &warn, &x.Escalate1Minutes, &x.Escalate2Minutes, &x.MatrixCells)
	x.Rank, x.WarnPercent, x.MatrixCells = int(rank), int(warn), nonNil(x.MatrixCells)
	return x, err
}

func NewPriorities(db *database.DB) *master.Service[Priority, PriorityInput] {
	return &master.Service[Priority, PriorityInput]{
		Spec: master.Spec[Priority, PriorityInput]{
			Menu: "pm.ticketPriority", Table: "ticket_priority", Noun: "Prioritas tiket", Import: priorityImportSpec(),
			// One write at a time: a rank and a matrix cell belong to one priority.
			Serialize: true,
			Base:      func(x *Priority) *record.Base { return &x.Base }, Values: priorityValues, Parse: ParsePriority,
			SetCode: func(in *PriorityInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *PriorityInput, stored *Priority, p record.Problems) (record.Problems, error) {
				self := ""
				if stored != nil {
					self = stored.ID
				}
				if !p.Has("rank") {
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.ticket_priority WHERE rank = $1 AND NOT is_deleted AND id::text <> $2`, in.Rank, self).Scan(&other)
					switch {
					case err == nil:
						p.Add("rank", fmt.Sprintf("Urutan %d sudah dipakai prioritas %s.", in.Rank, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				if len(in.MatrixCells) > 0 && !p.Has("matrixCells") {
					var other, cell string
					err := db.Q(ctx).QueryRow(ctx, `SELECT x.name, c FROM pm.ticket_priority x, unnest(x.matrix_cells) c WHERE NOT x.is_deleted AND x.id::text <> $2
						AND c = ANY($1::text[]) ORDER BY x.rank LIMIT 1`, in.MatrixCells, self).Scan(&other, &cell)
					switch {
					case err == nil:
						p.Add("matrixCells", fmt.Sprintf("Sel %s sudah milik prioritas %s.", CellLabels[cell], other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "ticket_priority", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Prioritas %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Priority, PriorityInput]{DB: db, Table: "ticket_priority", Cols: priorityCols, Scan: scanPriority,
			Input: func(in *PriorityInput) *record.Input { return &in.Input },
			Args: func(in PriorityInput) []any {
				return []any{in.Rank, in.Color, in.ResponseMinutes, in.ResolveMinutes, in.AroundClock, in.WarnPercent, in.Escalate1Minutes, in.Escalate2Minutes, in.MatrixCells}
			},
			Order: "rank, lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
