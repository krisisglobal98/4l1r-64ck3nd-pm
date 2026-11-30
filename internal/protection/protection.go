// Package protection is the master "Kategori Perlindungan" (e-Arsip and Persuratan, menu pm.protectionCategory):
// Personalia, Keuangan, Legal, … Records in a category are opened, and access to them approved, only by the holder
// roles (Auth role codes) besides their owner; a high position alone does not open them. No holder role = Admin only.
package protection

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

type Category struct {
	record.Base
	// HolderRoles as the form writes them ("hrd, sekretaris").
	HolderRoles string `json:"holderRoles"`
	roles       []string
}

type Input struct {
	record.Input
	HolderRoles []string
}

var roleCode = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// ParseRoles reads Auth role codes from "a, b" or a list.
func ParseRoles(v record.Values, key, label string, p *record.Problems) []string {
	var raw []string
	switch x := v[key].(type) {
	case nil:
	case string:
		raw = strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
	case []any:
		for _, y := range x {
			s, ok := y.(string)
			if !ok {
				p.Add(key, label+" berupa kode peran, mis. hrd, legal.")
				return nil
			}
			raw = append(raw, s)
		}
	default:
		p.Add(key, label+" berupa kode peran, mis. hrd, legal.")
		return nil
	}
	out := []string{}
	for _, r := range raw {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" || slices.Contains(out, r) {
			continue
		}
		if len(r) > 40 || !roleCode.MatchString(r) {
			p.Add(key, fmt.Sprintf("\"%s\" bukan kode peran; pakai kode di Peran & Hak Akses, mis. hrd.", r))
			return nil
		}
		out = append(out, r)
	}
	if len(out) > 20 {
		p.Add(key, "Paling banyak 20 peran.")
	}
	return out
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.HolderRoles = ParseRoles(v, "holderRoles", "Peran pemegang", &p)
	return in, p
}

func values(x Category) record.Values {
	v := record.ValuesOf(x.Base)
	v["holderRoles"] = x.HolderRoles
	return v
}

func scan(row pgx.Row) (Category, error) {
	var x Category
	err := x.Scan(row, &x.roles)
	if x.roles == nil {
		x.roles = []string{}
	}
	x.HolderRoles = strings.Join(x.roles, ", ")
	return x, err
}

func New(db *database.DB) *master.Service[Category, Input] {
	return &master.Service[Category, Input]{
		Spec: master.Spec[Category, Input]{
			Menu: "pm.protectionCategory", Table: "protection_category", Noun: "Kategori perlindungan", Import: importSpec(),
			Base: func(x *Category) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Category, p record.Problems) (record.Problems, error) {
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "protection_category", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Kategori perlindungan %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Category, Input]{DB: db, Table: "protection_category", Cols: []string{"holder_roles"}, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				if in.HolderRoles == nil {
					in.HolderRoles = []string{}
				}
				return []any{in.HolderRoles}
			},
			Order: "lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKP001"),
			master.NameColumn("Nama Kategori", "Personalia"),
			{Header: "Peran Pemegang", Key: "holderRoles", Hint: "Kode peran (Peran & Hak Akses) yang membuka arsip kategori ini dan menyetujui aksesnya, dipisah koma. Kosong: hanya Admin.", Example: "hrd", Width: 24},
		}, master.TailColumns()),
	}
}
