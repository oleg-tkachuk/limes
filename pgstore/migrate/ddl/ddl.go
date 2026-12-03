// Package ddl is pgstore's schema as data: the migrations, the SQL that
// creates the version table before them, and the grants after, for a
// consumer that applies them with a migration tool of its own
// (docs/adr/0011-migrations-as-data.md). Beyond the standard library it
// imports only two leaf packages of limes's own (internal/errs and
// pgstore/internal/pgschema), so a program that vendors the SQL links
// neither tern nor a driver; pgstore/migrate runs the same migrations itself.
//
// A tool applies Setup once, then each Step not yet applied, in order, then
// Grants. Each transactional step runs in a transaction of its own: it opens
// by setting the transaction READ COMMITTED, which PostgreSQL accepts only
// as a transaction's first statement, and which migration 016 needs, since
// it reads each level of records by the next statement's snapshot. A
// non-transactional step runs a statement at a time outside any transaction,
// as CREATE INDEX CONCURRENTLY needs (Step.Statements).
package ddl

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// MigrationsDir is where Files keeps the migrations.
const MigrationsDir = "migrations"

// Files are the migrations as files, under MigrationsDir: for a tool that
// reads a directory, and for pgstore/migrate.
func Files() fs.FS { return migrationFiles }

// Version is the last migration's: the version a schema is at once every
// step has run, and the one pgstore.CheckSchema expects. A vendored copy
// that a newer pgstore outgrew is behind it. A function, not a constant, so
// that a release adding a migration changes the value, not the API.
func Version() int { return pgschema.Version }

// The schema and its version table.
const (
	schema           = pgschema.Name
	versionTableName = pgschema.VersionTableName
	versionTable     = pgschema.VersionTable
)

// Step is one migration as a consumer's own migration tool applies it.
type Step struct {
	// Version is the schema's version once the step has run, numbered from
	// one without a gap, as tern numbers a migration.
	Version int
	// Name is the migration's file name, such as "001_records.sql".
	Name string
	// Migration is the migration's SQL as its file holds it. Apply SQL or
	// Statements rather than this.
	Migration string
	// InTransaction says how to run the step: SQL as one transaction of its
	// own; or, when false, Statements a statement at a time outside any
	// transaction, as CREATE INDEX CONCURRENTLY needs.
	InTransaction bool
}

// stepPrelude begins a step run in a transaction: read committed, scoped
// to every tenant for that transaction alone, without which a migration
// that moves rows sees none under the forced row-level security, and its
// search path pinned to the catalog, so that nothing a role creates on the
// tool's own path stands in for a name a migration calls.
var stepPrelude = "SET TRANSACTION ISOLATION LEVEL READ COMMITTED;\nSELECT pg_catalog.set_config('" +
	pgschema.SettingAllTenants + "', '" + pgschema.SettingAllTenantsOn + "', true),\n       pg_catalog.set_config('" +
	pgschema.SettingSearchPath + "', '" + pgschema.PinnedSearchPath + "', true);\n"

// stepSeparator ends a migration's last statement before the one SQL adds,
// whether or not the migration ends it itself.
const stepSeparator = "\n;\n"

