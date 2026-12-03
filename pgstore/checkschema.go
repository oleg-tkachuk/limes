package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"

	"github.com/oleg-tkachuk/limes"
)

// versionTable is the table pgstore/migrate records the schema's version in.
const versionTable = pgschema.VersionTable

// ErrSchemaMismatch is CheckSchema finding a schema at another version than
// the one this version of the package queries: behind it, migrate.Run has not
// run; ahead of it, a later version of the package migrated.
var ErrSchemaMismatch = fmt.Errorf("%w: pgstore: schema version mismatch", limes.ErrInvalidConfig)

// SchemaVersion is the schema's version as the database has it and as this
// version of the package needs it.
type SchemaVersion struct {
	// Applied is the last migration run; zero when none has.
	Applied int
	// Expected is the last migration this package carries.
	Expected int
}

// The SQLSTATE codes of a version table that is not there: the table, or
// the whole schema.
const (
	undefinedTable    = "42P01"
	invalidSchemaName = "3F000"
)

// sqlSchemaVersion reads the version tern records, and how many rows hold
// one, counted without running any operator of the column's type.
const sqlSchemaVersion = `SELECT version, pg_catalog.count(*) OVER () FROM ONLY ` + versionTable + ` LIMIT 1`

// sqlVersionColumnInt4 is whether the version column of the table $1 is of
// the catalog's int4 or a domain over it, the types the version guard reads;
// no row when there is no such table. It reads only the catalog, and names
// it in full.
const sqlVersionColumnInt4 = `SELECT a.atttypid OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype
    OR EXISTS (SELECT FROM pg_catalog.pg_type t
      WHERE t.oid OPERATOR(pg_catalog.=) a.atttypid
        AND t.typtype OPERATOR(pg_catalog.=) '` + pgschema.TyptypeDomain + `'
        AND t.typbasetype OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype)
  FROM pg_catalog.pg_attribute a
 WHERE a.attrelid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1::pg_catalog.text)::pg_catalog.oid
   AND a.attname OPERATOR(pg_catalog.=) $2::pg_catalog.name AND NOT a.attisdropped`

// ReadSchemaVersion reads the schema's version. It needs only SELECT on the
// version table, which pgstore/migrate grants each runtime role. A version
// table holding no version, or more than one, or a version column of a type
// other than int4 or a domain over it, which migrate.Run refuses unread, is
// ErrSchemaRefused; such a column is not read.
func ReadSchemaVersion(ctx context.Context, db DB) (SchemaVersion, error) {
	v := SchemaVersion{Expected: pgschema.Version}
	var int4 bool
	err := db.QueryRow(ctx, sqlVersionColumnInt4, versionTable, pgschema.VersionColumn).Scan(&int4)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return SchemaVersion{}, fmt.Errorf("pgstore: version column type: %w", err)
	}
	if err == nil && !int4 {
		return SchemaVersion{}, fmt.Errorf("%w: %s.%s %s; %s", ErrSchemaRefused, versionTable, pgschema.VersionColumn, pgschema.VersionTypeMessage, pgschema.VersionTypeRemedy)
	}
	// tern keeps the version as an int4.
	var applied int32
	var rows int64
	err = db.QueryRow(ctx, sqlSchemaVersion).Scan(&applied, &rows)
	// With no version table — migrate.Run never ran here — no migration has
	// been applied: version 0, not an outage.
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && (pgErr.Code == undefinedTable || pgErr.Code == invalidSchemaName) {
		return v, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return SchemaVersion{}, fmt.Errorf("%w: %s %s; %s", ErrSchemaRefused, versionTable, pgschema.VersionLostMessage, pgschema.VersionLostRemedy)
	}
	if err != nil {
		return SchemaVersion{}, fmt.Errorf("pgstore: schema version: %w", err)
	}
	if rows != 1 {
		return SchemaVersion{}, fmt.Errorf("%w: %s %s (%d); %s", ErrSchemaRefused, versionTable, pgschema.VersionRowsMessage, rows, pgschema.VersionRowsRemedy)
	}
	v.Applied = int(applied)
	return v, nil
}

