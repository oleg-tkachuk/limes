package migrate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The lock a holder takes and gives back in place of another run.
const (
	sqlHoldLock    = `SELECT pg_advisory_lock($1)`
	sqlReleaseLock = `SELECT pg_advisory_unlock($1)`
)

// sqlAtTheLock is whether the backend $1 has gone for the migration lock,
// waiting on it or asking for it between waits.
const sqlAtTheLock = `SELECT count(*) > 0 FROM pg_stat_activity WHERE pid = $1 AND query LIKE '%advisory_lock%'`

// sqlSchemaThere is whether the store's schema exists.
const sqlSchemaThere = `SELECT to_regnamespace($1) IS NOT NULL`

// The probe table a concurrent index build runs on, beside a waiting run.
const (
	sqlCreateBuildProbe = `CREATE TABLE public.build_probe (x int)`
	sqlBuildProbeIndex  = `CREATE INDEX CONCURRENTLY build_probe_x ON public.build_probe (x)`
)

// Bounds on a check that waits for a run to reach the lock, how often it
// looks, and on the index build beside it.
const (
	reachLockTimeout = 30 * time.Second
	reachLockPoll    = 20 * time.Millisecond
	buildTimeout     = 30 * time.Second
	// waitBudget is how long a run is let wait for a lock it never gets.
	waitBudget = 300 * time.Millisecond
)

// lockHolder is a second connection to conn's database, holding the
// migration lock as another run would, and gives it back when the test
// ends if it still has it.
func lockHolder(t *testing.T, conn *pgx.Conn) *pgx.Conn {
	t.Helper()
	holder, err := pgx.ConnectConfig(t.Context(), conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	if _, err := holder.Exec(t.Context(), sqlHoldLock, migrationLock); err != nil {
		t.Fatal(err)
	}
	return holder
}

// runBehind starts Run on conn, which waits on holder's lock, and returns
// once it has reached the lock, with where its error will arrive.
func runBehind(t *testing.T, conn, holder *pgx.Conn) <-chan error {
	t.Helper()
	pid := conn.PgConn().PID()
	errc := make(chan error, 1)
	go func() { errc <- Run(t.Context(), conn, Options{}) }()
	deadline := time.Now().Add(reachLockTimeout)
	for {
		var at bool
		if err := holder.QueryRow(t.Context(), sqlAtTheLock, pid).Scan(&at); err != nil {
			t.Fatal(err)
		}
		if at {
			return errc
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not reach the migration lock")
		}
		time.Sleep(reachLockPoll)
	}
}

// release gives holder's lock back and waits for the run behind it.
func release(t *testing.T, holder *pgx.Conn, errc <-chan error) {
	t.Helper()
	if _, err := holder.Exec(t.Context(), sqlReleaseLock, migrationLock); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Errorf("Run behind the lock: %v", err)
	}
}

// Run creates nothing before it holds the migration lock: two runs on a
// database with no schema yet would both create it, and one fail.
func TestRunCreatesNothingBeforeItHoldsTheLock(t *testing.T) {
	conn := freshConn(t)
	holder := lockHolder(t, conn)
	errc := runBehind(t, conn, holder)
	var there bool
	if err := holder.QueryRow(t.Context(), sqlSchemaThere, schema).Scan(&there); err != nil {
		t.Fatal(err)
	}
	if there {
		t.Error("Run created the schema before it held the migration lock")
	}
	release(t, holder, errc)
}

// A run waiting for the lock holds no snapshot, so a migration building an
// index concurrently under the lock does not wait on it: the two would
// otherwise deadlock, and one of them fail.
func TestARunWaitingForTheLockHoldsNoConcurrentBuildBack(t *testing.T) {
	conn := freshConn(t)
	holder := lockHolder(t, conn)
	if _, err := holder.Exec(t.Context(), sqlCreateBuildProbe); err != nil {
		t.Fatal(err)
	}
	errc := runBehind(t, conn, holder)
	ctx, cancel := context.WithTimeout(t.Context(), buildTimeout)
	defer cancel()
	if _, err := holder.Exec(ctx, sqlBuildProbeIndex); err != nil {
		t.Errorf("a concurrent build beside a run waiting for the lock: %v", err)
	}
	release(t, holder, errc)
}

// A run that never gets the lock stops when its context ends, with the
// context's error, and creates nothing.
func TestARunWaitingForTheLockStopsWithItsContext(t *testing.T) {
	conn := freshConn(t)
	holder := lockHolder(t, conn)
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	if err := Run(ctx, conn, Options{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run behind a lock held past its deadline: err = %v, want context.DeadlineExceeded", err)
	}
	var there bool
	if err := holder.QueryRow(t.Context(), sqlSchemaThere, schema).Scan(&there); err != nil {
		t.Fatal(err)
	}
	if there {
		t.Error("Run that never held the lock created the schema")
	}
}
