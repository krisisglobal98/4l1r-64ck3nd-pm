package master

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// counted is a registered master as the counts endpoint reads it: its menu and how many live records it has.
type counted struct {
	menu string
	// table: the master's table in schema pm when its live records are exactly those of that table (not is_deleted):
	// all such masters are counted by one query. Empty: count reads the list (a master whose list is made otherwise).
	table string
	count func(ctx context.Context) (int, error)
}

var (
	countersMu sync.Mutex
	counters   = map[string]counted{}
)

// register keeps a master for GET /pm/master-counts (Routes does it for every master).
func register(base, menu, table string, count func(ctx context.Context) (int, error)) {
	countersMu.Lock()
	defer countersMu.Unlock()
	counters[base] = counted{menu: menu, table: table, count: count}
}

// listCounted are the masters whose records are not simply the rows of their table (their list is made otherwise): they
// are counted by their list. Every other master is counted by one query over its table; the end-to-end test
// (TestMasterCountsMatchLists) checks each against the length of its own list.
var listCounted = map[string]bool{}

// tableName keeps a table name safe to put in the counting query (the names come from the code, never from a request).
func tableName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// CountRoutes registers GET /pm/master-counts: the number of live records of every registered master the caller may
// read, by its path ({"/pm/masters/grades": 7, …}), so an overview shows the numbers without reading every list.
func CountRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/master-counts", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		countersMu.Lock()
		bases := make([]string, 0, len(counters))
		for b := range counters {
			bases = append(bases, b)
		}
		countersMu.Unlock()
		sort.Strings(bases)
		out := map[string]int{}
		var union []string // masters counted together, one query
		byTable := map[string]string{}
		for _, b := range bases {
			c := counters[b]
			if _, err := access.Require(r.Context(), c.menu, "read"); err != nil {
				var ae *apperr.Error
				if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized) {
					continue // a master the role may not read is left out
				}
				return err
			}
			if c.table != "" && tableName(c.table) && !listCounted[b] {
				union = append(union, "SELECT '"+b+"' AS b, count(*)::int AS n FROM pm."+c.table+" WHERE NOT is_deleted")
				byTable[b] = c.table
				continue
			}
			n, err := c.count(r.Context())
			if err != nil {
				return err
			}
			out[b] = n
		}
		if len(union) > 0 {
			rows, err := db.Q(r.Context()).Query(r.Context(), strings.Join(union, " UNION ALL "))
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var b string
				var n int
				if err := rows.Scan(&b, &n); err != nil {
					return err
				}
				out[b] = n
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}

// Usage is what still uses a record (the same check a delete makes): "6 unit, 4 jabatan", empty when nothing does.
func (s *Service[T, I]) Usage(ctx context.Context, code string) ([]string, error) {
	if _, err := access.Require(ctx, s.Spec.Menu, "read"); err != nil {
		return nil, err
	}
	if !record.LookupKey(code) {
		return nil, apperr.NotFound()
	}
	stored, err := s.Repo.Get(ctx, code, false)
	if err != nil {
		return nil, notFound(err)
	}
	used, err := refs.UsedBy(ctx, s.DB, s.Spec.Table, s.Spec.Base(&stored).ID)
	if used == nil {
		used = []string{}
	}
	return used, err
}