// ErrRuntimeRole is CheckSchema finding the store served by a role
// row-level security does not hold to its tenant: a superuser or a role with
// BYPASSRLS, which it never binds, or an owner of the schema or of anything
// in it, which may turn it off or replace what enforces it — that role
// itself, or one it can act as (SET ROLE) or inherits from. It refuses so
// too the database's owner and a member of pg_maintain, which row-level
// security holds but which may lock any store table with no grant on it,
// stalling migrations and calls, and a member of pg_write_all_data, which
// may write the version table with no grant on it. The owner
// migrates; a role that owns nothing serves (migrate.Options.RuntimeRoles).
var ErrRuntimeRole = fmt.Errorf("%w: pgstore: the store is served by a role row-level security does not hold", limes.ErrInvalidConfig)

// sqlRuntimeRole reads what CheckSchema refuses of the role the store is
// served by — each through membership, which takes in the role itself and
// every role it can act as or inherits from: a superuser; a role with
// BYPASSRLS; an owner of the schema $1, or of a table, sequence, view or
// function in it, which may disable its row-level security, drop a policy or
// replace the functions the policies and revocation checks call; the
// database's owner, or a member of pgschema.MaintainRole (none before
// PostgreSQL 17), which may hold any store table's lock with no grant on it
// — an ANALYZE or a LOCK left open holds back every migration, and an
// ACCESS EXCLUSIVE one every store call too; a member of
// pgschema.WriteAllDataRole, which may write the version table, and so a
// version a migration never applied, with no grant on it. It asks of
// the session's role and of the role the connection logged in as as well as
// the current one: a session opened as one of these that SET ROLE, or SET
// SESSION AUTHORIZATION, to another can RESET either back. The login role is
// the backend's in pg_stat_activity, which SET SESSION AUTHORIZATION leaves
// alone.
//
// It runs on the session's search path, outside any transaction the store
// pins, so it names the catalog's relations, functions, operators and types
// in full: a look-alike pg_has_role on that path would pass a superuser.
const sqlRuntimeRole = `
WITH serving (role) AS (
    VALUES (current_user::pg_catalog.name), (session_user::pg_catalog.name)
  UNION
    SELECT usename FROM pg_catalog.pg_stat_activity
    WHERE pid OPERATOR(pg_catalog.=) pg_catalog.pg_backend_pid() AND usename IS NOT NULL
)
SELECT
    EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_roles r
            WHERE r.rolsuper AND pg_catalog.pg_has_role(s.role, r.oid, 'MEMBER')),
    EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_roles r
            WHERE r.rolbypassrls AND pg_catalog.pg_has_role(s.role, r.oid, 'MEMBER')),
    EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_namespace n
            WHERE n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.name AND pg_catalog.pg_has_role(s.role, n.nspowner, 'MEMBER'))
    OR EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
               WHERE n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.name AND pg_catalog.pg_has_role(s.role, c.relowner, 'MEMBER'))
    OR EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) p.pronamespace
               WHERE n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.name AND pg_catalog.pg_has_role(s.role, p.proowner, 'MEMBER')),
    EXISTS (SELECT 1 FROM serving s, pg_catalog.pg_database d
            WHERE d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database() AND pg_catalog.pg_has_role(s.role, d.datdba, 'MEMBER'))
    OR EXISTS (SELECT 1 FROM serving s
               WHERE pg_catalog.pg_has_role(s.role, pg_catalog.to_regrole('` + pgschema.MaintainRole + `')::pg_catalog.oid, 'MEMBER')),
    EXISTS (SELECT 1 FROM serving s
            WHERE pg_catalog.pg_has_role(s.role, pg_catalog.to_regrole('` + pgschema.WriteAllDataRole + `')::pg_catalog.oid, 'MEMBER'))`

// ErrSchemaRefused is CheckSchema finding a store that migrate.Run refuses:
// a version table holding no version or more than one, or whose version
// column is of a type other than int4 or a domain over it (ReadSchemaVersion
// returns it too), not as Setup made it (pgschema.VersionTableShape), or a
// table or sequence of the store left unlogged, which crash recovery or a
// failover empties.
var ErrSchemaRefused = fmt.Errorf("%w: pgstore: the store is not as migrate.Run leaves it", limes.ErrInvalidConfig)

