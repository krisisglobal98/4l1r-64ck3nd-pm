package project

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/record"
)

// Kinds of an extra field.
var FieldKinds = []string{"text", "number", "date", "choice", "yesno"}

var FieldKindLabels = map[string]string{"text": "Teks", "number": "Angka", "date": "Tanggal", "choice": "Pilihan", "yesno": "Ya/Tidak"}

const (
	MaxFields    = 20
	MaxFieldName = 60
	MaxOptions   = 50
	MaxOption    = 100
)

// Field is an extra field the items of a kind of project have. Key is given by the service once and stays when the name
// changes: the items keep what was written under it.
type Field struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Options []string `json:"options"`
}

// FieldRow is a field as the form shows it: its options separated by a comma.
type FieldRow struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"`
	Options *string `json:"options"`
}

func readFields(v record.Values, p *record.Problems) []Field {
	out, seen := []Field{}, map[string]bool{}
	for i, r := range record.Rows(v, "fields", "Field", MaxFields, p) {
		var q record.Problems
		f := Field{Name: record.RequiredText(r, "name", "Nama field", MaxFieldName, &q), Kind: record.ChoiceOr(r, "kind", "Jenis isian", FieldKinds, "text", &q), Options: []string{}}
		if k := record.OptionalText(r, "key", "Kunci field", 40, &q); k != nil {
			f.Key = *k
		}
		if name := strings.ToLower(f.Name); name != "" {
			if seen[name] {
				q.Add("name", "nama field sudah dipakai di atas.")
			}
			seen[name] = true
		}
		options := record.OptionalText(r, "options", "Pilihan", MaxOptions*(MaxOption+2), &q)
		if f.Kind == "choice" && !q.Has("options") {
			f.Options = optionsOf(options, &q)
		}
		record.AddRow(p, "fields", "Field", i, q)
		out = append(out, f)
	}
	return out
}

func optionsOf(s *string, q *record.Problems) []string {
	out := []string{}
	if s != nil {
		for _, x := range strings.FieldsFunc(*s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
			x = strings.TrimSpace(x)
			if x == "" || slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, x) }) {
				continue
			}
			if len([]rune(x)) > MaxOption {
				q.Add("options", fmt.Sprintf("pilihan \"%s\" terlalu panjang (paling banyak %d karakter).", x, MaxOption))
				return out
			}
			out = append(out, x)
		}
	}
	switch {
	case len(out) < 2:
		q.Add("options", "isi minimal dua pilihan, dipisah koma.")
	case len(out) > MaxOptions:
		q.Add("options", fmt.Sprintf("paling banyak %d pilihan.", MaxOptions))
	}
	return out
}

// keyFields gives every field its key: the one it was stored under (named by the form, or of the same name in a
// workbook), else a new one.
func keyFields(fields, stored []Field) {
	free := map[string]bool{}
	for _, f := range stored {
		free[f.Key] = true
	}
	for i := range fields {
		if !free[fields[i].Key] {
			fields[i].Key = ""
		}
		delete(free, fields[i].Key)
	}
	for i := range fields {
		if fields[i].Key != "" {
			continue
		}
		for _, f := range stored {
			if free[f.Key] && strings.EqualFold(f.Name, fields[i].Name) {
				fields[i].Key = f.Key
				delete(free, f.Key)
			}
		}
		if fields[i].Key == "" {
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			fields[i].Key = "f" + hex.EncodeToString(b)
		}
	}
}

func fieldRows(fields []Field) []FieldRow {
	out := make([]FieldRow, len(fields))
	for i, f := range fields {
		out[i] = FieldRow{Key: f.Key, Name: f.Name, Kind: f.Kind}
		if len(f.Options) > 0 {
			s := strings.Join(f.Options, ", ")
			out[i].Options = &s
		}
	}
	return out
}

func fieldsOf(raw []byte) ([]Field, error) {
	out := []Field{}
	return out, json.Unmarshal(raw, &out)
}

// fieldCell reads the cell of a workbook: one field per line, "Name | kind | options".
func fieldCell(ctx context.Context, s string) (any, string, error) {
	rows, problem := cellRows(s, 3)
	if problem != "" {
		return nil, problem, nil
	}
	kind := master.ByLabel(FieldKindLabels)
	out := []any{}
	for i, r := range rows {
		k := any("text")
		if r[1] != "" {
			got, problem, err := kind(ctx, r[1])
			if err != nil {
				return nil, "", err
			}
			if problem != "" {
				return nil, fmt.Sprintf("Baris %d: jenis isian \"%s\" tidak dikenal (Teks, Angka, Tanggal, Pilihan, Ya/Tidak).", i+1, r[1]), nil
			}
			k = got
		}
		out = append(out, map[string]any{"name": r[0], "kind": k, "options": textOrNil(r[2])})
	}
	return out, "", nil
}
