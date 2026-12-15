package migrate

import (
	"context"
	"errors"
	"strconv"
	"strings"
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

// squatterApp is the application_name of a session that holds the
// migration lock and never gives it back.
const squatterApp = "limes_lock_squatter"

// A run whose context ends while another session holds the migration lock
// names that session, its backend and its application, so the operator
// can find it: any role that can connect can take the key.
func TestARunLeftWaitingNamesTheLocksHolder(t *testing.T) {
	conn := freshConn(t)
	holder := lockHolder(t, conn)
	if _, err := holder.Exec(t.Context(), "SET application_name TO "+squatterApp); err != nil {
		t.Fatal(err)
	}
	elsewhere, err := pgx.Connect(t.Context(), ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = elsewhere.Close(context.Background()) })
	if _, err := elsewhere.Exec(t.Context(), sqlHoldLock, migrationLock); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	err = Run(ctx, conn, Options{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want its context's end", err)
	}
	for _, want := range []string{pidOf(holder), squatterApp} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %v, want it to name the holder's %s", err, want)
		}
	}
	if other := pidOf(elsewhere); strings.Contains(err.Error(), "pid "+other+" ") {
		t.Errorf("Run = %v, names %s, which holds the key in another database", err, other)
	}
}

// pidOf is conn's backend process ID as the error names it.
func pidOf(conn *pgx.Conn) string { return strconv.FormatUint(uint64(conn.PgConn().PID()), 10) }

// The prepared transaction a test leaves holding the migration lock, with
// no session: its global ID, and the statements that take the lock in it
// and give it back.
const (
	preparedGID         = "limes_lock_prepared"
	sqlHoldLockInXact   = `SELECT pg_advisory_xact_lock($1)`
	sqlPrepareHolder    = `PREPARE TRANSACTION '` + preparedGID + `'`
	sqlRollbackPrepared = `ROLLBACK PREPARED '` + preparedGID + `'`
	sqlMaxPrepared      = `SELECT current_setting('max_prepared_transactions')::int`
)

// A run whose context ends while a prepared transaction holds the
// migration lock names that transaction, which no session shows, and how
// to end it.
func TestARunLeftWaitingNamesAPreparedHolder(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	var maxPrepared int
	if err := conn.QueryRow(ctx, sqlMaxPrepared).Scan(&maxPrepared); err != nil {
		t.Fatal(err)
	}
	if maxPrepared == 0 {
		t.Skip("the server allows no prepared transaction")
	}
	holder, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	for _, stmt := range []string{"BEGIN", sqlHoldLockInXact, sqlPrepareHolder} {
		var args []any
		if stmt == sqlHoldLockInXact {
			args = []any{migrationLock}
		}
		if _, err := holder.Exec(ctx, stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), sqlRollbackPrepared) })
	runCtx, cancel := context.WithTimeout(ctx, waitBudget)
	defer cancel()
	err = Run(runCtx, conn, Options{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want its context's end", err)
	}
	for _, want := range []string{strconv.Quote(preparedGID), "ROLLBACK PREPARED"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %v, want it to name %s", err, want)
		}
	}
}

// sqlShareLockInXact and sqlShareLock take the migration lock in shared
// mode, in a transaction and in a session, which many may hold at once.
const (
	sqlShareLockInXact = `SELECT pg_advisory_xact_lock_shared($1)`
	sqlShareLock       = `SELECT pg_advisory_lock_shared($1)`
)

// sharingConn is another connection to conn's database, as conn's role,
// closed after t.
func sharingConn(t *testing.T, conn *pgx.Conn) *pgx.Conn {
	t.Helper()
	c, err := pgx.ConnectConfig(t.Context(), conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// A run whose context ends while a prepared transaction shares the
// migration lock with as many sessions as an error names still names that
// transaction, which no session shows, and how to end it, and says how many
// holders it leaves out.
func TestARunLeftWaitingNamesAPreparedHolderAmongManySessions(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	var maxPrepared int
	if err := conn.QueryRow(ctx, sqlMaxPrepared).Scan(&maxPrepared); err != nil {
		t.Fatal(err)
	}
	if maxPrepared == 0 {
		t.Skip("the server allows no prepared transaction")
	}
	named, err := strconv.Atoi(lockHoldersNamed)
	if err != nil {
		t.Fatal(err)
	}
	prepared := sharingConn(t, conn)
	for _, stmt := range []string{"BEGIN", sqlShareLockInXact, sqlPrepareHolder} {
		var args []any
		if stmt == sqlShareLockInXact {
			args = []any{migrationLock}
		}
		if _, err := prepared.Exec(ctx, stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), sqlRollbackPrepared) })
	for range named {
		if _, err := sharingConn(t, conn).Exec(ctx, sqlShareLock, migrationLock); err != nil {
			t.Fatal(err)
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, waitBudget)
	defer cancel()
	err = Run(runCtx, conn, Options{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want its context's end", err)
	}
	for _, want := range []string{strconv.Quote(preparedGID), "ROLLBACK PREPARED", ", and 1 more"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %v, want it to name %s", err, want)
		}
	}
}

// controlRole is a role whose name carries a line feed and a terminal
// escape, which a holder's name must not carry into the error as they are.
const (
	controlRole     = "limes\nholder\x1b[31m"
	controlPassword = "limes-control-test"
)

// A run left waiting names a holder whose role carries control characters
// quoted, so the error is one line and moves no terminal's cursor.
func TestARunLeftWaitingQuotesTheHoldersName(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	role := pgx.Identifier{controlRole}.Sanitize()
	t.Cleanup(func() { _, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role) })
	if _, err := owner.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD '"+controlPassword+"'"); err != nil {
		t.Fatal(err)
	}
	cfg := conn.Config().Copy()
	cfg.User, cfg.Password = controlRole, controlPassword
	holder, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	if _, err := holder.Exec(ctx, sqlHoldLock, migrationLock); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, waitBudget)
	defer cancel()
	err = Run(runCtx, conn, Options{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want its context's end", err)
	}
	if msg := err.Error(); strings.ContainsAny(msg, "\n\x1b") || !strings.Contains(msg, strconv.Quote(controlRole)) {
		t.Errorf("Run = %q, want the holder's role quoted as %s", msg, strconv.Quote(controlRole))
	}
}