// sqlVersionGuard begins Setup and every step, before any version is
// written or read: a version column an earlier Setup bound, on a tool's
// path, to a type a role created there would otherwise have that role's
// code run on every version written, as the role writing it. A column of
// the catalog's int4 is left as it is, so a view a reader makes of it stops
// nothing; a domain over int4 is rebound to it, which converts no value;
// any other type is refused (pgschema.SQLStateVersionType) unread, since
// reading or converting it runs its owner's casts. Before any of that, a
// schema or version table the role running it does not own, or a version
// table not as Setup made it (pgschema.VersionTableOwn), is
// refused (pgschema.SQLStateNotOwner): its owner's code would run as that
// role on every version read or written, as it would after a Setup that
// found the schema made by another role, or after ALTER SCHEMA ... OWNER TO
// left the table to the former owner. Between the two checks it locks the
// table against any change to it (lockVersionTable) to the end of its
// transaction, so nothing another role holding TRIGGER on it adds after the
// check runs at a version written in the same transaction. Every name is the
// catalog's, in full: a tool runs it on its own session's path.
const sqlVersionGuard = `DO $limes_version$
BEGIN
` + sqlRefuseNotOwned + `
` + sqlLockVersion + `
` + sqlRefuseNotOwned + `
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
    WHERE a.attrelid OPERATOR(pg_catalog.=) '` + versionTable + `'::pg_catalog.regclass
      AND a.attname OPERATOR(pg_catalog.=) '` + pgschema.VersionColumn + `'
      AND a.atttypid OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype) THEN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
      JOIN pg_catalog.pg_type t ON t.oid OPERATOR(pg_catalog.=) a.atttypid
      WHERE a.attrelid OPERATOR(pg_catalog.=) '` + versionTable + `'::pg_catalog.regclass
        AND a.attname OPERATOR(pg_catalog.=) '` + pgschema.VersionColumn + `'
        AND t.typtype OPERATOR(pg_catalog.=) '` + typtypeDomain + `'
        AND t.typbasetype OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype) THEN
      RAISE EXCEPTION USING ERRCODE = '` + pgschema.SQLStateVersionType + `',
        MESSAGE = '` + versionTable + `.` + pgschema.VersionColumn + ` is of a type other than pg_catalog.int4';
    END IF;
    ALTER TABLE ` + versionTable + ` ALTER COLUMN ` + pgschema.VersionColumn + ` TYPE pg_catalog.int4;
  END IF;
END
$limes_version$;`

// sqlRefuseNotOwned refuses (pgschema.SQLStateNotOwner) a version table
// the role running it does not own, in a schema it does not own, or one that
// is not as Setup made it (pgschema.VersionTableOwn).
const sqlRefuseNotOwned = `  IF NOT EXISTS (SELECT FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
    WHERE c.oid OPERATOR(pg_catalog.=) '` + versionTable + `'::pg_catalog.regclass
      AND pg_catalog.pg_get_userbyid(n.nspowner) OPERATOR(pg_catalog.=) current_user
      AND ` + pgschema.VersionTableOwn + `) THEN
    RAISE EXCEPTION USING ERRCODE = '` + pgschema.SQLStateNotOwner + `',
      MESSAGE = '` + schema + ` or ` + versionTable + ` ` + pgschema.NotOwnerMessage + `',
      HINT = '` + pgschema.NotOwnerRemedy + `' OPERATOR(pg_catalog.||) COALESCE('; ` + pgschema.GranteesNamed + `' OPERATOR(pg_catalog.||)
        (SELECT ` + pgschema.VersionTableGrantees + ` FROM pg_catalog.pg_class c
          WHERE c.oid OPERATOR(pg_catalog.=) '` + versionTable + `'::pg_catalog.regclass), '');
  END IF;`

// lockVersionTable is the lock the guard and the version record take on the
// version table: it conflicts with every statement that changes the table,
// CREATE TRIGGER among them, and with no read, so a runtime role reading the
// version waits for nothing.
const lockVersionTable = "SHARE ROW EXCLUSIVE"

// sqlLockVersion takes lockVersionTable on the version table, waiting no
// longer than pgschema.VersionLockTimeout, and refuses
// (pgschema.SQLStateVersionBusy) a table another session holds past it: a
// role with writes on the table could otherwise hold the run off until its
// context ends. The session's own lock timeout is back once it holds the
// lock, for the migration that follows in the same transaction; the lock,
// taken in a block that ends without error, is held to the transaction's
// end.
const sqlLockVersion = `  DECLARE
    limes_lock_timeout pg_catalog.text := pg_catalog.current_setting('` + pgschema.SettingLockTimeout + `');
  BEGIN
    PERFORM pg_catalog.set_config('` + pgschema.SettingLockTimeout + `', '` + pgschema.VersionLockTimeout + `', true);
    LOCK TABLE ONLY ` + versionTable + ` IN ` + lockVersionTable + ` MODE;
    PERFORM pg_catalog.set_config('` + pgschema.SettingLockTimeout + `', limes_lock_timeout, true);
  EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION USING ERRCODE = '` + pgschema.SQLStateVersionBusy + `',
      MESSAGE = '` + versionTable + ` ` + pgschema.VersionBusyMessage + `',
      HINT = '` + pgschema.VersionBusyRemedy + `';
  END;`

