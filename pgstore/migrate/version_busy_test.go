package migrate

import (
	"context"
	"errors"
	"strings"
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

// remedyBufferPin is the wait a holder of the version table's lock that
// only reads it shows, which LM005's remedy names.
const remedyBufferPin = "BufferPin"

// sqlHoldVersionTableWhole is the lock that keeps even a read of the
// version table off: ALTER TABLE's, or an explicit LOCK TABLE.
const sqlHoldVersionTableWhole = "LOCK TABLE ONLY " + versionTable + " IN ACCESS EXCLUSIVE MODE"

// Run's read of the version, before the migration lock and after Setup, is
// bounded as the guard's lock is: a version table another session holds
// against every read is refused once the timeout passes, at the last
// version and a step behind, not waited on until the caller's context ends,
// and the session's lock_timeout is left as it was.
func TestAVersionTableHeldAgainstReadsIsRefusedNotWaitedOn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		behind bool
	}{{name: "at the last version"}, {name: "a step behind", behind: true}} {
		t.Run(tc.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Fatal(err)
			}
			if tc.behind {
				if _, err := conn.Exec(ctx, sqlStepBehind); err != nil {
					t.Fatal(err)
				}
			}
			var before, after string
			if err := conn.QueryRow(ctx, sqlLockTimeout).Scan(&before); err != nil {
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
			if _, err := tx.Exec(ctx, sqlHoldVersionTableWhole); err != nil {
				t.Fatal(err)
			}
			runCtx, cancel := context.WithTimeout(ctx, busyBudget)
			defer cancel()
			err = Run(runCtx, conn, Options{})
			if !errors.Is(err, errVersionBusy) {
				t.Errorf("Run = %v, want errVersionBusy", err)
			} else if !strings.Contains(err.Error(), remedyBufferPin) {
				t.Errorf("Run = %v, want the remedy to name %s", err, remedyBufferPin)
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err := conn.QueryRow(ctx, sqlLockTimeout).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != before {
				t.Errorf("lock_timeout after Run = %q, want the session's %q", after, before)
			}
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Errorf("Run once the lock is let go = %v", err)
			}
		})
	}
}
