package migrate

import (
	"testing"
)

// lookalikeSchema holds functions and operators named as the catalog's that
// a migration, tern or Run itself calls, each failing, so that a statement
// that resolves one fails the run.
const lookalikeSchema = "migrate_lookalike"

// lookalikePath is a session search path with lookalikeSchema before
// pg_catalog.
const lookalikePath = lookalikeSchema + ", pg_catalog, public"

// sqlCreateLookalike creates lookalikeSchema in the connection's database.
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
CREATE OPERATOR ` + lookalikeSchema + `.= (LEFTARG = name, RIGHTARG = name, FUNCTION = ` + lookalikeSchema + `.eq_name);`

// sqlSearchPath reads the session's search path, named in full.
const sqlSearchPath = `SELECT pg_catalog.current_setting('search_path')`

// Run resolves the catalog's names whatever path the owner's session has:
// it migrates under a path with look-alikes before pg_catalog, none of them
// runs, and the session's own path is back after.
func TestMigrateResolvesNoLookalike(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	if _, err := conn.Exec(ctx, sqlCreateLookalike); err != nil {
		t.Fatalf("create the look-alikes: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET search_path TO "+lookalikePath); err != nil {
		t.Fatal(err)
	}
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
}

// A tool that applies Setup and the steps on a session with look-alikes
// before pg_catalog builds the schema as Run does: each step pins its own
// transaction's path, and Setup names the catalog's in full.
func TestStepsResolveNoLookalike(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	if _, err := conn.Exec(ctx, sqlCreateLookalike); err != nil {
		t.Fatalf("create the look-alikes: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET search_path TO "+lookalikePath); err != nil {
		t.Fatal(err)
	}
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, Setup()); err != nil {
		t.Fatalf("Setup on a look-alike path: %v", err)
	}
	applySteps(t, conn, steps)
}
