package master

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"sync"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// counted is a registered master as the counts endpoint reads it: its menu and how many live records it has.
type counted struct {
	menu  string
	count func(ctx context.Context) (int, error)
}

var (
	countersMu sync.Mutex
	counters   = map[string]counted{}
)

// register keeps a master for GET /pm/master-counts (Routes does it for every master).
func register(base, menu string, count func(ctx context.Context) (int, error)) {
	countersMu.Lock()
	defer countersMu.Unlock()
	counters[base] = counted{menu: menu, count: count}
}

// CountRoutes registers GET /pm/master-counts: the number of live records of every registered master the caller may
// read, by its path ({"/pm/masters/grades": 7, …}), so an overview shows the numbers without reading every list.
func CountRoutes(mux *http.ServeMux) {
	mux.Handle("GET /pm/master-counts", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		countersMu.Lock()
		bases := make([]string, 0, len(counters))
		for b := range counters {
			bases = append(bases, b)
		}
		countersMu.Unlock()
		sort.Strings(bases)
		out := map[string]int{}
		for _, b := range bases {
			c := counters[b]
			if _, err := access.Require(r.Context(), c.menu, "read"); err != nil {
				var ae *apperr.Error
				if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized) {
					continue // a master the role may not read is left out
				}
				return err
			}
			n, err := c.count(r.Context())
			if err != nil {
				return err
			}
			out[b] = n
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
