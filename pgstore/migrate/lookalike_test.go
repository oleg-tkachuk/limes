package migrate

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// lookalikeSchema holds functions, operators and a type named as the
// catalog's that a migration, the version record or Run itself calls, each
// failing when it runs, so that a statement that resolves one fails the run.
const lookalikeSchema = "migrate_lookalike"

// lookalikePath is a search path with lookalikeSchema before pg_catalog.
const lookalikePath = lookalikeSchema + ", pg_catalog, public"

// sqlCreateLookalike creates lookalikeSchema in the connection's database:
// look-alikes of what Run and the steps name — set_config, current_setting,
// pg_get_userbyid, the comparison of names, texts, oids and "char"s (the
// version guard's and the fast path's catalog reads), the advisory lock and
// its release in the catalog's signature and in an overload a parameter of
// unknown type prefers, the bigint-against-integer comparison the
// migrations' CHECK constraints use, the version column's type, and a
// composite record whose fields refuse every value assigned to them, as
// a PL/pgSQL variable declared as an unqualified record becomes.
const sqlCreateLookalike = `
CREATE SCHEMA ` + lookalikeSchema + `;
CREATE FUNCTION ` + lookalikeSchema + `.set_config(text, text, boolean) RETURNS text
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike set_config'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.current_setting(text, boolean) RETURNS text
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike current_setting'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.pg_get_userbyid(oid) RETURNS name
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike pg_get_userbyid'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.eq_text(text, text) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = (text, text)'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.= (LEFTARG = text, RIGHTARG = text, FUNCTION = ` + lookalikeSchema + `.eq_text);
CREATE FUNCTION ` + lookalikeSchema + `.eq_name(name, name) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = (name, name)'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.= (LEFTARG = name, RIGHTARG = name, FUNCTION = ` + lookalikeSchema + `.eq_name);
CREATE FUNCTION ` + lookalikeSchema + `.ge_bigint_int(bigint, integer) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike >= (bigint, integer)'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.>= (LEFTARG = bigint, RIGHTARG = integer, FUNCTION = ` + lookalikeSchema + `.ge_bigint_int);
CREATE FUNCTION ` + lookalikeSchema + `.pg_advisory_lock(bigint) RETURNS void
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike pg_advisory_lock(bigint)'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.pg_advisory_unlock(bigint) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike pg_advisory_unlock(bigint)'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.pg_advisory_unlock(text) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike pg_advisory_unlock(text)'; END $$;
CREATE FUNCTION ` + lookalikeSchema + `.eq_oid(oid, oid) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = (oid, oid)'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.= (LEFTARG = oid, RIGHTARG = oid, FUNCTION = ` + lookalikeSchema + `.eq_oid);
CREATE FUNCTION ` + lookalikeSchema + `.ne_oid(oid, oid) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike <> (oid, oid)'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.<> (LEFTARG = oid, RIGHTARG = oid, FUNCTION = ` + lookalikeSchema + `.ne_oid);
CREATE FUNCTION ` + lookalikeSchema + `.eq_char("char", "char") RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike = ("char", "char")'; END $$;
CREATE OPERATOR ` + lookalikeSchema + `.= (LEFTARG = "char", RIGHTARG = "char", FUNCTION = ` + lookalikeSchema + `.eq_char);
CREATE FUNCTION ` + lookalikeSchema + `.refuse_int4(pg_catalog.int4) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike int4'; END $$;
CREATE DOMAIN ` + lookalikeSchema + `.int4 AS pg_catalog.int4 CHECK (` + lookalikeSchema + `.refuse_int4(VALUE));
CREATE FUNCTION ` + lookalikeSchema + `.refuse_oid(pg_catalog.oid) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike record'; END $$;
CREATE DOMAIN ` + lookalikeSchema + `.refused_oid AS pg_catalog.oid CHECK (` + lookalikeSchema + `.refuse_oid(VALUE));
CREATE TYPE ` + lookalikeSchema + `.record AS (grantee ` + lookalikeSchema + `.refused_oid, privilege_type pg_catalog.text);`

