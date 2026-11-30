package pgstore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// pinSchema holds operators and functions named as the catalog's, each
// failing, so that a store statement that resolves one fails its call.
const pinSchema = "limes_pin_lookalike"

// sqlCreatePinLookalike creates pinSchema: look-alikes of an operator the
// store's statements and policies compare with, of now(), and of
// unnest(uuid[]), an overload more exact than pg_catalog's
// unnest(anyarray), which wins from anywhere on a path; and of
// pg_has_role, answering that no role is a member of any, which would pass
// a superuser through CheckSchema.
const sqlCreatePinLookalike = `
CREATE SCHEMA ` + pinSchema + `;
CREATE FUNCTION ` + pinSchema + `.eq_uuid(uuid, uuid) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = (uuid, uuid)'; END $$;
CREATE OPERATOR ` + pinSchema + `.= (LEFTARG = uuid, RIGHTARG = uuid, FUNCTION = ` + pinSchema + `.eq_uuid);
CREATE FUNCTION ` + pinSchema + `.eq_text(text, text) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = (text, text)'; END $$;
CREATE OPERATOR ` + pinSchema + `.= (LEFTARG = text, RIGHTARG = text, FUNCTION = ` + pinSchema + `.eq_text);
CREATE FUNCTION ` + pinSchema + `.now() RETURNS timestamptz
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike now()'; END $$;
CREATE FUNCTION ` + pinSchema + `.unnest(uuid[]) RETURNS SETOF uuid
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike unnest(uuid[])'; END $$;
CREATE FUNCTION ` + pinSchema + `.pg_has_role(name, oid, text) RETURNS boolean
  LANGUAGE sql AS 'SELECT false';
GRANT USAGE ON SCHEMA ` + pinSchema + ` TO ` + appUser

// sqlDropPinLookalike drops pinSchema and what it holds.
const sqlDropPinLookalike = `DROP SCHEMA IF EXISTS ` + pinSchema + ` CASCADE`

// The search paths a deployment may give the store's role: pinSchema
// before pg_catalog, where every look-alike answers for the catalog's, and
// after it, where only the more exact overload does.
var pinPaths = map[string]string{
	"look-alikes before pg_catalog": pinSchema + ", pg_catalog, public",
	"look-alikes after pg_catalog":  "pg_catalog, " + pinSchema + ", public",
}

// pinDB is one way a consumer hands the store its database.
type pinDB struct {
	name string
	of   func(t *testing.T, pool *pgxpool.Pool) DB
}

// pinDBs are the ways a store reaches its transactions: lent from a pool,
// on one connection, lent by a DB of one's own, and begun by one.
var pinDBs = []pinDB{
	{"a pool", func(_ *testing.T, pool *pgxpool.Pool) DB { return pool }},
	{"a conn", func(t *testing.T, pool *pgxpool.Pool) DB {
		pc, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conn := pc.Hijack()
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		return conn
	}},
	{"a lender", func(_ *testing.T, pool *pgxpool.Pool) DB { return lender{pool} }},
	{"a separate transaction", func(_ *testing.T, pool *pgxpool.Pool) DB { return beginOnly{pool} }},
}

// sqlSearchPath reads the session's search path, qualified so that no
// look-alike answers for it.
const sqlSearchPath = `SELECT pg_catalog.current_setting('search_path')`

// No operator or function a role creates in a schema anywhere on the
// store's search path stands in for the catalog's in the store's own
// statements: a charge with a callback, a bump, a scoped read and an insert
// run as they do on a clean path. The callback and CheckTenant, the
// consumer's own code, run under the path the consumer gave.
func TestNoLookalikeOnTheSearchPathStandsInForTheCatalog(t *testing.T) {
	for pathName, path := range pinPaths {
		for _, d := range pinDBs {
			for _, warm := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/warm %v", pathName, d.name, warm), func(t *testing.T) {
					checkNoLookalikeStandsIn(t, path, d, warm)
				})
			}
		}
	}
}

