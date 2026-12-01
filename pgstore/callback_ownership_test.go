package pgstore

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleg-tkachuk/limes/meter"
)

// The SQL a callback ends the call's transaction with, one statement at a
// time, before it leaves a transaction of its own failed.
const (
	sqlCallbackRollback = `ROLLBACK`
	sqlCallbackBegin    = `BEGIN`
	sqlCallbackCommit   = `COMMIT`
	sqlCallbackFail     = `SELECT 1/0`
	sqlCallbackDeadlock = `DO $$ BEGIN RAISE EXCEPTION USING ERRCODE = '40P01'; END $$`
	sqlDeallocateAll    = `DEALLOCATE ALL`
	// sqlCallbackTimeout is a session setting no ROLLBACK undoes, sent
	// between the callback's ROLLBACK and BEGIN, and callbackTimeout what it
	// reads as.
	sqlCallbackTimeout = `SET statement_timeout = '1234ms'`
	callbackTimeout    = "1234ms"
	sqlStatementTimout = `SELECT current_setting('statement_timeout')`
)

// execEach runs stmts one by one on the call's transaction and returns the
// first error.
func execEach(ctx context.Context, stmts ...string) error {
	tx, _ := TxFrom(ctx)
	for _, s := range stmts {
		if _, err := tx.Exec(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// A callback that rolls the call's transaction back and leaves one of its
// own failed has ended the call's transaction, whatever it returns: the
// call is refused with ErrChargeTransaction and meter.ErrOutcomeUnknown and
// never run again, a deadlock in its own transaction among the errors. A
// statement that fails in the call's own transaction is the callback's
// failure alone.
func TestACallbackRollingBackAndFailingIsOutcomeUnknown(t *testing.T) {
	cases := []struct {
		name    string
		stmts   []string
		ended   bool
		returns bool // the callback returns the error it met
	}{
		{"ROLLBACK, BEGIN, a failure, its error", []string{sqlCallbackRollback, sqlCallbackBegin, sqlCallbackFail}, true, true},
		{"ROLLBACK, BEGIN, a failure, nil", []string{sqlCallbackRollback, sqlCallbackBegin, sqlCallbackFail}, true, false},
		{"ROLLBACK, BEGIN, a deadlock, its error", []string{sqlCallbackRollback, sqlCallbackBegin, sqlCallbackDeadlock}, true, true},
		{"a failure in the call's transaction, its error", []string{sqlCallbackFail}, false, true},
		{"a failure in the call's transaction, nil", []string{sqlCallbackFail}, false, false},
	}
	for _, d := range cancelDBs {
		for _, tc := range cases {
			for _, c := range callbackCalls {
				t.Run(d.name+"/"+tc.name+"/"+c.name, func(t *testing.T) {
					f := fixtureOn(t, newTenantFixture(t), d.of(t, app))
					ctx := WithTenant(t.Context(), f.mine)
					runs := 0
					err := c.run(t, f, ctx, func(ctx context.Context) error {
						runs++
						err := execEach(ctx, tc.stmts...)
						if tc.returns {
							return err
						}
						return nil
					})
					unknown := errors.Is(err, meter.ErrOutcomeUnknown) && errors.Is(err, ErrChargeTransaction)
					if err == nil || unknown != tc.ended {
						t.Errorf("err = %v, want refused, the outcome unknown %v", err, tc.ended)
					}
					if runs != 1 {
						t.Errorf("the callback ran %d times, want once", runs)
					}
				})
			}
		}
	}
}

// A callback that rolls the call's transaction back, sets the session, and
// leaves a transaction of its own failed has its lent connection closed,
// not given back with what it set.
func TestACallbackRollingBackAndFailingLeavesNothingOnThePool(t *testing.T) {
	for _, c := range callbackCalls {
		t.Run(c.name, func(t *testing.T) {
			app.Reset()
			f := newTenantFixture(t)
			ctx := WithTenant(t.Context(), f.mine)
			_ = c.run(t, f, ctx, func(ctx context.Context) error {
				return execEach(ctx, sqlCallbackRollback, sqlCallbackTimeout, sqlCallbackBegin, sqlCallbackFail)
			})
			checkPoolSetting(t, sqlStatementTimout, callbackTimeout)
		})
	}
}

// checkPoolSetting holds every connection of the store's pool at once and
// fails t when one reads leftover from sql.
func checkPoolSetting(t *testing.T, sql, leftover string) {
	t.Helper()
	var conns []*pgxpool.Conn
	defer func() {
		for _, c := range conns {
			c.Release()
		}
	}()
	for range appPoolConns {
		c, err := app.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var got string
		if err := c.QueryRow(t.Context(), sql).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == leftover {
			t.Errorf("a pooled connection still reads %q from %s", got, sql)
		}
	}
}

// spentBy is what the child of f has spent, read outside the stores under
// test; zero when nothing was counted.
func spentBy(t *testing.T, f tenantFixture) int64 {
	t.Helper()
	u, err := mustUsage(t).GetUsage(WithTenant(context.Background(), f.mine), f.child.ID)
	if err != nil {
		return 0
	}
	return int64(u.SpentAmount)
}

// mustUsage is a usage store over the app pool.
func mustUsage(t *testing.T) *UsageStore {
	t.Helper()
	s, err := NewUsageStore(Config{DB: app})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// chargeWith charges the child of f with cb as its onCharged.
func chargeWith(ctx context.Context, f tenantFixture, cb func(context.Context) error) error {
	_, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1},
		func(ctx context.Context, _ meter.Charged) error { return cb(ctx) })
	return err
}

// checkCommittedUnknown fails t unless a charge that committed (spent
// moved) was answered meter.ErrOutcomeUnknown, and one that did not was
// not answered nil.
func checkCommittedUnknown(t *testing.T, err error, before, after int64) {
	t.Helper()
	committed := after != before
	if committed && !errors.Is(err, meter.ErrOutcomeUnknown) {
		t.Errorf("a charge the callback committed was answered %v, want meter.ErrOutcomeUnknown", err)
	}
	if !committed && err == nil {
		t.Errorf("a charge that committed nothing was answered nil")
	}
}

// A callback that commits the call's transaction, begins another and leaves
// it failed returns nil: on a DB whose transactions name no connection the
// call is outcome unknown, not a plain failure; a statement failing in the
// call's own transaction there is a plain failure.
func TestACallbackCommittingThenFailingOnAConnlessDBIsOutcomeUnknown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stmts []string
	}{
		{"COMMIT, BEGIN, a failure", []string{sqlCallbackCommit, sqlCallbackBegin, sqlCallbackFail}},
		{"a failure in the call's transaction", []string{sqlCallbackFail}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixtureOn(t, newTenantFixture(t), connlessDB{app})
			ctx := WithTenant(t.Context(), f.mine)
			before := spentBy(t, f)
			err := chargeWith(ctx, f, func(ctx context.Context) error {
				_ = execEach(ctx, tc.stmts...)
				return nil
			})
			after := spentBy(t, f)
			checkCommittedUnknown(t, err, before, after)
			if after == before && errors.Is(err, meter.ErrOutcomeUnknown) {
				t.Errorf("a charge that failed in its own transaction was answered %v, want its failure alone", err)
			}
		})
	}
}