// sqlDropLookalikeAlone drops each look-alike on its own, refusing when an
// object of the store depends on it: a constraint bound to the look-alike
// comparison, or a column of the look-alike type.
var sqlDropLookalikeAlone = []string{
	`DROP OPERATOR ` + lookalikeSchema + `.= (oid, oid) RESTRICT`,
	`DROP OPERATOR ` + lookalikeSchema + `.<> (oid, oid) RESTRICT`,
	`DROP OPERATOR ` + lookalikeSchema + `.= ("char", "char") RESTRICT`,
	`DROP OPERATOR ` + lookalikeSchema + `.>= (bigint, integer) RESTRICT`,
	`DROP OPERATOR ` + lookalikeSchema + `.= (text, text) RESTRICT`,
	`DROP OPERATOR ` + lookalikeSchema + `.= (name, name) RESTRICT`,
	`DROP DOMAIN ` + lookalikeSchema + `.int4 RESTRICT`,
}

// sqlSearchPath reads the session's search path, named in full.
const sqlSearchPath = `SELECT pg_catalog.current_setting('search_path')`

// sqlSetDatabasePath makes lookalikePath the database's own default, the
// value every new session of it starts with and RESET ALL returns to.
const sqlSetDatabasePath = `ALTER DATABASE ` + freshDatabase + ` SET search_path TO ` + lookalikePath

// lookalikeDatabase is a fresh database holding the look-alikes, with
// lookalikePath its default search path, and a new connection to it as its
// owner, which starts on that path.
func lookalikeDatabase(t *testing.T) *pgx.Conn {
	t.Helper()
	ctx := t.Context()
	setup := freshConn(t)
	for _, stmt := range []string{sqlCreateLookalike, sqlSetDatabasePath} {
		if _, err := setup.Exec(ctx, stmt); err != nil {
			t.Fatalf("set up the look-alikes: %v", err)
		}
	}
	cfg, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = freshDatabase
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	var path string
	if err := conn.QueryRow(ctx, sqlSearchPath).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != lookalikePath {
		t.Fatalf("a new session's search path = %q, want the database's %q", path, lookalikePath)
	}
	return conn
}

// checkNothingBoundToLookalikes fails t when an object of the store depends
// on a look-alike, which dropping it alone then refuses.
func checkNothingBoundToLookalikes(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	for _, stmt := range sqlDropLookalikeAlone {
		if _, err := conn.Exec(t.Context(), stmt); err != nil {
			t.Errorf("a store object depends on a look-alike: %s: %v", stmt, err)
		}
	}
}

// Run resolves the catalog's names whatever path the owner's database
// gives its sessions, through every migration and the lock around them:
// on a fresh install none of the look-alikes runs or is bound into the
// schema, and the session's own path is back after.
func TestMigrateResolvesNoLookalike(t *testing.T) {
	conn := lookalikeDatabase(t)
	ctx := t.Context()
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatalf("Migrate on a look-alike path: %v", err)
	}
	var path string
	if err := conn.QueryRow(ctx, sqlSearchPath).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != lookalikePath {
		t.Errorf("the session's search path after Migrate = %q, want %q back", path, lookalikePath)
	}
	checkNothingBoundToLookalikes(t, conn)
}

// Run taking over a schema a tool built part of resolves no look-alike
// either, through the migrations it applies after the tool's.
func TestMigrateUpgradeResolvesNoLookalike(t *testing.T) {
	conn := lookalikeDatabase(t)
	ctx := t.Context()
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, Setup()); err != nil {
		t.Fatalf("Setup on a look-alike path: %v", err)
	}
	applySteps(t, conn, steps[:halfway])
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatalf("Migrate after %d steps on a look-alike path: %v", halfway, err)
	}
	checkNothingBoundToLookalikes(t, conn)
}