// typtypeDomain is pg_type.typtype of a domain.
const typtypeDomain = "d"

// record is the statement that records the step's version, so
// pgstore.CheckSchema reads it and pgstore/migrate carries on from it. It
// locks the version table and checks it again before it writes, in one
// statement: a non-transactional step's guard ran in a transaction of its
// own, so another role holding TRIGGER on the table could have hung one on
// it since.
func (s Step) record() string {
	return fmt.Sprintf(`DO $limes_version$
BEGIN
%s
%s
  UPDATE ONLY %s SET version = %d;
  IF NOT FOUND THEN
%s
  END IF;
END
$limes_version$;`, sqlLockVersion, sqlRefuseNotOwned, versionTable, s.Version, sqlRaiseVersionLost)
}

// sqlRaiseVersionLost refuses (pgschema.SQLStateVersionLost) a version
// table that holds no row although the store is built: the version was
// lost, and recording one over the store, or 0 under it, would make the
// steps already applied run again.
const sqlRaiseVersionLost = `    RAISE EXCEPTION USING ERRCODE = '` + pgschema.SQLStateVersionLost + `',
      MESSAGE = '` + versionTable + ` ` + pgschema.VersionLostMessage + `',
      HINT = '` + pgschema.VersionLostRemedy + `';`

// SQL is what a tool applies for a transactional step: the prelude, the
// version guard, the migration, then the version record, ending with a
// statement terminator. For a non-transactional step it is the guard, the
// migration and the record as one text, which a tool that sends one string
// runs as an implicit transaction; send Statements instead.
func (s Step) SQL() string {
	body := sqlVersionGuard + "\n" + s.Migration + stepSeparator + s.record()
	if !s.InTransaction {
		return body
	}
	return stepPrelude + body
}

// Statements is the step as a tool sends it. A transactional step is SQL
// alone, run as one transaction. A non-transactional step is the version
// guard, each of its statements, then the version record, each one
// statement, to send one at a time outside any transaction. Such a
// migration holds no dollar-quoted body and ends each statement at a line's
// end, which is what lets it be split here without a parser; a test holds
// every one to that.
func (s Step) Statements() []string {
	if s.InTransaction {
		return []string{s.SQL()}
	}
	return append(append([]string{sqlVersionGuard}, splitStatements(s.Migration)...), s.record())
}

// splitStatements is sql's statements, each ending at a line that ends with
// ";", with the comments before it; text holding only comments is dropped.
func splitStatements(sql string) []string {
	var stmts []string
	var cur []string
	for line := range strings.SplitSeq(sql, "\n") {
		cur = append(cur, line)
		if strings.HasSuffix(strings.TrimSpace(line), ";") {
			stmts = append(stmts, strings.TrimSpace(strings.Join(cur, "\n")))
			cur = nil
		}
	}
	return stmts
}

// disableTxPattern is the line by which a migration asks tern to run it
// outside a transaction, a statement at a time; tern matches it as a whole
// line.
var disableTxPattern = regexp.MustCompile(`(?m)^---- tern: disable-tx ----$`)

// migrationName is a migration's file name as tern reads it: its sequence
// number, then a name.
var migrationName = regexp.MustCompile(`^(\d+)_.+\.sql$`)

// sqlSetupVersion creates the schema and the version table at version 0,
// as pgstore/migrate does before the first migration. It names the
// catalog's type, function and operator in full: a tool runs it on its own
// session's path, and a type bound to the version column when the table is
// made would be checked on every version written after. The version guard
// goes before the first version is written, on a table an earlier Setup
// made.
const sqlSetupVersion = `CREATE SCHEMA IF NOT EXISTS ` + schema + `;
` + sqlCreateVersionTable + `
` + sqlVersionGuard + `
` + sqlSetupFirstVersion

