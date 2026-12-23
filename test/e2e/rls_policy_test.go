//go:build e2e

// The tenant policies of Portal Master read the tenant once per statement.
package e2e

import (
	"context"
	"testing"
)

// Row-Level Security must read the tenant once per statement: a policy written `tenant_id = <function>()` runs the function
// for every row (and keeps the planner from using the tenant in an index; 5x slower counts on the production data). The
// policies are written with a sub-select (migration rls_initplan); a table made later with the old form fails here.
func TestRLSPoliciesReadTenantOnce(t *testing.T) {
	var total, plain int
	if err := owner.QueryRow(context.Background(), `SELECT count(*), count(*) FILTER (WHERE qual NOT LIKE '%SELECT%' OR coalesce(with_check, qual) NOT LIKE '%SELECT%')
		FROM pg_policies WHERE schemaname = 'pm'`).Scan(&total, &plain); err != nil {
		t.Fatal(err)
	}
	if total == 0 {
		t.Fatal("no policies found")
	}
	if plain != 0 {
		t.Errorf("%d of %d policies of schema pm still read the tenant per row: write them as (SELECT ...), see migration rls_initplan", plain, total)
	}
}
