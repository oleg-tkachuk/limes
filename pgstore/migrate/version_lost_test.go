package migrate

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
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

// toolHistoryTable is a migration tool's own history table, which a
// consumer's tool may keep in the store's schema.
const toolHistoryTable = schema + ".flyway_schema_history"

// A table in the store's schema that pgstore's own steps did not create, such
// as a migration tool's history table, does not make a fresh install a lost
// version: Run and a tool's Setup each build the store beside it.
func TestAForeignTableIsNoLostVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		install func(*testing.T, *pgx.Conn) error
	}{
		{"Run", func(t *testing.T, conn *pgx.Conn) error { return Run(t.Context(), conn, Options{}) }},
		{"Setup", func(t *testing.T, conn *pgx.Conn) error {
			_, err := conn.Exec(t.Context(), ddl.Setup())
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			for _, stmt := range []string{"CREATE SCHEMA " + schema, "CREATE TABLE " + toolHistoryTable + " (installed_rank int PRIMARY KEY)"} {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			if err := tc.install(t, conn); err != nil {
				t.Errorf("%s beside %s = %v", tc.name, toolHistoryTable, err)
			}
		})
	}
}

// sqlSecondVersion writes a second version row, which only the version
// table's owner can in a store Run accepts.
const sqlSecondVersion = "INSERT INTO " + versionTable + " SELECT max(version) + 1 FROM " + versionTable

// A version table holding more than one version is refused, not read for
// whichever row comes first, at the last version and a step behind.
func TestRunRefusesMoreThanOneVersion(t *testing.T) {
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
			stmts := []string{sqlSecondVersion}
			if tc.behind {
				stmts = append([]string{sqlStepBehind}, stmts...)
			}
			for _, stmt := range stmts {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			if err := Run(ctx, conn, Options{}); !errors.Is(err, errVersionRows) {
				t.Errorf("Run = %v, want errVersionRows", err)
			}
		})
	}
}
