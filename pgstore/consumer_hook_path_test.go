package pgstore

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// consumerTable is a table of the consumer's own, in the schema its role's
// search path finds by default, which its hooks name unqualified.
const consumerTable = "consumer_tenants"

const (
	// sqlCreateConsumerTable creates consumerTable for appUser to read.
	sqlCreateConsumerTable = `CREATE TABLE public.` + consumerTable + ` (id uuid PRIMARY KEY);
GRANT SELECT ON public.` + consumerTable + ` TO ` + appUser
	// sqlDropConsumerTable drops it.
	sqlDropConsumerTable = `DROP TABLE IF EXISTS public.` + consumerTable
	// sqlAddConsumerTenant records tenant $1 in it.
	sqlAddConsumerTenant = `INSERT INTO public.` + consumerTable + ` (id) VALUES ($1)`
	// sqlConsumerKnows is how a hook asks it, by the table's bare name, as
	// a consumer's code does; %s tells one hook's statement from another's,
	// so each is prepared where its hook sends it, not found prepared.
	sqlConsumerKnows = `SELECT count(*) FROM ` + consumerTable + ` WHERE id = $1 -- %s`
)

// consumerKnows fails unless the consumer's table, named as its own code
// names it, holds tenant: hook's statement, new to the connection.
func consumerKnows(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, hook string, tenant uuid.UUID) error {
	var n int
	if err := tx.QueryRow(ctx, fmt.Sprintf(sqlConsumerKnows, hook+" "+uuid.New().String()), tenant).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("tenant %s unknown to the consumer", tenant)
	}
	return nil
}

// The consumer's hooks — CheckTenant, CheckScope and a callback — find the
// consumer's own tables by the names its role's search path resolves, as
// the first statement they send: the store's pinned path is given back
// before that statement is prepared, not only before it runs.
func TestConsumerHooksFindTheConsumersTables(t *testing.T) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	if _, err := owner.Exec(ctx, sqlCreateConsumerTable); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropConsumerTable); err != nil {
			t.Errorf("drop the consumer's table: %v", err)
		}
	})
	if _, err := owner.Exec(ctx, sqlAddConsumerTenant, f.mine); err != nil {
		t.Fatal(err)
	}
	for _, d := range pinDBs {
		t.Run(d.name, func(t *testing.T) {
			db := d.of(t, app)
			tenants, err := NewStore(Config{DB: db, Now: f.clock.Now,
				CheckTenant: func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
					return consumerKnows(ctx, tx, "CheckTenant", tenant)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			c := f.child
			c.ID, c.ParentID = uuid.New(), uuid.Nil()
			if err := tenants.Insert(ctx, limes.InsertRequest{Capability: c}); err != nil {
				t.Errorf("an insert whose CheckTenant reads the consumer's table: %v", err)
			}
			scoped, err := NewStore(Config{DB: db, Now: f.clock.Now,
				CheckScope: func(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
					return consumerKnows(ctx, tx, "CheckScope", tenant)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := scoped.Revoke(ctx, limes.RevokeRequest{CapabilityID: c.ID}); err != nil {
				t.Errorf("a revoke whose CheckScope reads the consumer's table: %v", err)
			}
			usage, err := NewUsageStore(Config{DB: db, Now: f.clock.Now})
			if err != nil {
				t.Fatal(err)
			}
			onCharged := func(ctx context.Context, _ meter.Charged) error {
				tx, _ := TxFrom(ctx)
				return consumerKnows(ctx, tx, "onCharged", f.mine)
			}
			if _, err := usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, onCharged); err != nil {
				t.Errorf("a charge whose callback reads the consumer's table: %v", err)
			}
		})
	}
}
