package pgstore

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate"
)

// freshDatabase is the database a check that needs no schema starts in.
const freshDatabase = "limes_fresh"

// The schema's version reads back as the package expects once migrated, and
// CheckSchema tells a schema behind or ahead of it, readable as the
// runtime role.
func TestCheckSchema(t *testing.T) {
	ctx := t.Context()
	v, err := ReadSchemaVersion(ctx, app)
	if err != nil {
		t.Fatalf("ReadSchemaVersion as the runtime role: %v", err)
	}
	if v.Applied == 0 || v.Applied != v.Expected {
		t.Errorf("ReadSchemaVersion = %+v, want the migrations this package carries applied", v)
	}
	if err := CheckSchema(ctx, app); err != nil {
		t.Errorf("CheckSchema as the runtime role: %v", err)
	}
	conn := pg.FreshConn(t, freshDatabase)
	// A database Migrate never ran in has no version table, nor even the
	// schema: it is at version 0, which is a mismatch, not an outage.
	if got, err := ReadSchemaVersion(ctx, conn); err != nil || got.Applied != 0 {
		t.Errorf("ReadSchemaVersion before any Migrate = %+v, %v; want version 0", got, err)
	}
	if err := CheckSchema(ctx, conn); !errors.Is(err, ErrSchemaMismatch) {
		t.Errorf("CheckSchema before any Migrate: err = %v, want ErrSchemaMismatch", err)
	}
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	for name, shift := range map[string]int{"behind": -1, "ahead": 1} {
		if _, err := conn.Exec(ctx, `UPDATE `+versionTable+` SET version = $1`, v.Expected+shift); err != nil {
			t.Fatal(err)
		}
		if err := CheckSchema(ctx, conn); !errors.Is(err, ErrSchemaMismatch) {
			t.Errorf("CheckSchema of a schema %s: err = %v, want ErrSchemaMismatch", name, err)
		}
	}
}

// counterSequence is a sequence of the store, which the counters draw from.
const counterSequence = schema + ".counter_seq"

// sqlVersionColumnType gives the version column the type that follows it.
const sqlVersionColumnType = "ALTER TABLE " + versionTable + " ALTER COLUMN version TYPE "

// versionDomain is a domain over int4, a type of the version column that
// the version guard rebinds rather than refuses.
const versionDomain = "public.limes_version_domain"

// CheckSchema reads a version column of a domain over int4, which Run
// rebinds to int4 rather than refuses, as it reads one of int4.
func TestCheckSchemaReadsAVersionColumnOfADomainOverInt4(t *testing.T) {
	ctx := t.Context()
	conn := pg.FreshConn(t, freshDatabase)
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"CREATE DOMAIN " + versionDomain + " AS pg_catalog.int4", sqlVersionColumnType + versionDomain} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if v, err := ReadSchemaVersion(ctx, conn); err != nil || v.Applied != v.Expected {
		t.Errorf("ReadSchemaVersion of a domain over int4 = %+v, %v", v, err)
	}
}

// versionEnum is a version column type other than int4, an enum labelled
// with the version, and versionCast an implicit cast from it to int4 that
// its owner writes, which logs each call in versionCastLog; versionReferrer
// is a table with a foreign key over the version column, of that type.
const (
	versionEnum     = "public.limes_version_enum"
	versionCast     = "public.limes_version_cast"
	versionCastLog  = "public.limes_version_cast_log"
	versionReferrer = "public.limes_version_referrer"
)

// The remedy CheckSchema gives for a version column of a type other than
// int4 takes nothing from that type's owner: with the enum's label renamed to
// a version the store never reached, and a foreign key and a row-level policy
// that would run the owner's cast, replacing the table with
// pgschema.VersionTypeReplace and the store's own version runs none of the
// type's code and leaves the store as migrate.Run accepts it, at that version.
func TestTheVersionTypeRemedyTakesNothingFromTheTypesOwner(t *testing.T) {
	ctx := t.Context()
	conn := pg.FreshConn(t, freshDatabase)
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	version := strconv.Itoa(pgschema.Version)
	for _, stmt := range []string{
		"CREATE TYPE " + versionEnum + " AS ENUM ('" + version + "')",
		sqlVersionColumnType + versionEnum + " USING version::pg_catalog.text::" + versionEnum,
		"CREATE TABLE " + versionReferrer + " (v " + versionEnum + " REFERENCES " + versionTable + ")",
		"INSERT INTO " + versionReferrer + " VALUES ('" + version + "')",
		"CREATE TABLE " + versionCastLog + " (called pg_catalog.text)",
		"CREATE FUNCTION " + versionCast + "(v " + versionEnum + ") RETURNS pg_catalog.int4 LANGUAGE sql AS $$ " +
			"INSERT INTO " + versionCastLog + " VALUES (current_user); SELECT v::pg_catalog.text::pg_catalog.int4 $$",
		"CREATE CAST (" + versionEnum + " AS pg_catalog.int4) WITH FUNCTION " + versionCast + "(" + versionEnum + ") AS IMPLICIT",
		"CREATE POLICY limes_version_policy ON " + versionTable + " USING (" + versionCast + "(version) IS NOT NULL)",
		"ALTER TABLE " + versionTable + " ENABLE ROW LEVEL SECURITY",
		"ALTER TABLE " + versionTable + " FORCE ROW LEVEL SECURITY",
		"ALTER TYPE " + versionEnum + " RENAME VALUE '" + version + "' TO '" + strconv.Itoa(pgschema.Version+1) + "'",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_, err := ReadSchemaVersion(ctx, conn)
	if !errors.Is(err, ErrSchemaRefused) || !strings.Contains(err.Error(), pgschema.VersionTypeReplace) {
		t.Fatalf("ReadSchemaVersion of an enum version column = %v, want ErrSchemaRefused naming %q", err, pgschema.VersionTypeReplace)
	}
	// One simple-protocol string is one transaction.
	if _, err := conn.Exec(ctx, pgschema.VersionTypeReplace+"("+version+")"); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Errorf("Run after the remedy = %v", err)
	}
	var calls int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+versionCastLog).Scan(&calls); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Errorf("the remedy called %s %d times", versionCast, calls)
	}
	if v, err := ReadSchemaVersion(ctx, conn); err != nil || v.Applied != v.Expected {
		t.Errorf("ReadSchemaVersion after the remedy = %+v, %v", v, err)
	}
}

