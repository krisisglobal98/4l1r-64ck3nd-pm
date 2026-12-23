package master

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// A page of a master's list, worked out on the server (GET <base>?page=…): the browser no longer reads every record
// of a large master (business partners, exchange rates, charges) to show 25 of them. The rules are the list page's:
//
//   - q with qf=a,b: a record whose text of one of those fields holds q (any case); qv.<field>=x,y: or whose field
//     holds one of those values (a relation or choice whose label the browser found to match q).
//   - f.<field>=… with fk.<field>=text|number|date|switch|select: the list's filters (text holds; number and date
//     from f.<field> to t.<field>; switch true/false; select one value or an empty one, a list field holding it).
//   - in=a,b: only those codes (records marked Data lama). key=<field> names the code field (default code).
//   - sort=<field>&dir=desc, sl={"labels":{value:label},"empty":"–","bool":false}: the column's text as the browser
//     shows it (a relation's or choice's label, a list's labels joined, yes/no), compared as the browser compares text
//     (CLDR collation, Indonesian, numbers by value); numbers by size. Default: the code, compared the same way.
//   - facets=a,b: for each field, how many records hold each value (over every record, as the filter lists show).
//   - size=0: every matching record (an export); fields=a,b: only those keys.
//   - A lookup window's search: q0, q1, … one word each, every word in one of the qf fields or (qv0.<field>, …) among
//     that word's matching values; a qf field main:<list>.<key> is the key of the list's primary row (else its first);
//     fk.<field>=anyof with f.<field>=a,b: the field holds one of them; last=a,b: those codes after the others (Data
//     lama); not=a,b: those codes left out (replaced Data lama).
type pageAnswer struct {
	Items  []map[string]any          `json:"items"`
	Total  int                       `json:"total"`
	All    int                       `json:"all"` // records before search and filters
	Page   int                       `json:"page"`
	Size   int                       `json:"size"`
	Facets map[string]map[string]int `json:"facets,omitempty"`
}

func records[T any](list []T) ([]map[string]any, error) {
	b, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	return out, json.Unmarshal(b, &out)
}

// text is a value as the browser writes it (String(x)): numbers without trailing zeros, true/false, a list joined.
func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = text(e)
		}
		return strings.Join(parts, ",")
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// values are the values a field holds for a choice filter: a list's items ([""] when empty), else the one value.
func values(v any) []string {
	if l, ok := v.([]any); ok {
		if len(l) == 0 {
			return []string{""}
		}
		out := make([]string, len(l))
		for i, e := range l {
			out[i] = text(e)
		}
		return out
	}
	return []string{text(v)}
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return true
	}
	return true
}

