// Package securitylevel is the master "Tingkat Kerahasiaan" (e-Arsip and Persuratan, menu pm.securityLevel): Biasa,
// Terbatas, Rahasia, Sangat Rahasia, ranked from the most open, with what a reader who may open a record does by
// default (download, print) and whether every copy carries a watermark with the reader's name and time.
package securitylevel

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

type Level struct {
	record.Base
	Rank          int  `json:"rank"`
	AllowDownload bool `json:"allowDownload"`
	AllowPrint    bool `json:"allowPrint"`
	Watermark     bool `json:"watermark"`
}

type Input struct {
	record.Input
	Rank                                 int
	AllowDownload, AllowPrint, Watermark bool
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Rank = record.RequiredInt(v, "rank", "Urutan", 1, &p)
	if in.Rank > 9 && !p.Has("rank") {
		p.Add("rank", "Urutan 1 sampai 9 (1 paling terbuka).")
	}
	in.AllowDownload = record.Bool(v, "allowDownload", "Boleh diunduh", true, &p)
	in.AllowPrint = record.Bool(v, "allowPrint", "Boleh dicetak", true, &p)
	in.Watermark = record.Bool(v, "watermark", "Watermark", false, &p)
	return in, p
}

func values(x Level) record.Values {
	v := record.ValuesOf(x.Base)
	v["rank"], v["allowDownload"], v["allowPrint"], v["watermark"] = x.Rank, x.AllowDownload, x.AllowPrint, x.Watermark
	return v
}

var cols = []string{"rank::int", "allow_download", "allow_print", "watermark"}

func scan(row pgx.Row) (Level, error) {
	var x Level
	return x, x.Scan(row, &x.Rank, &x.AllowDownload, &x.AllowPrint, &x.Watermark)
}

func New(db *database.DB) *master.Service[Level, Input] {
	return &master.Service[Level, Input]{
		Spec: master.Spec[Level, Input]{
			Menu: "pm.securityLevel", Table: "security_level", Noun: "Tingkat kerahasiaan", Import: importSpec(),
			Base: func(x *Level) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Level, p record.Problems) (record.Problems, error) {
				self := ""
				if stored != nil {
					self = stored.ID
				}
				if in.Name != "" && !p.Has("name") {
					other, err := refs.Duplicate(ctx, db, "security_level", "name", in.Name, self, true)
					if err != nil {
						return p, err
					}
					if other != "" {
						p.Add("name", fmt.Sprintf("Tingkat kerahasiaan %s sudah memakai nama ini.", other))
					}
				}
				if !p.Has("rank") {
					var other, name string
					switch err := db.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.security_level WHERE rank = $1 AND NOT is_deleted AND id::text <> $2`, in.Rank, self).Scan(&other, &name); {
					case err == nil:
						p.Add("rank", fmt.Sprintf("Urutan %d sudah dipakai %s (%s).", in.Rank, name, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				return p, nil
			},
		},
		Repo: master.TableRepo[Level, Input]{DB: db, Table: "security_level", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.Rank, in.AllowDownload, in.AllowPrint, in.Watermark} },
			Order: "rank",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}, {Key: "rank", Column: "rank"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MTK001"),
			master.NameColumn("Nama Tingkat", "Terbatas"),
			{Header: "Urutan", Key: "rank", Required: true, Hint: "1 sampai 9, 1 paling terbuka. Tidak boleh sama dengan tingkat lain.", Example: "2", Width: 10},
			{Header: "Boleh Diunduh", Key: "allowDownload", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Bawaan bagi pembaca yang berhak. Kosong berarti Ya.", Example: "Ya", Width: 12},
			{Header: "Boleh Dicetak", Key: "allowPrint", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Kosong berarti Ya.", Example: "Ya", Width: 12},
			{Header: "Watermark", Key: "watermark", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: pratinjau, unduhan, dan cetakan memuat nama pembaca dan waktu. Kosong berarti Tidak.", Example: "Ya", Width: 12},
		}, master.TailColumns()),
	}
}