// checkNoLookalikeStandsIn runs the store's calls on d over a pool whose
// sessions have path, the look-alikes created before the store's first
// call or, warm, after a call prepared its statements.
func checkNoLookalikeStandsIn(t *testing.T, path string, d pinDB, warm bool) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	cfg := app.Config()
	cfg.ConnConfig.RuntimeParams[searchPathParam] = path
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	db := d.of(t, pool)
	if warm {
		warmed, err := NewUsageStore(Config{DB: db, Now: f.clock.Now})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := warmed.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.parent.ID, f.mine), Amount: 1}, func(context.Context, meter.Charged) error { return nil }); err != nil {
			t.Fatalf("a charge before the look-alikes: %v", err)
		}
	}
	if _, err := owner.Exec(ctx, sqlCreatePinLookalike); err != nil {
		t.Fatalf("create the look-alikes: %v", err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropPinLookalike); err != nil {
			t.Errorf("drop the look-alikes: %v", err)
		}
	})
	consumerPath := func(ctx context.Context, tx interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, hook string) error {
		var got string
		if err := tx.QueryRow(ctx, sqlSearchPath).Scan(&got); err != nil {
			return err
		}
		if got != path {
			t.Errorf("%s ran under search path %q, want the consumer's %q", hook, got, path)
		}
		return nil
	}
	usage, err := NewUsageStore(Config{DB: db, Now: f.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	subject := meterSubject(f.child.ID, f.mine)
	onCharged := func(ctx context.Context, _ meter.Charged) error {
		tx, _ := TxFrom(ctx)
		return consumerPath(ctx, tx, "onCharged")
	}
	if _, err := usage.Charge(ctx, meter.ChargeRequest{Subject: subject, Amount: 1}, onCharged); err != nil {
		t.Errorf("a charge with a callback: %v", err)
	}
	if _, err := usage.Bump(ctx, meter.BumpRequest{Subject: subject}, nil); err != nil {
		t.Errorf("a bump: %v", err)
	}
	if _, err := usage.GetUsage(ctx, f.child.ID); err != nil {
		t.Errorf("a scoped read: %v", err)
	}
	records, err := NewStore(Config{DB: db, Now: f.clock.Now, CheckTenant: func(ctx context.Context, tx pgx.Tx, _ uuid.UUID) error {
		return consumerPath(ctx, tx, "CheckTenant")
	}})
	if err != nil {
		t.Fatal(err)
	}
	c := f.child
	c.ID, c.ParentID = uuid.New(), uuid.Nil()
	if err := records.Insert(ctx, limes.InsertRequest{Capability: c}); err != nil {
		t.Errorf("an insert with CheckTenant: %v", err)
	}
	if _, err := records.GetRecord(ctx, c.ID); err != nil {
		t.Errorf("a record read: %v", err)
	}
}

// lookalikePool is a pool as base's role whose sessions have path, the
// look-alikes created, and both gone when t ends.
func lookalikePool(t *testing.T, base *pgxpool.Pool, path string) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	if _, err := owner.Exec(ctx, sqlCreatePinLookalike); err != nil {
		t.Fatalf("create the look-alikes: %v", err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropPinLookalike); err != nil {
			t.Errorf("drop the look-alikes: %v", err)
		}
	})
	cfg := base.Config()
	cfg.ConnConfig.RuntimeParams[searchPathParam] = path
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// The replay cache's transactions resolve no look-alike either: a proof id
// is recorded, and seen again, on a path with the look-alikes first.
func TestTheReplayCacheResolvesNoLookalike(t *testing.T) {
	fresh(t)
	clock := newFakeClock()
	pool := lookalikePool(t, app, pinPaths["look-alikes before pg_catalog"])
	cache := replayCache(t, pool, clock, nil)
	e := replayEntry(clock, "holder", "jti")
	if seen, err := cache.Seen(t.Context(), e); err != nil || seen {
		t.Errorf("a new proof id on a look-alike path: seen %v, %v; want recorded", seen, err)
	}
	if seen, err := cache.Seen(t.Context(), e); err != nil || !seen {
		t.Errorf("the proof id again: seen %v, %v; want seen", seen, err)
	}
	if _, err := cache.PurgeExpired(t.Context()); err != nil {
		t.Errorf("a purge on a look-alike path: %v", err)
	}
}

// CheckSchema reads a role's memberships from the catalog's own functions:
// a superuser is refused on a path whose look-alike pg_has_role says it is
// a member of nothing.
func TestCheckSchemaResolvesNoLookalike(t *testing.T) {
	pool := lookalikePool(t, owner, pinPaths["look-alikes before pg_catalog"])
	if err := CheckSchema(t.Context(), pool); !errors.Is(err, ErrRuntimeRole) {
		t.Errorf("CheckSchema as a superuser on a look-alike path: err = %v, want ErrRuntimeRole", err)
	}
}