// A callback that commits the call's transaction, begins another and
// deallocates the statements the store checks the call with returns nil:
// the check fails otherwise than by finding another transaction, and the
// call is outcome unknown.
func TestACallbackDeallocatingAfterItsCommitIsOutcomeUnknown(t *testing.T) {
	f := newTenantFixture(t)
	cfg := app.Config().Copy()
	cfg.MaxConns, cfg.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f = fixtureOn(t, f, pool)
	ctx := WithTenant(t.Context(), f.mine)
	if err := chargeWith(ctx, f, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("a charge that prepares the checks: %v", err)
	}
	before := spentBy(t, f)
	err = chargeWith(ctx, f, func(ctx context.Context) error {
		_ = execEach(ctx, sqlCallbackCommit, sqlCallbackBegin, sqlDeallocateAll)
		return nil
	})
	checkCommittedUnknown(t, err, before, spentBy(t, f))
}

// cancellingDB is a DB of one's own whose transactions cancel the caller's
// context once a batch carrying the call's check has been sent.
type cancellingDB struct {
	pool   *pgxpool.Pool
	cancel *atomic.Pointer[context.CancelFunc]
}

func (d cancellingDB) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := d.pool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return cancellingTx{Tx: tx, cancel: d.cancel}, nil
}

func (d cancellingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return d.pool.QueryRow(ctx, sql, args...)
}

