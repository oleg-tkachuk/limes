package migrate

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// sqlLoseVersion empties the version table, as a crash does to an unlogged
// one.
const sqlLoseVersion = "DELETE FROM ONLY " + versionTable

// sqlVersionRows is how many rows the version table holds.
const sqlVersionRows = "SELECT pg_catalog.count(*) FROM ONLY " + versionTable

// wantVersionLost fails t unless err is the refusal of a lost version.
func wantVersionLost(t *testing.T, what string, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != pgschema.SQLStateVersionLost {
		t.Errorf("%s = %v, want SQLSTATE %s", what, err, pgschema.SQLStateVersionLost)
	}
}

// An empty version table beside a built store is a lost version: Run, a
// tool's Setup and a step's version record each refuse it, and none writes
// a version that would have the steps already applied run again.
func TestALostVersionIsRefusedNotRebuilt(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, sqlLoseVersion); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); !errors.Is(err, errVersionLost) {
		t.Errorf("Run = %v, want errVersionLost", err)
	}
	_, err := conn.Exec(ctx, ddl.Setup())
	wantVersionLost(t, "Setup", err)
	steps, err := ddl.Steps()
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, steps[len(steps)-1].SQL())
	wantVersionLost(t, "the last step", err)
	var rows int
	if err := conn.QueryRow(ctx, sqlVersionRows).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("version rows = %d, %v; want none written", rows, err)
	}
}
