package migrate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// sqlHoldVersionTable is the lock a role with writes on the version table
// holds while it changes a row.
const sqlHoldVersionTable = "LOCK TABLE ONLY " + versionTable + " IN ROW EXCLUSIVE MODE"

// sqlStepBehind takes the version a step back, so Run has a step to apply
// and goes for the version table's lock.
const sqlStepBehind = "UPDATE ONLY " + versionTable + " SET version = version - 1"

// sqlLockTimeout is the session's lock_timeout.
const sqlLockTimeout = "SHOW lock_timeout"

// busyBudget is how long a run held off the version table is let go on:
// well past the guard's own lock timeout, so a run that waits on the lock
// for ever ends on it instead.
const busyBudget = 30 * time.Second

// A version table another session holds a lock on is refused once the
// guard's lock timeout passes, not waited on until the caller's context
// ends; once that session lets go, Run migrates.
func TestAHeldVersionTableIsRefusedNotWaitedOn(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, sqlStepBehind); err != nil {
		t.Fatal(err)
	}
	holder, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, sqlHoldVersionTable); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, busyBudget)
	defer cancel()
	if err := Run(runCtx, conn, Options{}); !errors.Is(err, errVersionBusy) {
		t.Errorf("Run = %v, want errVersionBusy", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Errorf("Run once the lock is let go = %v", err)
	}
}

// The guard's lock timeout bounds its lock alone: the session's own is back
// for the migration that follows it in the same transaction.
func TestTheGuardPutsTheLockTimeoutBack(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	var before, after string
	if err := conn.QueryRow(ctx, sqlLockTimeout).Scan(&before); err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, ddl.Setup()); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, sqlLockTimeout).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("lock_timeout after Setup = %q, want the session's %q", after, before)
	}
}
