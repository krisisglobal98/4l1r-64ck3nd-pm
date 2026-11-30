// Package calendarsource is the master "Sumber Kalender" (Kalender Perusahaan, menu pm.calendarSource): the modules
// whose entries the company calendar shows next to its own events — Meeting Room now, Cuti, Proyek and Sales/CRM when
// they are built. A module serves GET <feedUrl>?from=&to= in the calendar's entry format and is registered here; the
// calendar service reads the feed with the token of the person looking, so the module keeps deciding what they see.
// A global master (the URLs belong to the installation): only a platform admin changes it.
package calendarsource

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/agendatype"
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

type Source struct {
	record.Base
	SourceKey string  `json:"sourceKey"`
	FeedURL   string  `json:"feedUrl"`
	MenuKey   *string `json:"menuKey"`
	Color     string  `json:"color"`
	Icon      string  `json:"icon"`
}

type Input struct {
	record.Input
	SourceKey, FeedURL string
	MenuKey            *string
	Color, Icon        string
}

var (
	keyRe  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	menuRe = regexp.MustCompile(`^[a-z][A-Za-z0-9]*(\.[a-z][A-Za-z0-9]*)+$`)
)

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	if in.SourceKey = strings.ToLower(record.RequiredText(v, "sourceKey", "Kunci sumber", 30, &p)); in.SourceKey != "" && !p.Has("sourceKey") && !keyRe.MatchString(in.SourceKey) {
		p.Add("sourceKey", "Kunci sumber berisi huruf kecil, angka dan tanda hubung, diawali huruf, mis. mr.")
	}
	if in.FeedURL = record.RequiredText(v, "feedUrl", "URL feed", 300, &p); in.FeedURL != "" && !p.Has("feedUrl") {
		u, err := url.Parse(in.FeedURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			p.Add("feedUrl", "URL feed berupa alamat http(s) lengkap tanpa parameter, mis. http://mr-service:8087/mr/calendar-feed.")
		}
	}
	if in.MenuKey = record.OptionalText(v, "menuKey", "Menu akses", 80, &p); in.MenuKey != nil && !menuRe.MatchString(*in.MenuKey) {
		p.Add("menuKey", "Menu akses berupa kunci menu, mis. mr.booking.")
	}
	in.Color = record.ChoiceOr(v, "color", "Warna", agendatype.Colors, "teal", &p)
	in.Icon = record.ChoiceOr(v, "icon", "Ikon", agendatype.Icons, "calendar", &p)
	return in, p
}

func values(x Source) record.Values {
	v := record.ValuesOf(x.Base)
	v["sourceKey"], v["feedUrl"], v["menuKey"], v["color"], v["icon"] = x.SourceKey, x.FeedURL, record.Opt(x.MenuKey), x.Color, x.Icon
	return v
}

func New(db *database.DB) *master.Service[Source, Input] {
	return &master.Service[Source, Input]{
		Spec: master.Spec[Source, Input]{
			Menu: "pm.calendarSource", Table: "calendar_source", Noun: "Sumber kalender", Global: true, Import: importSpec(),
			Base: func(x *Source) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *Source, p record.Problems) (record.Problems, error) {
				if in.SourceKey == "" || p.Has("sourceKey") {
					return p, nil
				}
				self := ""
				if stored != nil {
					self = stored.ID
				}
				other, err := refs.Duplicate(ctx, db, "calendar_source", "source_key", in.SourceKey, self, false)
				if other != "" {
					p.Add("sourceKey", fmt.Sprintf("Kunci %s sudah dipakai %s.", in.SourceKey, other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[Source, Input]{DB: db, Table: "calendar_source",
			Cols: []string{"source_key", "feed_url", "menu_key", "color", "icon"},
			Scan: func(row pgx.Row) (Source, error) {
				var x Source
				return x, x.Scan(row, &x.SourceKey, &x.FeedURL, &x.MenuKey, &x.Color, &x.Icon)
			},
			Input: func(in *Input) *record.Input { return &in.Input },
			Args:  func(in Input) []any { return []any{in.SourceKey, in.FeedURL, in.MenuKey, in.Color, in.Icon} },
			Order: "lower(name)"},
		DB: db, Codes: codeprefix.Global{DB: db, Prefix: "MSK", Digits: 3}, Events: outbox.Writer{DB: db},
	}
}

func importSpec() *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "sourceKey", Column: "source_key"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MSK001"),
			master.NameColumn("Nama Sumber", "Meeting Room"),
			{Header: "Kunci Sumber", Key: "sourceKey", Hint: "Huruf kecil, angka, tanda hubung; diawali huruf. Wajib.", Example: "mr", Width: 14},
			{Header: "URL Feed", Key: "feedUrl", Hint: "Alamat http(s) lengkap endpoint feed, tanpa parameter. Wajib.", Example: "http://localhost:8087/mr/calendar-feed", Width: 40},
			{Header: "Menu Akses", Key: "menuKey", Hint: "Kunci menu yang harus bisa dibaca agar sumber tampil. Kosong: semua pengguna.", Example: "mr.booking", Width: 16},
			{Header: "Warna", Key: "color", Choices: master.Labels(agendatype.Colors, agendatype.ColorLabels), Convert: master.ByLabel(agendatype.ColorLabels), Hint: "Kosong berarti Toska.", Example: "Toska", Width: 12},
			{Header: "Ikon", Key: "icon", Choices: master.Labels(agendatype.Icons, agendatype.IconLabels), Convert: master.ByLabel(agendatype.IconLabels), Hint: "Kosong berarti Kalender.", Example: "Perusahaan", Width: 18},
		}, master.TailColumns()),
	}
}

// Feed is a registered source as the calendar service reads it.
type Feed struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	FeedURL string  `json:"feedUrl"`
	MenuKey *string `json:"menuKey"`
	Color   string  `json:"color"`
	Icon    string  `json:"icon"`
}

// ReadRoutes serves the active sources to every signed-in user (the calendar service and the calendar page):
//
//	GET /pm/calendar-sources   [{key, name, feedUrl, menuKey, color, icon}]
func ReadRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/calendar-sources", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT source_key, name, feed_url, menu_key, color, icon FROM pm.calendar_source
			WHERE is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)
			ORDER BY lower(name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Feed{}
		for rows.Next() {
			var x Feed
			if err := rows.Scan(&x.Key, &x.Name, &x.FeedURL, &x.MenuKey, &x.Color, &x.Icon); err != nil {
				return err
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