// writesAllRole is a role a case grants reads of the version table and
// makes a member of pgschema.WriteAllDataRole, which may write it.
const writesAllRole = "limes_check_writes_all"

// CheckSchema refuses, with ErrSchemaRefused, a store at the right version
// that migrate.Run refuses: a version table not as Setup made it, a version
// column of a type other than int4, a role granted it that may write it
// through a predefined role, or a table or sequence of the store left
// unlogged. Each refusal clears with its remedy.
func TestCheckSchemaRefusesAStoreRunRefuses(t *testing.T) {
	ctx := t.Context()
	conn := pg.FreshConn(t, freshDatabase)
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, harm, remedy string }{
		{"row-level security on the version table", "ALTER TABLE " + versionTable + " ENABLE ROW LEVEL SECURITY", "ALTER TABLE " + versionTable + " DISABLE ROW LEVEL SECURITY"},
		{"a write another role holds on the version table", "GRANT INSERT ON " + versionTable + " TO PUBLIC", "REVOKE INSERT ON " + versionTable + " FROM PUBLIC"},
		{"an unlogged version table", "ALTER TABLE " + versionTable + " SET UNLOGGED", "ALTER TABLE " + versionTable + " SET LOGGED"},
		{"an unlogged sequence", "ALTER SEQUENCE " + counterSequence + " SET UNLOGGED", "ALTER SEQUENCE " + counterSequence + " SET LOGGED"},
		{"an int8 version column", sqlVersionColumnType + "pg_catalog.int8", sqlVersionColumnType + "pg_catalog.int4"},
		{"a text version column", sqlVersionColumnType + "pg_catalog.text", sqlVersionColumnType + "pg_catalog.int4 USING version::pg_catalog.int4"},
		{"a granted role that writes every table",
			"CREATE ROLE " + writesAllRole + "; GRANT SELECT ON " + versionTable + " TO " + writesAllRole + "; GRANT " + pgschema.WriteAllDataRole + " TO " + writesAllRole,
			"REVOKE " + pgschema.WriteAllDataRole + " FROM " + writesAllRole + "; DROP OWNED BY " + writesAllRole + "; DROP ROLE " + writesAllRole},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, tc.harm); err != nil {
				t.Fatalf("%s: %v", tc.harm, err)
			}
			if err := CheckSchema(ctx, conn); !errors.Is(err, ErrSchemaRefused) {
				t.Errorf("CheckSchema = %v, want ErrSchemaRefused", err)
			}
			if _, err := conn.Exec(ctx, tc.remedy); err != nil {
				t.Fatalf("%s: %v", tc.remedy, err)
			}
			// The owner serving is refused for that alone once the store is
			// as Run leaves it.
			if err := CheckSchema(ctx, conn); !errors.Is(err, ErrRuntimeRole) {
				t.Errorf("CheckSchema after %s = %v, want ErrRuntimeRole alone", tc.remedy, err)
			}
		})
	}
}

// ReadSchemaVersion, and so CheckSchema, refuses with ErrSchemaRefused a
// version table holding no version, or more than one, rather than reading
// no row or whichever comes first.
func TestReadSchemaVersionRefusesAnyCountButOne(t *testing.T) {
	ctx := t.Context()
	conn := pg.FreshConn(t, freshDatabase)
	if err := migrate.Run(ctx, conn, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, harm, remedy string }{
		{"no version", "DELETE FROM " + versionTable, "INSERT INTO " + versionTable + " VALUES (" + strconv.Itoa(pgschema.Version) + ")"},
		{"two versions", "INSERT INTO " + versionTable + " VALUES (" + strconv.Itoa(pgschema.Version+1) + ")", "DELETE FROM " + versionTable + " WHERE version <> " + strconv.Itoa(pgschema.Version)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, tc.harm); err != nil {
				t.Fatalf("%s: %v", tc.harm, err)
			}
			if _, err := ReadSchemaVersion(ctx, conn); !errors.Is(err, ErrSchemaRefused) {
				t.Errorf("ReadSchemaVersion = %v, want ErrSchemaRefused", err)
			}
			if err := CheckSchema(ctx, conn); !errors.Is(err, ErrSchemaRefused) {
				t.Errorf("CheckSchema = %v, want ErrSchemaRefused", err)
			}
			if _, err := conn.Exec(ctx, tc.remedy); err != nil {
				t.Fatalf("%s: %v", tc.remedy, err)
			}
			if v, err := ReadSchemaVersion(ctx, conn); err != nil || v.Applied != v.Expected {
				t.Errorf("ReadSchemaVersion after %s = %+v, %v", tc.remedy, v, err)
			}
		})
	}
}