func list(q url.Values, k string) []string {
	var out []string
	for _, s := range strings.Split(q.Get(k), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// field is a record's text for a search field: a plain field, or main:<list>.<key> (the primary row's key, else the
// first row's).
func field(r map[string]any, f string) string {
	if !strings.HasPrefix(f, "main:") {
		return text(r[f])
	}
	list, key, _ := strings.Cut(strings.TrimPrefix(f, "main:"), ".")
	rows, _ := r[list].([]any)
	var pick map[string]any
	for _, x := range rows {
		if m, ok := x.(map[string]any); ok {
			if pick == nil {
				pick = m
			}
			if truthy(m["primary"]) {
				pick = m
				break
			}
		}
	}
	if pick == nil {
		return ""
	}
	return text(pick[key])
}

// pass: does the record pass every filter (the list page's passes)?
func pass(r map[string]any, q url.Values) bool {
	for k := range q {
		if !strings.HasPrefix(k, "f.") {
			continue
		}
		field := k[2:]
		vals := []string{q.Get(k)}
		if q.Has("t." + field) {
			vals = append(vals, q.Get("t."+field)) // a range's upper end
		}
		kind := q.Get("fk." + field)
		if kind != "select" && !anyFilled(vals) {
			continue
		}
		x := r[field]
		switch kind {
		case "anyof":
			want := set(strings.Split(vals[0], ","))
			found := false
			for _, v := range values(x) {
				if want[v] {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		case "text":
			if !strings.Contains(strings.ToLower(text(x)), strings.ToLower(strings.TrimSpace(vals[0]))) {
				return false
			}
		case "number", "date":
			from, to := "", ""
			if len(vals) > 0 {
				from = vals[0]
			}
			if len(vals) > 1 {
				to = vals[1]
			}
			if x == nil || text(x) == "" {
				return false
			}
			cmp := func(a string) int {
				if kind == "number" {
					fa, _ := strconv.ParseFloat(a, 64)
					fx, _ := strconv.ParseFloat(text(x), 64)
					switch {
					case fx < fa:
						return -1
					case fx > fa:
						return 1
					}
					return 0
				}
				return strings.Compare(text(x), a)
			}
			if (from != "" && cmp(from) < 0) || (to != "" && cmp(to) > 0) {
				return false
			}
		case "switch":
			if strconv.FormatBool(truthy(x)) != vals[0] {
				return false
			}
		default: // select
			want := ""
			if len(vals) > 0 {
				want = vals[0]
			}
			found := false
			for _, v := range values(x) {
				if v == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func anyFilled(xs []string) bool {
	for _, x := range xs {
		if x != "" {
			return true
		}
	}
	return false
}

// CodeLister is a Repo that can read only the records of some codes (a business partner's lists are costly to read).
type CodeLister[T any] interface {
	ListByCodes(ctx context.Context, codes []string) ([]T, error)
}

// namedCodes: the codes of ?in=a,b when the page can be worked out from those records alone: a page whose records
// are named by code, with no facets (they count every record) and no ?key= other than the code.
func namedCodes(q url.Values) ([]string, bool) {
	if !q.Has("page") || !q.Has("in") || len(list(q, "facets")) > 0 || (q.Get("key") != "" && q.Get("key") != "code") {
		return nil, false
	}
	return list(q, "in"), true
}

// paged answers one page of the records by the query (see pageAnswer).
func paged(all []map[string]any, q url.Values) pageAnswer {
	key := q.Get("key")
	if key == "" {
		key = "code"
	}
	ans := pageAnswer{Facets: map[string]map[string]int{}}
	for _, f := range list(q, "facets") {
		counts := map[string]int{}
		switch q.Get("fk." + f) {
		case "switch":
			for _, r := range all {
				counts[strconv.FormatBool(truthy(r[f]))]++
			}
		default:
			for _, r := range all {
				for _, v := range values(r[f]) {
					counts[v]++
				}
			}
		}
		ans.Facets[f] = counts
	}

	term := strings.ToLower(strings.TrimSpace(q.Get("q")))
	qf := list(q, "qf")
	qv := map[string]map[string]bool{}
	for k := range q {
		if strings.HasPrefix(k, "qv.") {
			qv[k[3:]] = set(list(q, k))
		}
	}
	var in map[string]bool
	if q.Has("in") {
		in = set(list(q, "in"))
	}
	not, last := set(list(q, "not")), set(list(q, "last"))
	// A lookup's words (q0, q1, …): each must be found.
	type word struct {
		w  string
		qv map[string]map[string]bool
	}
	var words []word
	for i := 0; q.Has("q" + strconv.Itoa(i)); i++ {
		w := word{w: strings.ToLower(q.Get("q" + strconv.Itoa(i))), qv: map[string]map[string]bool{}}
		pre := "qv" + strconv.Itoa(i) + "."
		for k := range q {
			if strings.HasPrefix(k, pre) {
				w.qv[k[len(pre):]] = set(list(q, k))
			}
		}
		words = append(words, w)
	}
	out := make([]map[string]any, 0, len(all))
	for _, r := range all {
		if (in != nil && !in[text(r[key])]) || not[text(r[key])] {
			continue
		}
		found := true
		for _, w := range words {
			hit := false
			for _, f := range qf {
				if strings.Contains(strings.ToLower(field(r, f)), w.w) {
					hit = true
					break
				}
			}
			for f, ok := range w.qv {
				if hit {
					break
				}
				for _, v := range values(r[f]) {
					if ok[v] {
						hit = true
						break
					}
				}
			}
			if !hit {
				found = false
				break
			}
		}
		if !found {
			continue
		}
		if !pass(r, q) {
			continue
		}
		if term != "" {
			hit := false
			for _, f := range qf {
				if strings.Contains(strings.ToLower(field(r, f)), term) {
					hit = true
					break
				}
			}
			for f, ok := range qv {
				if hit {
					break
				}
				for _, v := range values(r[f]) {
					if ok[v] {
						hit = true
						break
					}
				}
			}
			if !hit {
				continue
			}
		}
		out = append(out, r)
	}

	by, desc := q.Get("sort"), q.Get("dir") == "desc"
	var shown struct {
		Labels map[string]string `json:"labels"`
		Empty  string            `json:"empty"`
		Bool   bool              `json:"bool"`
	}
	shown.Empty = "–"
	if sl := q.Get("sl"); sl != "" {
		_ = json.Unmarshal([]byte(sl), &shown)
	}
	label := func(v string) string {
		if l, ok := shown.Labels[v]; ok {
			return l
		}
		return v
	}
	// display is the column's text for v, as the list page writes it.
	display := func(v any) string {
		if shown.Bool {
			return label(strconv.FormatBool(truthy(v)))
		}
		if l, ok := v.([]any); ok {
			if len(l) == 0 {
				return shown.Empty
			}
			parts := make([]string, len(l))
			for i, e := range l {
				parts[i] = label(text(e))
			}
			return strings.Join(parts, ", ")
		}
		if v == nil || text(v) == "" {
			return shown.Empty
		}
		return label(text(v))
	}
	coll := collate.New(language.Indonesian, collate.Numeric) // one per request: a collator is not safe to share
	cmp := func(a, b map[string]any) int {
		if by == "" {
			return coll.CompareString(text(a[key]), text(b[key]))
		}
		x, y := a[by], b[by]
		fx, nx := x.(float64)
		fy, ny := y.(float64)
		if nx && ny {
			switch {
			case fx < fy:
				return -1
			case fx > fy:
				return 1
			}
			return 0
		}
		return coll.CompareString(display(x), display(y))
	}
	sort.SliceStable(out, func(i, j int) bool {
		// Data lama after the others, whatever the order.
		if li, lj := last[text(out[i][key])], last[text(out[j][key])]; li != lj {
			return lj
		}
		c := cmp(out[i], out[j])
		if desc {
			return c > 0
		}
		return c < 0
	})

	ans.Total, ans.All = len(out), len(all)
	ans.Page, _ = strconv.Atoi(q.Get("page"))
	ans.Size, _ = strconv.Atoi(q.Get("size"))
	if ans.Page < 1 {
		ans.Page = 1
	}
	if ans.Size < 0 {
		ans.Size = 0
	}
	items := out
	if ans.Size > 0 {
		from := (ans.Page - 1) * ans.Size
		if from > len(out) {
			from = len(out)
		}
		to := from + ans.Size
		if to > len(out) {
			to = len(out)
		}
		items = out[from:to]
	}
	if fs := list(q, "fields"); len(fs) > 0 {
		want := set(fs)
		slim := make([]map[string]any, len(items))
		for i, r := range items {
			m := map[string]any{}
			for k, v := range r {
				if want[k] {
					m[k] = v
				}
			}
			slim[i] = m
		}
		items = slim
	}
	ans.Items = items
	return ans
}