// sqlCreateVersionTable creates the version table when there is none, and
// takes back from every other role each privilege but SELECT that the
// creating role's default privileges gave it on the new table: the guard
// refuses those (pgschema.VersionTableOwn), and they would otherwise refuse
// a fresh install by a role whose defaults give an application role DML on
// every table, as ddl.Grants sets in the store's schema. A table that was
// already there is left to the guard.
const sqlCreateVersionTable = `DO $limes_setup$
DECLARE
  p pg_catalog.record;
BEGIN
  IF pg_catalog.to_regclass('` + versionTable + `') IS NULL THEN
    CREATE TABLE ` + versionTable + `(version pg_catalog.int4 NOT NULL PRIMARY KEY);
    FOR p IN SELECT a.grantee, a.privilege_type
      FROM pg_catalog.pg_class c, pg_catalog.aclexplode(c.relacl) a
      WHERE c.oid OPERATOR(pg_catalog.=) '` + versionTable + `'::pg_catalog.regclass
        AND a.grantee OPERATOR(pg_catalog.<>) c.relowner
        AND a.privilege_type OPERATOR(pg_catalog.<>) '` + pgschema.PrivilegeSelect + `'
    LOOP
      EXECUTE pg_catalog.format('REVOKE %s ON ` + versionTable + ` FROM %s CASCADE', p.privilege_type,
        CASE WHEN p.grantee OPERATOR(pg_catalog.=) ` + pgschema.ACLPublicGrantee + `::pg_catalog.oid THEN 'PUBLIC'
          ELSE pg_catalog.quote_ident(pg_catalog.pg_get_userbyid(p.grantee)) END);
    END LOOP;
  END IF;
END
$limes_setup$;`

// sqlSetupFirstVersion writes version 0 into an empty version table. Like a
// step's record it locks the table and checks it again first, in one
// statement: a tool may send Setup's statements one at a time, the guard's
// lock ending with the guard's own statement. An empty version table beside
// the table the first migration creates (pgschema.BuiltMarkerTable) is a
// lost version, not a new store, and is refused (sqlRaiseVersionLost);
// beside any other table, a tool's own history among them, it is a new store.
const sqlSetupFirstVersion = `DO $limes_version$
BEGIN
` + sqlLockVersion + `
` + sqlRefuseNotOwned + `
  IF NOT EXISTS (SELECT FROM ONLY ` + versionTable + `)
    AND pg_catalog.to_regclass('` + pgschema.BuiltMarkerTable + `') IS NOT NULL THEN
` + sqlRaiseVersionLost + `
  END IF;
  INSERT INTO ` + versionTable + `(version) SELECT 0 WHERE 0 OPERATOR(pg_catalog.=) (SELECT pg_catalog.count(*) FROM ` + versionTable + `);
END
$limes_version$;`

// Setup is the SQL a consumer's tool runs once, before the first Step: it
// creates the schema and the version table at version 0, takes back every
// privilege but SELECT that the running role's default privileges give
// another role on a version table it creates, and refuses a
// version column of a type other than the catalog's int4 or a domain over
// it, as every Step does first. Run it as the role that owns the schema and
// applies the steps.
func Setup() string { return sqlSetupVersion }

// Steps are the migrations in order, numbered from one without a gap, as
// tern numbers them: Setup first, then the steps not yet applied, then
// Grants. The tool keeps its own record of what it applied; the steps keep
// pgstore's (Step.SQL).
func Steps() ([]Step, error) {
	entries, err := fs.ReadDir(migrationFiles, MigrationsDir)
	if err != nil {
		return nil, fmt.Errorf("ddl: %w", err)
	}
	steps := make([]Step, 0, len(entries))
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("ddl: %s: %w", e.Name(), err)
		}
		raw, err := fs.ReadFile(migrationFiles, path.Join(MigrationsDir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("ddl: %w", err)
		}
		up := strings.TrimSpace(string(raw))
		steps = append(steps, Step{Version: n, Name: e.Name(), Migration: up, InTransaction: !disableTxPattern.MatchString(up)})
	}
	slices.SortFunc(steps, func(a, b Step) int { return a.Version - b.Version })
	for i, s := range steps {
		if s.Version != i+1 {
			return nil, errs.Broken("ddl: migration %s is number %d, want %d: the numbers have a gap", s.Name, s.Version, i+1)
		}
	}
	return steps, nil
}

// tablePrivileges are what a runtime role may do to a table of the store.
const tablePrivileges = "SELECT, INSERT, UPDATE, DELETE"

