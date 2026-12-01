// Package formsetting is "Pengaturan Form": per tenant, which fields of a module's form show, are required or hidden
// (Tampil / Wajib / Sembunyi). The forms and their fields are fixed in Forms; the tenant's choices are kept in
// pm.form_setting only where they depart from a field's default. Core fields — those a module cannot work without,
// e.g. the Operation job's date, ports and customer — are locked: always shown and required.
//
// Relations are kept whole: a field that needs another (Field.Needs, also across forms, e.g. the invoice's faktur
// number needs the marketing's PPN) may not show while that one is hidden. Every save is checked against the
// settings of all forms, so hiding a field another form still needs is refused.
//
// GET /pm/form-settings and GET /pm/form-settings/{form} are open to every signed-in user of the tenant (the modules
// shape their forms and check required fields with them); PUT /pm/form-settings/{form} needs the right to change
// System Parameters (menu pm.systemParameter, Ubah).
package formsetting

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Modes of a field.
const (
	Show     = "show"
	Required = "required"
	Hidden   = "hidden"
)

var allModes = []string{Show, Required, Hidden}

var modeWord = map[string]string{Show: "Tampil", Required: "Wajib", Hidden: "Sembunyi"}

// Link is a related field, maybe of another form, with its mode now.
type Link struct {
	Form     string `json:"form"`
	FormName string `json:"formName"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Mode     string `json:"mode"`
}

// Field is one field of a form.
type Field struct {
	Key    string   `json:"key"`
	Label  string   `json:"label"`
	Group  string   `json:"group"`
	Locked bool     `json:"locked"`          // core: always shown and required
	Mode   string   `json:"mode"`            // the tenant's (the default until changed)
	Modes  []string `json:"modes,omitempty"` // allowed modes; none: all three
	// Needs: the fields this one cannot work without ("<form>:<key>" in another form).
	Needs []string `json:"-"`
	// Default is the mode a field has until the tenant changes it.
	Default    string `json:"default"`
	NeedsLinks []Link `json:"needs,omitempty"`
	NeededBy   []Link `json:"neededBy,omitempty"`
}

// Form is a module's form whose fields a tenant may set.
type Form struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	Module string  `json:"module"`
	Desc   string  `json:"desc"`
	Fields []Field `json:"fields,omitempty"`
	// Changed counts the fields the tenant set away from their default.
	Changed int `json:"changed"`
}

func formOf(key string) (Form, bool) {
	for _, f := range Forms {
		if f.Key == key {
			return f, true
		}
	}
	return Form{}, false
}

// ref splits a needed field into its form and key (a bare key is of the field's own form).
func ref(own, need string) (string, string) {
	if i := strings.Index(need, ":"); i > 0 {
		return need[:i], need[i+1:]
	}
	return own, need
}

func fieldOf(form, key string) (Form, Field, bool) {
	f, ok := formOf(form)
	if !ok {
		return f, Field{}, false
	}
	for _, x := range f.Fields {
		if x.Key == key {
			return f, x, true
		}
	}
	return f, Field{}, false
}

func allowed(x Field, m string) bool {
	if x.Locked {
		return m == Required
	}
	list := x.Modes
	if len(list) == 0 {
		list = allModes
	}
	for _, y := range list {
		if y == m {
			return true
		}
	}
	return false
}

// settings is the tenant's mode of every field of every form ("<form>:<key>" → mode), defaults filled in.
type settings map[string]string

func (st settings) mode(form, key string) string { return st[form+":"+key] }

func loadSettings(ctx context.Context, db *database.DB) (settings, error) {
	st := settings{}
	for _, f := range Forms {
		for _, x := range f.Fields {
			st[f.Key+":"+x.Key] = x.Mode
		}
	}
	rows, err := db.Q(ctx).Query(ctx, `SELECT form_key, field_key, mode FROM pm.form_setting`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f, k, m string
		if err := rows.Scan(&f, &k, &m); err != nil {
			return nil, err
		}
		if _, x, ok := fieldOf(f, k); ok && !x.Locked && allowed(x, m) {
			st[f+":"+k] = m
		}
	}
	return st, rows.Err()
}

// view is a form with the tenant's modes and each field's relations.
func view(f Form, st settings) Form {
	out := f
	out.Fields = make([]Field, len(f.Fields))
	for i, x := range f.Fields {
		x.Default = x.Mode
		x.Mode = st.mode(f.Key, x.Key)
		if x.Mode != x.Default {
			out.Changed++
		}
		for _, n := range x.Needs {
			nf, nk := ref(f.Key, n)
			if of, y, ok := fieldOf(nf, nk); ok {
				x.NeedsLinks = append(x.NeedsLinks, Link{Form: nf, FormName: of.Name, Key: nk, Label: y.Label, Mode: st.mode(nf, nk)})
			}
		}
		out.Fields[i] = x
	}
	// Who needs each field, over every form.
	for _, of := range Forms {
		for _, y := range of.Fields {
			for _, n := range y.Needs {
				nf, nk := ref(of.Key, n)
				if nf != f.Key {
					continue
				}
				for i := range out.Fields {
					if out.Fields[i].Key == nk {
						out.Fields[i].NeededBy = append(out.Fields[i].NeededBy, Link{Form: of.Key, FormName: of.Name, Key: y.Key, Label: y.Label, Mode: st.mode(of.Key, y.Key)})
					}
				}
			}
		}
	}
	return out
}

// broken lists, for the settings st, every field that shows while a field it needs is hidden, as problems on the
// fields of form (the one being saved).
func broken(st settings, form string) record.Problems {
	var p record.Problems
	for _, f := range Forms {
		for _, x := range f.Fields {
			if st.mode(f.Key, x.Key) == Hidden {
				continue
			}
			for _, n := range x.Needs {
				nf, nk := ref(f.Key, n)
				if st.mode(nf, nk) != Hidden {
					continue
				}
				of, y, _ := fieldOf(nf, nk)
				switch {
				case nf == form && f.Key == form:
					p.Add("fields."+nk, fmt.Sprintf("%s dibutuhkan %s; sembunyikan %s juga, atau biarkan %s tampil.", y.Label, x.Label, x.Label, y.Label))
				case nf == form:
					p.Add("fields."+nk, fmt.Sprintf("%s dibutuhkan %s di form %s; sembunyikan %s di sana lebih dulu.", y.Label, x.Label, f.Name, x.Label))
				case f.Key == form:
					p.Add("fields."+x.Key, fmt.Sprintf("%s membutuhkan %s di form %s, yang sedang disembunyikan; tampilkan di sana lebih dulu.", x.Label, y.Label, of.Name))
				}
			}
		}
	}
	return p
}

// Routes registers the form settings.
func Routes(mux *http.ServeMux, db *database.DB) {
	signedIn := func(r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		return nil
	}
	read := func(r *http.Request, fn func(st settings) any) (any, error) {
		var out any
		err := db.InTx(r.Context(), func(ctx context.Context) error {
			st, err := loadSettings(ctx, db)
			if err != nil {
				return err
			}
			out = fn(st)
			return nil
		})
		return out, err
	}
	mux.Handle("GET /pm/form-settings", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		out, err := read(r, func(st settings) any {
			list := make([]Form, len(Forms))
			for i, f := range Forms {
				v := view(f, st)
				v.Fields = nil
				list[i] = v
			}
			return list
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("GET /pm/form-settings/{form}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		f, ok := formOf(r.PathValue("form"))
		if !ok {
			return apperr.NotFound()
		}
		out, err := read(r, func(st settings) any { return view(f, st) })
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("PUT /pm/form-settings/{form}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), "pm.systemParameter", "update")
		if err != nil {
			return err
		}
		f, ok := formOf(r.PathValue("form"))
		if !ok {
			return apperr.NotFound()
		}
		body, err := httpx.DecodeObject(r)
		if err != nil {
			return err
		}
		raw, _ := body["fields"].(map[string]any)
		if raw == nil {
			return apperr.Validation(record.Problems{{Field: "fields", Message: "Kirim fields berupa {kunci: show | required | hidden}."}})
		}
		known := map[string]Field{}
		for _, x := range f.Fields {
			known[x.Key] = x
		}
		var p record.Problems
		want := map[string]string{}
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m, _ := raw[k].(string)
			x, ok := known[k]
			switch {
			case !ok:
				p.Add("fields."+k, fmt.Sprintf("Field %s tidak ada di form %s.", k, f.Name))
			case x.Locked && m != Required:
				p.Add("fields."+k, fmt.Sprintf("%s adalah field inti: selalu tampil dan wajib.", x.Label))
			case !allowed(x, m):
				words := []string{}
				for _, y := range x.Modes {
					words = append(words, modeWord[y])
				}
				if len(words) == 0 {
					words = []string{"Tampil", "Wajib", "Sembunyi"}
				}
				p.Add("fields."+k, fmt.Sprintf("%s: pilih %s.", x.Label, strings.Join(words, " atau ")))
			default:
				want[k] = m
			}
		}
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		var out Form
		err = db.InTx(r.Context(), func(ctx context.Context) error {
			// One save of the settings at a time, so the relation check sees the others' last word.
			if _, err := db.Q(ctx).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('pm.form_setting.' || current_setting('app.tenant_id', true)))`); err != nil {
				return err
			}
			st, err := loadSettings(ctx, db)
			if err != nil {
				return err
			}
			for k, m := range want {
				st[f.Key+":"+k] = m
			}
			if bad := broken(st, f.Key); len(bad) > 0 {
				return apperr.Validation(bad)
			}
			q := db.Q(ctx)
			for k, m := range want {
				x := known[k]
				if x.Locked {
					continue
				}
				if m == x.Mode { // the default: no row
					if _, err := q.Exec(ctx, `DELETE FROM pm.form_setting WHERE form_key = $1 AND field_key = $2`, f.Key, k); err != nil {
						return err
					}
					continue
				}
				if _, err := q.Exec(ctx, `INSERT INTO pm.form_setting (form_key, field_key, mode, updated_by) VALUES ($1, $2, $3, $4)
					ON CONFLICT (tenant_id, form_key, field_key) DO UPDATE SET mode = excluded.mode, updated_at = now(), updated_by = excluded.updated_by`,
					f.Key, k, m, u.ID); err != nil {
					return err
				}
			}
			out = view(f, st)
			return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: "form_setting", AggregateID: u.TenantID, AggregateCode: f.Key,
				Type: "pm.form_setting.updated", Payload: out, ActorID: u.ID})
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