// sqlVersionTableShape is whether the version table $1 is as Setup made it
// and owned by its schema's owner, the role that migrates.
const sqlVersionTableShape = `SELECT c.relowner OPERATOR(pg_catalog.=) n.nspowner AND ` + pgschema.VersionTableShape + `
  FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
 WHERE c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1::pg_catalog.text)::pg_catalog.oid`

// checkShape refuses (ErrSchemaRefused) a version table not as Setup made
// it, and names each unlogged table and sequence of the store.
func checkShape(ctx context.Context, db DB) error {
	var shaped bool
	if err := db.QueryRow(ctx, sqlVersionTableShape, versionTable).Scan(&shaped); err != nil {
		return fmt.Errorf("pgstore: version table: %w", err)
	}
	if !shaped {
		var names *string
		if err := db.QueryRow(ctx, pgschema.SQLVersionTableGrantees, versionTable).Scan(&names); err != nil {
			return fmt.Errorf("pgstore: version table grantees: %w", err)
		}
		return fmt.Errorf("%w: %s %s; %s%s", ErrSchemaRefused, versionTable, pgschema.NotOwnerMessage, pgschema.NotOwnerRemedy, pgschema.Grantees(names))
	}
	var names *string
	if err := db.QueryRow(ctx, pgschema.SQLUnlogged, schema, pgschema.VersionTableName).Scan(&names); err != nil {
		return fmt.Errorf("pgstore: unlogged relations: %w", err)
	}
	if names != nil {
		return fmt.Errorf("%w: unlogged %s; %s", ErrSchemaRefused, *names, pgschema.NotLoggedRemedy)
	}
	return nil
}

// CheckSchema is a readiness check for the stores over db. It returns
// ErrSchemaMismatch when the schema is not at the version this package
// queries — a store over it would fail on a table or column it expects —
// ErrSchemaRefused when it is, but migrate.Run would refuse it,
// and ErrRuntimeRole when db is served by a role row-level security does not
// hold to its tenant, so a store over it would isolate no tenant, or by one
// that may lock any of its tables, or write its version, with no grant
// (ErrRuntimeRole). A
// deployment with one role for migrating and serving is refused so, on
// purpose and with no option to pass: create a role that owns nothing,
// grant it with migrate.Options.RuntimeRoles and serve as it
// (docs/guide.md, "Migrations").
func CheckSchema(ctx context.Context, db DB) error {
	v, err := ReadSchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if v.Applied != v.Expected {
		return fmt.Errorf("%w: the database is at %d, this package needs %d", ErrSchemaMismatch, v.Applied, v.Expected)
	}
	if err := checkShape(ctx, db); err != nil {
		return err
	}
	var super, bypass, owns, locks, writes bool
	if err := db.QueryRow(ctx, sqlRuntimeRole, schema).Scan(&super, &bypass, &owns, &locks, &writes); err != nil {
		return fmt.Errorf("pgstore: runtime role: %w", err)
	}
	switch {
	case super:
		return fmt.Errorf("%w: it is, or can act as, a superuser", ErrRuntimeRole)
	case bypass:
		return fmt.Errorf("%w: it has, or can act as a role with, BYPASSRLS", ErrRuntimeRole)
	case owns:
		return fmt.Errorf("%w: it owns, or can act as a role that owns, %s or something in it", ErrRuntimeRole, schema)
	case locks:
		return fmt.Errorf("%w: it owns the database, or is or can act as a member of %s, either of which may lock any table of %s", ErrRuntimeRole, pgschema.MaintainRole, schema)
	case writes:
		return fmt.Errorf("%w: it is, or can act as, a member of %s, which may write %s with no grant on it; REVOKE %s FROM it",
			ErrRuntimeRole, pgschema.WriteAllDataRole, versionTable, pgschema.WriteAllDataRole)
	}
	return nil
}
