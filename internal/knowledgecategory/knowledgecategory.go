// Package knowledgecategory is the master "Kategori Pengetahuan" (e-Knowledge, menu pm.knowledgeCategory): how the
// help centre groups its documents and FAQ — FAQ, user guides, SOP, policies, training material — optionally tied to
// one module (its Beranda application id), in the order the help centre shows them. Content lives in the e-Knowledge
// service (ALIR_KNOWLEDGE_SERVICE), which reads the categories at GET /pm/knowledge-categories.
// A global master: one content item may be shown to several companies, so they all read the same categories; only a
// platform admin changes them.
package knowledgecategory

import (
	"context"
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

// MaxSortOrder is the largest position of a category.
const MaxSortOrder = 999

var moduleRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type Category struct {
	record.Base
	ModuleKey *string `json:"moduleKey"`
	SortOrder int     `json:"sortOrder"`
}

type Input struct {
	record.Input
	ModuleKey *string
	SortOrder int
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	if in.ModuleKey = record.OptionalText(v, "moduleKey", "Modul terkait", 40, &p); in.ModuleKey != nil && !p.Has("moduleKey") {
		k := strings.ToLower(*in.ModuleKey)
		in.ModuleKey = &k
		if !moduleRe.MatchString(k) {
			p.Add("moduleKey", "Modul terkait berupa kode aplikasi Beranda: huruf kecil, angka, tanda hubung, mis. freight-forwarding.")
		}
	}
	if n := record.OptionalInt(v, "sortOrder", "Urutan", 0, &p); n != nil && !p.Has("sortOrder") {
		if *n > MaxSortOrder {
			p.Add("sortOrder", fmt.Sprintf("Urutan paling besar %d.", MaxSortOrder))
		}
		in.SortOrder = *n
	}
	return in, p
}

func values(x Category) record.Values {
	v := record.ValuesOf(x.Base)
	v["moduleKey"], v["sortOrder"] = record.Opt(x.ModuleKey), x.SortOrder
	return v
}

func scan(row pgx.Row) (Category, error) {
	var x Category
	var n int16
	err := x.Scan(row, &x.ModuleKey, &n)
	x.SortOrder = int(n)
	return x, err
}

func New(db *database.DB) *master.Service[Category, Input] {
	return &master.Service[Category, Input]{
		Spec: master.Spec[Category, Input]{
			Menu: "pm.knowledgeCategory", Table: "knowledge_category", Noun: "Kategori pengetahuan", Global: true, Import: importSpec(),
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
				other, err := refs.Duplicate(ctx, db, "knowledge_category", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Kategori %s sudah ada.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Category, Input]{DB: db, Table: "knowledge_category", Cols: []string{"module_key", "sort_order"}, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.ModuleKey, in.SortOrder} },
			Order: "sort_order, lower(name)",
		},
		DB: db, Codes: codeprefix.Global{DB: db, Prefix: "MKG", Digits: 3}, Events: outbox.Writer{DB: db},
	}
}

func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKG001"),
			master.NameColumn("Nama Kategori", "Panduan Pengguna"),
			{Header: "Modul Terkait", Key: "moduleKey", Hint: "Kode aplikasi Beranda, mis. freight-forwarding. Kosong berarti umum (semua modul).", Example: "freight-forwarding", Width: 20},
			{Header: "Urutan", Key: "sortOrder", Convert: master.Integer, Hint: "0–999, yang kecil tampil lebih dulu. Kosong berarti 0.", Example: "20", Width: 10},
		}, master.TailColumns()),
	}
}

// Item is an active category as the help centre and the e-Knowledge service read it.
type Item struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	ModuleKey   *string `json:"moduleKey"`
	SortOrder   int     `json:"sortOrder"`
}

// ReadRoutes serves the categories in use to every signed-in user (the help centre and the e-Knowledge service),
// whatever their rights on the master itself:
//
//	GET /pm/knowledge-categories   active categories valid today, in order: [{code, name, description, moduleKey, sortOrder}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/knowledge-categories", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT code, name, description, module_key, sort_order FROM pm.knowledge_category
			WHERE is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)
			ORDER BY sort_order, lower(name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Item{}
		for rows.Next() {
			var x Item
			var n int16
			if err := rows.Scan(&x.Code, &x.Name, &x.Description, &x.ModuleKey, &n); err != nil {
				return err
			}
			x.SortOrder = int(n)
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