type cancellingTx struct {
	pgx.Tx
	cancel *atomic.Pointer[context.CancelFunc]
}

func (t cancellingTx) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	br := t.Tx.SendBatch(ctx, b)
	for _, q := range b.QueuedQueries {
		if q.SQL == sqlChargeStillOpen {
			if c := t.cancel.Load(); c != nil {
				(*c)()
			}
		}
	}
	return br
}

// A callback that commits the call's transaction and begins another,
// whose caller gives up once the check has left, is outcome unknown; one
// that ends nothing is answered as cancelled, its call not counted.
func TestACallerGivingUpAfterTheCheckLeftIsOutcomeUnknown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stmts []string
	}{
		{"COMMIT, BEGIN", []string{sqlCallbackCommit, sqlCallbackBegin}},
		{"nothing", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cancel := &atomic.Pointer[context.CancelFunc]{}
			f := fixtureOn(t, newTenantFixture(t), cancellingDB{pool: app, cancel: cancel})
			ctx, c := context.WithCancel(WithTenant(t.Context(), f.mine))
			defer c()
			cancel.Store(&c)
			before := spentBy(t, f)
			err := chargeWith(ctx, f, func(ctx context.Context) error {
				return execEach(ctx, tc.stmts...)
			})
			checkCommittedUnknown(t, err, before, spentBy(t, f))
		})
	}
}

// sqlDeallocateTheCheck drops the one statement pgx prepared for the
// store's check of the call's transaction (sqlChargeStillOpen), and
// sqlStringsNotConforming turns off the setting the simple protocol needs
// to send arguments, for the rest of the transaction.
const (
	sqlDeallocateTheCheck = `DO $$ DECLARE n text; BEGIN
  SELECT name INTO n FROM pg_catalog.pg_prepared_statements WHERE statement = ` + "'" + sqlChargeStillOpen + "'" + `;
  IF n IS NOT NULL THEN EXECUTE pg_catalog.format('DEALLOCATE %I', n); END IF;
END $$`
	sqlStringsNotConforming = `SET LOCAL standard_conforming_strings = off`
)

// What a callback does to the store's check before it returns a deadlock it
// met on a connection of its own.
var checkBreakers = map[string][]string{
	"deallocating every statement":                   {sqlDeallocateAll},
	"deallocating the check":                         {sqlDeallocateTheCheck},
	"deallocating the check, strings not conforming": {sqlStringsNotConforming, sqlDeallocateTheCheck},
}

// A deadlock a callback meets on a connection of its own, while the call's
// transaction stands, fails the call without running it again, even when
// the callback has dropped the statement the store checks its transaction
// with: on a pool, and on a DB whose transaction names no connection, whose
// status the store cannot read.
func TestAnOutsideDeadlockIsNotRetriedWhenTheCheckFails(t *testing.T) {
	for _, shape := range []string{"a pool", "a transaction naming no connection"} {
		for name, breaker := range checkBreakers {
			t.Run(shape+"/"+name, func(t *testing.T) {
				f := newTenantFixture(t)
				cfg := app.Config().Copy()
				cfg.MaxConns, cfg.MinConns = 1, 0
				pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
				var db DB = pool
				if shape != "a pool" {
					db = connlessDB{pool}
				}
				f = fixtureOn(t, f, db)
				ctx := WithTenant(t.Context(), f.mine)
				if err := chargeWith(ctx, f, func(context.Context) error { return nil }); err != nil {
					t.Fatalf("a charge that prepares the checks: %v", err)
				}
				runs := 0
				err = chargeWith(ctx, f, func(ctx context.Context) error {
					runs++
					if err := execEach(ctx, breaker...); err != nil {
						return err
					}
					_, err := app.Exec(ctx, sqlCallbackDeadlock)
					return err
				})
				if !isDeadlock(err) {
					t.Fatalf("err = %v, want the callback's deadlock", err)
				}
				if runs != 1 {
					t.Errorf("the callback ran %d times, want once", runs)
				}
			})
		}
	}
}
