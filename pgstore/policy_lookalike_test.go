package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleg-tkachuk/limes/meter"
)

// sqlCountUsage counts the limes.usage rows the policies admit, naming
// nothing the search path resolves but the policies' own comparisons.
const sqlCountUsage = `SELECT pg_catalog.count(*) FROM limes.usage`

// The policy functions compare in full whatever path the session that runs
// them has: a consumer's own transaction under a path with the look-alikes
// first reads the rows its tenant setting admits, and no look-alike runs.
func TestThePoliciesResolveNoLookalike(t *testing.T) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	if _, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, sqlCreatePinLookalike); err != nil {
		t.Fatalf("create the look-alikes: %v", err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropPinLookalike); err != nil {
			t.Errorf("drop the look-alikes: %v", err)
		}
	})
	cfg := app.Config()
	cfg.ConnConfig.RuntimeParams[searchPathParam] = pinPaths["look-alikes before pg_catalog"]
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlSetScope, SettingTenant, f.mine.String(), SettingAllTenants, ""); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRow(ctx, sqlCountUsage).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			t.Error("the tenant's own usage rows were not admitted")
		}
		return nil
	})
	if err != nil {
		t.Errorf("a consumer's read under the policies on a look-alike path: %v", err)
	}
}