// sequencePrivileges are what a runtime role may do to a sequence of the
// store: draw from it, as a column's default does.
const sequencePrivileges = "USAGE"

// publicRole is the name PostgreSQL reads as every role there is, quoted or
// not, in a GRANT.
const publicRole = "public"

// CheckRuntimeRoles refuses, with an error matching limes.ErrInvalidConfig,
// a runtime role that is not one role: an empty name, "public" in any case, which would grant every role, and a name with
// a NUL, which the identifier quoting drops, granting another role than the
// one named.
func CheckRuntimeRoles(roles []string) error {
	for _, r := range roles {
		switch {
		case r == "":
			return errs.Config("ddl: an empty runtime role name")
		case strings.EqualFold(r, publicRole):
			return errs.Config("ddl: runtime role %q names every role", r)
		case strings.ContainsRune(r, 0):
			return errs.Config("ddl: runtime role %q holds a NUL", r)
		}
	}
	return nil
}

// quoteIdentifier quotes a PostgreSQL identifier of parts, as pgx's
// Identifier.Sanitize does (a test holds the two equal): each part in
// double quotes, a double quote in it doubled, a NUL dropped, the parts
// joined by dots.
func quoteIdentifier(parts ...string) string {
	quoted := make([]string, len(parts))
	for i, p := range parts {
		p = strings.ReplaceAll(p, "\x00", "")
		quoted[i] = `"` + strings.ReplaceAll(p, `"`, `""`) + `"`
	}
	return strings.Join(quoted, ".")
}

// VersionGrants are the statements of Grants that leave each runtime role
// reads alone of the version table, whatever else it was granted on it
// before, at the table's level or its column's. Run them in one transaction,
// as the table's owner. It refuses a name that is not one role
// (CheckRuntimeRoles).
func VersionGrants(roles []string) ([]string, error) {
	if err := CheckRuntimeRoles(roles); err != nil {
		return nil, err
	}
	var stmts []string
	for _, r := range roles {
		stmts = append(stmts, versionGrants(r)...)
	}
	return stmts, nil
}

// versionGrants are VersionGrants for one role: the version table is the
// migrator's, and a runtime role only reads it. Revoking a privilege on a
// table revokes it on each of its columns too.
func versionGrants(r string) []string {
	versions := quoteIdentifier(schema, versionTableName)
	role := quoteIdentifier(r)
	return []string{
		"REVOKE ALL ON " + versions + " FROM " + role,
		"GRANT SELECT ON " + versions + " TO " + role,
	}
}

// Grants are the statements that give each runtime role what the stores
// need of the schema: USAGE on it, SELECT, INSERT, UPDATE and DELETE on its
// tables, SELECT alone on the version table, EXECUTE on its functions,
// USAGE on its sequences, which the counters' defaults draw from, and the
// same on every table and sequence a later step creates. Run them in one transaction
// after the last step, and again after each later one. It refuses a name
// that is not one role (CheckRuntimeRoles).
func Grants(roles []string) ([]string, error) {
	if err := CheckRuntimeRoles(roles); err != nil {
		return nil, err
	}
	schemaName := quoteIdentifier(schema)
	var stmts []string
	for _, r := range roles {
		role := quoteIdentifier(r)
		stmts = append(stmts,
			"GRANT USAGE ON SCHEMA "+schemaName+" TO "+role,
			"GRANT "+tablePrivileges+" ON ALL TABLES IN SCHEMA "+schemaName+" TO "+role)
		stmts = append(stmts, versionGrants(r)...)
		stmts = append(stmts,
			// The schema's functions: the policies' scope checks and the
			// revocation checks, which no other role may call.
			"GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA "+schemaName+" TO "+role,
			"GRANT "+sequencePrivileges+" ON ALL SEQUENCES IN SCHEMA "+schemaName+" TO "+role,
			"ALTER DEFAULT PRIVILEGES IN SCHEMA "+schemaName+" GRANT "+tablePrivileges+" ON TABLES TO "+role,
			"ALTER DEFAULT PRIVILEGES IN SCHEMA "+schemaName+" GRANT "+sequencePrivileges+" ON SEQUENCES TO "+role,
		)
	}
	return stmts, nil
}