// A tool that applies Setup and the steps on a session with look-alikes
// before pg_catalog builds the schema as Run does: each step pins its own
// transaction's path, and Setup names the catalog's in full, its version
// column's type among them.
func TestStepsResolveNoLookalike(t *testing.T) {
	conn := lookalikeDatabase(t)
	ctx := t.Context()
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, Setup()); err != nil {
		t.Fatalf("Setup on a look-alike path: %v", err)
	}
	applySteps(t, conn, steps)
	checkNothingBoundToLookalikes(t, conn)
}

// sqlBindVersionToLookalike gives the version column the look-alike int4,
// as Setup did before it named the catalog's type on such a path, while the
// look-alike's check still passes; sqlLookalikeInt4Refuses then makes every
// value written to it fail.
const (
	sqlBindVersionToLookalike = `
CREATE OR REPLACE FUNCTION ` + lookalikeSchema + `.refuse_int4(pg_catalog.int4) RETURNS boolean
  LANGUAGE sql AS 'SELECT true';
ALTER TABLE ` + versionTable + ` ALTER COLUMN version TYPE ` + lookalikeSchema + `.int4`
	sqlLookalikeInt4Refuses = `
CREATE OR REPLACE FUNCTION ` + lookalikeSchema + `.refuse_int4(pg_catalog.int4) RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike int4'; END $$`
)

// A version column a look-alike int4 was bound to before this release
// runs no check of it on the way up: each step rebinds the column to the
// catalog's type before it writes the version, through Run and through a
// tool alike, from a schema that has steps left before the one that once
// alone did.
func TestAVersionColumnBoundToALookalikeRunsNoCheckOnTheWayUp(t *testing.T) {
	for name, upgrade := range map[string]func(*testing.T, *pgx.Conn, []Step) error{
		"Run": func(t *testing.T, conn *pgx.Conn, _ []Step) error { return Run(t.Context(), conn, Options{}) },
		"a tool": func(t *testing.T, conn *pgx.Conn, rest []Step) error {
			applySteps(t, conn, rest)
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			conn := lookalikeDatabase(t)
			ctx := t.Context()
			steps, err := Steps()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, Setup()); err != nil {
				t.Fatal(err)
			}
			applySteps(t, conn, steps[:halfway])
			for _, stmt := range []string{sqlBindVersionToLookalike, sqlLookalikeInt4Refuses} {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("bind the version column to the look-alike: %v", err)
				}
			}
			if err := upgrade(t, conn, steps[halfway:]); err != nil {
				t.Fatalf("upgrade past a version column bound to a look-alike: %v", err)
			}
			checkNothingBoundToLookalikes(t, conn)
		})
	}
}

// sqlMigratorGrantsUpdate is a default privilege of the migrating role
// that gives every table it creates a privilege other than SELECT, which
// Setup then takes back from the version table one grant at a time.
const sqlMigratorGrantsUpdate = `ALTER DEFAULT PRIVILEGES GRANT UPDATE ON TABLES TO PUBLIC`

// sqlCatalogPath puts the session back on a path without the look-alikes,
// for the test's own reads after the statement under test.
const sqlCatalogPath = `SET search_path TO pg_catalog, public`

// Setup taking back what the migrator's default privileges put on the
// version table it has just made resolves no look-alike record on a path
// that puts one before pg_catalog: the grants it walks are read into the
// catalog's record, not into a composite whose fields run code.
func TestSetupTakesBackDefaultGrantsWithNoLookalikeRecord(t *testing.T) {
	conn := lookalikeDatabase(t)
	ctx := t.Context()
	if _, err := conn.Exec(ctx, sqlMigratorGrantsUpdate); err != nil {
		t.Fatalf("%s: %v", sqlMigratorGrantsUpdate, err)
	}
	if _, err := conn.Exec(ctx, Setup()); err != nil {
		t.Fatalf("Setup on a look-alike path under the migrator's default privileges: %v", err)
	}
	if _, err := conn.Exec(ctx, sqlCatalogPath); err != nil {
		t.Fatal(err)
	}
	var writes int
	if err := conn.QueryRow(ctx, sqlForeignWrites).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 0 {
		t.Errorf("other roles hold %d privileges other than SELECT on %s", writes, versionTable)
	}
}
