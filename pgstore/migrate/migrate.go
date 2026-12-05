// Package migrate creates and upgrades the schema pgstore's stores query.
// Only a migration job imports it: it carries the migrations and runs them,
// which a binary that only serves never links.
//
// Run migrates a database itself. A consumer with a migration tool of its
// own applies Steps and Grants with that tool instead, from pgstore/migrate/ddl,
// which holds them alone.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/internal/errs"
)

// The schema and its version table, as pgstore reads them.
const (
	schema           = pgschema.Name
	versionTableName = pgschema.VersionTableName
	versionTable     = pgschema.VersionTable
)

// Options configures Run.
type Options struct {
	// RuntimeRoles are the roles the stores serve as: roles that own nothing
	// in the schema, which pgstore.CheckSchema checks. Each gets USAGE on the
	// schema, SELECT, INSERT, UPDATE and DELETE on its tables, SELECT alone
	// on the version table (for CheckSchema), EXECUTE on its functions —
	// which no other role has — USAGE on its sequences, and the same on
	// every table and sequence a later migration creates (ddl.Grants). An
	// empty name, or "public" in any case, is refused (ddl.CheckRuntimeRoles). Granting is idempotent, so each Run grants again.
	// Under the migration lock, before it checks the version table, Run
	// takes back what they hold on it but SELECT (ddl.VersionGrants), so a
	// write granted to one of them before an upgrade is not refused.
	// Empty: Run grants nothing, and the roles are the consumer's to grant
	// (Grants).
	RuntimeRoles []string
}

// Run brings the store's schema up to the one this version of the package
// queries, running each migration not yet applied in order, then grants the
// runtime roles opts names. It refuses a nil conn with limes.ErrInvalidRequest,
// and a schema of its name owned by another role with ErrSchemaOwner, as it
// does a version table another role owns, or one that is not as Setup made
// it (a policy, trigger, rule, constraint, default, index, statistics object
// or child table on it, another table's foreign key referencing it, a type it
// is a typed table of, unlogged, or a privilege other than SELECT another
// role holds on it): their code would run as the role migrating, or another
// role could change or remove the version. An empty version table beside a
// built store is a lost version, and Run refuses it rather than run every
// migration again. Run it
// before the stores serve, as the role that owns the schema and its tables,
// and before any migration of the consumer's that refers to its tables. ALTER
// SCHEMA ... OWNER TO leaves each table with its old owner; REASSIGN OWNED BY
// gives the new role both.
//
// It holds a session advisory lock while it migrates, so replicas starting
// together migrate once, and creates nothing before it holds it. The lock is
// the one every migration run by github.com/jackc/tern takes, as earlier
// versions of Run did. Run asks for it again after a pause rather than
// waiting on it in a statement, which would hold a snapshot that a
// concurrent index build under the lock waits on: the two would deadlock.
// It is reentrant within one session, so a consumer migrating with tern runs Run
// on the connection its own run holds, never on a second one, which would
// wait on that run for ever. A consumer with another migration tool runs Run
// before it, or applies Steps with that tool instead.
//
// Run applies Steps as a tool does, its session's search path pinned to the
// catalog from its first statement to its last and its own path put back
// after, so no function, operator or type a role creates on the owner's
// path, whatever sets it — the session, the role, the database — stands in
// for the catalog's in a migration, in the version record or in the lock.
// It reads the version before the lock only from a table of its own schema
// whose column is the catalog's int4, and refuses, with
// limes.ErrInvalidConfig, a version column of any other type than that or
// a domain over it, unread: reading or converting it would run that type's
// own code as the role migrating. It refuses too, with
// limes.ErrInvalidConfig and the name of each, a table or sequence of the
// store left unlogged, on every run, a store already migrated included:
// crash recovery and a failover empty one, and an emptied revocation table
// verifies again what was revoked. It waits for the version table's lock no
// longer than pgschema.VersionLockTimeout, nor reads the version waiting
// longer, and refuses, with limes.ErrInvalidConfig, a table another session
// holds past it. It waits for the migration lock until ctx ends, and then
// names the sessions holding it — any role that can connect can take it —
// and any prepared transaction holding it with no session, which holds it
// until its owner or a superuser runs ROLLBACK PREPARED on it.
//
// Migration 014, which pgstore v0.31.0 brought, now builds its three indexes
// CONCURRENTLY, outside a transaction, holding no writes, as every later
// migration that indexes an existing table does, so a Run at startup
// holds none. Its first form, in v0.31.0 and the releases up to the one that
// changed it, built them with a plain CREATE INDEX, which held writes to
// limes.capabilities and limes.revocations for some seconds on a million
// records; a store that ran that one has the indexes, and Run does not run
// 014 there again.
//
// Migration 015 adds limes.capabilities.revoked,
// the flag ListRecords and CountRecords read: a change of the catalog, which
// rewrites no row and holds the table only for that moment. 016 then marks
// the records revoked before it, taking only their rows, and 017 builds its
// indexes CONCURRENTLY.
//
// Migrate before the pgstore that needs a migration serves: a pgstore reads
// only the schema of its own version (pgstore.CheckSchema says whether it is
// there).
// 020, for one, gives limes.revocation_lineage a column the pgstore of that
// version reads; an older pgstore reads the function by its columns' names
// and goes on working beside it, so migrating first is the safe order of a
// rolling upgrade.
//
// Run needs one connection, not a pool; over a pool:
//
//	err := pool.AcquireFunc(ctx, func(c *pgxpool.Conn) error {
//		return migrate.Run(ctx, c.Conn(), migrate.Options{RuntimeRoles: []string{"app"}})
//	})
func Run(ctx context.Context, conn *pgx.Conn, opts Options) error {
	if conn == nil {
		return fmt.Errorf("%w: migrate: a connection is required", limes.ErrInvalidRequest)
	}
	if err := ddl.CheckRuntimeRoles(opts.RuntimeRoles); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return withSetting(ctx, conn, pgschema.SettingSearchPath, pgschema.PinnedSearchPath, "pin the search path", func() error {
		return runPinned(ctx, conn, opts)
	})
}

// runPinned is Run on conn, its search path pinned.
func runPinned(ctx context.Context, conn *pgx.Conn, opts Options) error {
	steps, err := ddl.Steps()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := refuseUnlogged(ctx, conn); err != nil {
		return err
	}
	if err := migrateAllTenants(ctx, conn, func(ctx context.Context) error { return runSteps(ctx, conn, steps, opts.RuntimeRoles) }); err != nil {
		return err
	}
	return grant(ctx, conn, opts.RuntimeRoles)
}

// ownSchema creates the store's schema, which the version table lives in,
// so it comes first under the lock; and refuses one of its name made
// earlier by another role, which is that role's to change: it could drop or
// replace the tables and policies Run puts in it, or put a view in place of
// the version table that Run reads. It refuses a version table that is not
// the role's own (versionTableOwn) for the same reason, after taking back
// from the runtime roles, on a version table the role owns, what its grants
// at the end of the run would (ddl.VersionGrants): a write an owner gave one
// of them before an upgrade is the run's to remove, not to refuse.
func ownSchema(ctx context.Context, conn *pgx.Conn, roles []string) error {
	if _, err := conn.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	var owned bool
	if err := conn.QueryRow(ctx, sqlSchemaOwned, schema).Scan(&owned); err != nil {
		return fmt.Errorf("schema owner: %w", err)
	}
	if !owned {
		return fmt.Errorf("%w: %s is owned by another role than the one migrating; %s", ErrSchemaOwner, schema, pgschema.NotOwnerRemedy)
	}
	if err := releaseVersionTable(ctx, conn, roles); err != nil {
		return err
	}
	err := conn.QueryRow(ctx, sqlVersionTableOwn, versionTable).Scan(&owned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("version table owner: %w", err)
	}
	if !owned {
		var names *string
		if err := conn.QueryRow(ctx, pgschema.SQLVersionTableGrantees, versionTable).Scan(&names); err != nil {
			return fmt.Errorf("version table grantees: %w", err)
		}
		return fmt.Errorf("%w: %s %s; %s%s", ErrSchemaOwner, versionTable, pgschema.NotOwnerMessage, pgschema.NotOwnerRemedy, pgschema.Grantees(names))
	}
	return nil
}

// releaseVersionTable runs ddl.VersionGrants for roles on the version
// table, in one transaction, when the role migrating owns it; a table it
// does not own, or none, is left to the checks after it. Neither statement
// runs code of the table's or of another role's. It waits for the table's
// lock no longer than pgschema.VersionLockTimeout, as the guard does: a
// lock held past it is errVersionBusy.
func releaseVersionTable(ctx context.Context, conn *pgx.Conn, roles []string) error {
	stmts, err := ddl.VersionGrants(roles)
	if err != nil || len(stmts) == 0 {
		return err
	}
	var mine bool
	err = conn.QueryRow(ctx, sqlVersionTableMine, versionTable).Scan(&mine)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("version table owner: %w", err)
	}
	if !mine {
		return nil
	}
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlSetLocal, pgschema.SettingLockTimeout, pgschema.VersionLockTimeout); err != nil {
			return err
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("migrate: take back the runtime roles' writes on the version table: %w", versionBusy(err))
	}
	return nil
}

// migrationLock is the session advisory lock a run holds while it
// migrates: github.com/jackc/tern's, so a run of Run and a consumer's run of
// tern wait on each other.
const migrationLock int64 = 9628173550095224

// The lock, its release and the version, named in full.
const (
	sqlTryLock = `SELECT pg_catalog.pg_try_advisory_lock($1::pg_catalog.int8)`
	sqlUnlock  = `SELECT pg_catalog.pg_advisory_unlock($1::pg_catalog.int8)`
	// sqlReadVersion reads the version and how many rows hold one, counted
	// without running any operator of the column's type.
	sqlReadVersion = `SELECT version::pg_catalog.int4, pg_catalog.count(*) OVER () FROM ONLY ` + versionTable + ` LIMIT 1`
	// sqlVersionReadable is whether the version can be read before the
	// lock without running anything of another role's: the migrating
	// role's own table (versionTableOwn) in its own schema, its column of
	// the catalog's int4. A view in its place, a schema or a table another
	// role owns, or a column of any other type, a domain's included, waits
	// for the lock, which refuses the first two (ownSchema), and the version
	// guard.
	sqlVersionReadable = `SELECT EXISTS (SELECT FROM pg_catalog.pg_namespace n
  JOIN pg_catalog.pg_class c ON c.relnamespace OPERATOR(pg_catalog.=) n.oid
  JOIN pg_catalog.pg_attribute a ON a.attrelid OPERATOR(pg_catalog.=) c.oid
 WHERE n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.name
   AND pg_catalog.pg_get_userbyid(n.nspowner) OPERATOR(pg_catalog.=) current_user
   AND c.relname OPERATOR(pg_catalog.=) $2::pg_catalog.name
   AND ` + versionTableOwn + `
   AND a.attname OPERATOR(pg_catalog.=) $3::pg_catalog.name
   AND a.atttypid OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype)`
	// sqlVersionTableOwn is whether the version table named $1, when there
	// is one, is the migrating role's own (versionTableOwn); no row when
	// there is none yet.
	sqlVersionTableOwn = `SELECT ` + versionTableOwn + ` FROM pg_catalog.pg_class c
 WHERE c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1::pg_catalog.text)::pg_catalog.oid`
	// sqlVersionTableMine is whether the version table named $1, when there
	// is one, is a table the migrating role owns, whatever else is on it; no
	// row when there is none yet.
	sqlVersionTableMine = `SELECT pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) '` + pgschema.RelkindTable + `' FROM pg_catalog.pg_class c
 WHERE c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1::pg_catalog.text)::pg_catalog.oid`
)

// versionTableOwn is pgschema.VersionTableOwn, which the version guard
// checks too.
const versionTableOwn = pgschema.VersionTableOwn

// A run that finds the lock held asks again after lockRetryFirst, the pause
// doubling up to lockRetryMax: between asks it runs no statement, so it holds
// no snapshot a concurrent index build waits on.
const (
	lockRetryFirst = 10 * time.Millisecond
	lockRetryMax   = time.Second
)

// errVersionType is Run finding the version column of a type other than
// the catalog's int4 or a domain over it, which it neither reads nor
// converts: either would run that type's own code
// (pgschema.SQLStateVersionType).
var errVersionType = fmt.Errorf("%w: migrate: the version column is of a type other than pg_catalog.int4", limes.ErrInvalidConfig)

// errVersionLost is Run finding the version table empty beside a built
// store, or emptied while a step ran: the version was lost, and recording
// one would run the migrations already applied again.
var errVersionLost = fmt.Errorf("%w: migrate: the version table holds no version, although the store is built", limes.ErrInvalidConfig)

// errNotLogged is Run finding a table or sequence of the store unlogged:
// crash recovery and a failover empty one, which would verify capabilities
// revoked before it and reset what the store counts.
var errNotLogged = fmt.Errorf("%w: migrate: a table or sequence of the store is unlogged", limes.ErrInvalidConfig)

// refuseUnlogged refuses a store whose schema holds an unlogged table or
// sequence (errNotLogged), naming each: only an owner can leave one so, a
// former one included, and the hand-over keeps it.
func refuseUnlogged(ctx context.Context, conn *pgx.Conn) error {
	var names *string
	if err := conn.QueryRow(ctx, pgschema.SQLUnlogged, schema, versionTableName).Scan(&names); err != nil {
		return fmt.Errorf("migrate: unlogged relations: %w", err)
	}
	if names != nil {
		return fmt.Errorf("%w: %s; %s", errNotLogged, *names, pgschema.NotLoggedRemedy)
	}
	return nil
}

// errVersionBusy is Run finding the version table locked by another
// session past the guard's lock timeout (pgschema.SQLStateVersionBusy), or
// past the same timeout when Run reads the version: a session holding it
// could otherwise hold every run off until its context ends.
var errVersionBusy = fmt.Errorf("%w: migrate: another session holds a lock on the version table", limes.ErrInvalidConfig)

// guardRefusal is err, from Setup or a step, as the error Run returns: the
// version guard's refusals of the version column's type (errVersionType) and
// of a schema or version table the role does not own (ErrSchemaOwner, which
// a step's guard finds when either changed owner after ownSchema), the
// refusal of a lost version (errVersionLost), that of a version table
// another session holds locked (errVersionBusy), and err itself otherwise.
func guardRefusal(err error) error {
	pgErr := (*pgconn.PgError)(nil)
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case pgschema.SQLStateVersionType:
		return errs.Errorf("%w: %w", errVersionType, err)
	case pgschema.SQLStateNotOwner:
		return errs.Errorf("%w: %w", ErrSchemaOwner, err)
	case pgschema.SQLStateVersionLost:
		return errs.Errorf("%w: %w", errVersionLost, err)
	case pgschema.SQLStateVersionBusy:
		return errs.Errorf("%w: %w", errVersionBusy, err)
	}
	return err
}

// unlockTimeout bounds releasing the lock after a run, which goes ahead when
// the caller's context is done: a session that keeps it would hold every
// other run off.
const unlockTimeout = restoreScopeTimeout

// errSchemaAhead is Run finding the schema at a later version than the
// package's: a later pgstore migrated it, and this one has nothing to run.
var errSchemaAhead = fmt.Errorf("%w: migrate: the schema is at a later version than this package", limes.ErrInvalidConfig)

// runSteps applies the steps the schema has not had, in order, under the
// migration lock: each transactional step in a transaction of its own, each
// other step a statement at a time, as a tool applies them. A schema already
// at the last step is left without taking the lock; nothing is created,
// and no table of a schema not known to be the migrating role's is read,
// before it is held.
func runSteps(ctx context.Context, conn *pgx.Conn, steps []ddl.Step, roles []string) (err error) {
	v, ok, err := schemaVersion(ctx, conn)
	if err != nil {
		return err
	}
	if ok && v == len(steps) {
		return nil
	}
	if err := takeLock(ctx, conn); err != nil {
		return fmt.Errorf("take the migration lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		if _, uerr := conn.Exec(unlockCtx, sqlUnlock, migrationLock); uerr != nil {
			_ = conn.Close(unlockCtx)
			err = errors.Join(err, fmt.Errorf("release the migration lock, connection closed: %w", uerr))
		}
	}()
	if err := ownSchema(ctx, conn, roles); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, ddl.Setup()); err != nil {
		return guardRefusal(fmt.Errorf("set up the version: %w", err))
	}
	if v, err = readVersion(ctx, conn); err != nil {
		return fmt.Errorf("read the version: %w", err)
	}
	if v > len(steps) {
		return fmt.Errorf("%w: at %d, this package's last is %d", errSchemaAhead, v, len(steps))
	}
	for _, s := range steps[v:] {
		if err := applyStep(ctx, conn, s); err != nil {
			return guardRefusal(fmt.Errorf("%s: %w", s.Name, err))
		}
	}
	return nil
}

// takeLock takes the migration lock, asking again after a pause while
// another session holds it, until ctx ends.
func takeLock(ctx context.Context, conn *pgx.Conn) error {
	pause := lockRetryFirst
	for {
		var held bool
		if err := conn.QueryRow(ctx, sqlTryLock, migrationLock).Scan(&held); err != nil {
			return err
		}
		if held {
			return nil
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return lockHolders(ctx, conn, ctx.Err())
		case <-timer.C:
		}
		pause = min(2*pause, lockRetryMax)
	}
}

// lockHolders is err, from a wait for the migration lock that ended with
// ctx, with what holds the lock named: a session, by its backend, role and
// application — any role that can connect can take the key, and one that
// keeps it holds every run off — or a prepared transaction, by its global
// ID, owner and when it was prepared, which holds it with no session until
// it is committed or rolled back, named first; past lockHoldersNamed, it
// says how many more there are. Each name is quoted in Go, so no control
// character a role or a transaction ID carries reaches the error as it is.
// A failure to look them up leaves err as it is.
func lockHolders(ctx context.Context, conn *pgx.Conn, err error) error {
	lookCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
	defer cancel()
	rows, qerr := conn.Query(lookCtx, sqlLockHolders, migrationLock)
	if qerr != nil {
		return err
	}
	holders, qerr := pgx.CollectRows(rows, pgx.RowToStructByPos[holderRow])
	if qerr != nil || len(holders) == 0 {
		return err
	}
	names := make([]string, len(holders))
	prepared := false
	for i, h := range holders {
		names[i] = h.String()
		prepared = prepared || h.GID.Valid
	}
	msg := fmt.Errorf("%w; held by %s", err, strings.Join(names, ", "))
	if more := holders[0].Total - int64(len(holders)); more > 0 {
		msg = fmt.Errorf("%w, and %d more", msg, more)
	}
	if prepared {
		return fmt.Errorf("%w; %s", msg, preparedHolderRemedy)
	}
	return msg
}

// preparedHolderRemedy is what to do about a prepared transaction holding
// the migration lock.
const preparedHolderRemedy = "a prepared transaction holds it until its owner or a superuser ends it " +
	"with ROLLBACK PREPARED (or COMMIT PREPARED) and its global ID, in this database"

// holderRow is one row of sqlLockHolders: a session's backend, role and
// application, or, where PID is NULL, a prepared transaction's global ID,
// owner and the time it was prepared.
type holderRow struct {
	PID         pgtype.Int4
	User        pgtype.Text
	Application pgtype.Text
	GID         pgtype.Text
	Owner       pgtype.Text
	Prepared    pgtype.Timestamptz
	// Total is how many hold the lock, those past lockHoldersNamed
	// included.
	Total int64
}

// String names h as a run's error does, each name quoted.
func (h holderRow) String() string {
	if h.GID.Valid {
		return fmt.Sprintf("prepared transaction %q (owner %q, prepared %s)", h.GID.String, h.Owner.String, h.Prepared.Time.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("pid %d (user %q, application %q)", h.PID.Int32, h.User.String, h.Application.String)
}

// advisoryLockType and advisoryInt8Key are pg_locks.locktype of an advisory
// lock and its objsubid when taken on one int8 key, which pg_locks splits
// into classid, its high 32 bits, and objid, its low ones.
const (
	advisoryLockType = "advisory"
	// transactionIDLockType is pg_locks.locktype of the lock a transaction
	// holds on its own ID, a prepared one's included.
	transactionIDLockType = "transactionid"
	advisoryInt8Key       = "1"
	advisoryKeyShift      = "32"
	// lockHoldersNamed is how many holders an error names at most: one
	// session holds the key alone, but sessions may share it.
	lockHoldersNamed = "8"
)

// sqlLockHolders reads what holds the advisory lock on key $1 in this
// database, where advisory locks are scoped, pg_locks showing every
// database's: a session's backend, the role it connected as and its
// application, or, for a lock with no backend, the prepared transaction
// holding it, found through the lock on its own transaction ID, which it
// shares a virtual transaction with; and how many hold it in all. A prepared
// transaction comes first: no session view shows it, and the sessions
// sharing the key, which any role that can connect may open, must not push
// it past the limit.
const sqlLockHolders = `SELECT l.pid, a.usename::pg_catalog.text, a.application_name, p.gid, p.owner::pg_catalog.text, p.prepared,
       pg_catalog.count(*) OVER ()
  FROM pg_catalog.pg_locks l
  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid OPERATOR(pg_catalog.=) l.pid
  LEFT JOIN pg_catalog.pg_locks x ON l.pid IS NULL AND x.pid IS NULL
    AND x.locktype OPERATOR(pg_catalog.=) '` + transactionIDLockType + `'
    AND x.virtualtransaction OPERATOR(pg_catalog.=) l.virtualtransaction
  LEFT JOIN pg_catalog.pg_prepared_xacts p ON p.transaction OPERATOR(pg_catalog.=) x.transactionid
 WHERE l.locktype OPERATOR(pg_catalog.=) '` + advisoryLockType + `' AND l.granted
   AND l.database OPERATOR(pg_catalog.=) (SELECT d.oid FROM pg_catalog.pg_database d
     WHERE d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database())
   AND l.objsubid OPERATOR(pg_catalog.=) ` + advisoryInt8Key + `
   AND ((l.classid::pg_catalog.int8 OPERATOR(pg_catalog.<<) ` + advisoryKeyShift + `) OPERATOR(pg_catalog.|) l.objid::pg_catalog.int8) OPERATOR(pg_catalog.=) $1::pg_catalog.int8
 ORDER BY l.pid NULLS FIRST, p.gid LIMIT ` + lockHoldersNamed

// schemaVersion is the schema's version, and whether there is one to read
// before the lock (sqlVersionReadable). The errors it returns are
// errVersionBusy and errVersionRows; any other failure to read leaves the version to the run
// under the lock.
func schemaVersion(ctx context.Context, conn *pgx.Conn) (int, bool, error) {
	var readable bool
	scanned := conn.QueryRow(ctx, sqlVersionReadable, schema, versionTableName, pgschema.VersionColumn).Scan(&readable) == nil
	if !scanned || !readable {
		return 0, false, nil
	}
	v, err := readVersion(ctx, conn)
	if errors.Is(err, errVersionBusy) || errors.Is(err, errVersionRows) {
		return 0, false, err
	}
	return v, err == nil, nil
}

// versionBusy is err as errVersionBusy, with what to do about it, when it
// is a wait for the version table's lock that ran past
// pgschema.VersionLockTimeout, and err itself otherwise.
func versionBusy(err error) error {
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == pgerrcode.LockNotAvailable {
		return errs.Errorf("%w: %s %s; %s: %w", errVersionBusy, versionTable, pgschema.VersionBusyMessage, pgschema.VersionBusyRemedy, err)
	}
	return err
}

// readVersion reads the version waiting for the table's lock no longer
// than pgschema.VersionLockTimeout, as the guard does, in a transaction of
// its own that puts the session's lock_timeout back as it ends; a lock held
// past it is errVersionBusy, and more than one version row errVersionRows.
func readVersion(ctx context.Context, conn *pgx.Conn) (int, error) {
	var v, rows int
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlSetLocal, pgschema.SettingLockTimeout, pgschema.VersionLockTimeout); err != nil {
			return err
		}
		return tx.QueryRow(ctx, sqlReadVersion).Scan(&v, &rows)
	})
	if err != nil {
		return 0, versionBusy(err)
	}
	if rows != 1 {
		return 0, fmt.Errorf("%w: %s %s (%d); %s", errVersionRows, versionTable, pgschema.VersionRowsMessage, rows, pgschema.VersionRowsRemedy)
	}
	return v, nil
}

// errVersionRows is Run finding the version table holding more than one
// version: no row can be told for the store's.
var errVersionRows = fmt.Errorf("%w: migrate: the version table holds more than one version", limes.ErrInvalidConfig)

// applyStep runs s as a tool does: SQL in a transaction of its own, or
// Statements one at a time outside any.
func applyStep(ctx context.Context, conn *pgx.Conn, s ddl.Step) error {
	if s.InTransaction {
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, s.SQL())
			return err
		})
	}
	for _, stmt := range s.Statements() {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// sqlSetSession sets a setting for the rest of the session, and
// sqlSettingNow reads one, empty when unset.
// sqlSetLocal sets one for the rest of the transaction.
const (
	sqlSetSession = `SELECT pg_catalog.set_config($1, $2, false)`
	sqlSetLocal   = `SELECT pg_catalog.set_config($1, $2, true)`
	sqlSettingNow = `SELECT coalesce(pg_catalog.current_setting($1, true), '')`
)

// restoreScopeTimeout bounds putting the session's scope back after a run,
// which goes ahead when the caller's context is done: the connection is the
// caller's, and a pool would hand it on still scoped to every tenant.
const restoreScopeTimeout = 5 * time.Second

// migrateAllTenants runs the migrations (run) scoped to every tenant, to read
// and write: row-level security binds the owner (010_force_row_security.sql),
// so a migration that moves data would otherwise see no row and change none
// without a word. The session's own value comes back after, so a consumer's
// migration run on the same connection keeps what it set — even when ctx
// ends during the run. When it cannot come back, the connection is closed
// rather than left scoped to every tenant.
func migrateAllTenants(ctx context.Context, conn *pgx.Conn, run func(context.Context) error) error {
	return withSetting(ctx, conn, pgschema.SettingAllTenants, pgschema.SettingAllTenantsOn, "scope to every tenant", func() error {
		if err := run(ctx); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		return nil
	})
}

// withSetting runs fn with conn's session setting name at value, and puts
// the session's own value back after, even when ctx ends during fn: the
// connection is the caller's, and a pool would hand it on still set. When
// it cannot come back, the connection is closed rather than left so. what
// names the change in the errors.
func withSetting(ctx context.Context, conn *pgx.Conn, name, value, what string, fn func() error) (err error) {
	var before string
	if err := conn.QueryRow(ctx, sqlSettingNow, name).Scan(&before); err != nil {
		return fmt.Errorf("migrate: %s: read %s: %w", what, name, err)
	}
	if _, err := conn.Exec(ctx, sqlSetSession, name, value); err != nil {
		return fmt.Errorf("migrate: %s: %w", what, err)
	}
	defer func() {
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreScopeTimeout)
		defer cancel()
		if _, rerr := conn.Exec(restoreCtx, sqlSetSession, name, before); rerr != nil {
			_ = conn.Close(restoreCtx)
			err = errors.Join(err, fmt.Errorf("migrate: restore %s, connection closed: %w", name, rerr))
		}
	}()
	return fn()
}

// ErrSchemaOwner is Run finding the store's schema or its version table
// owned by another role than the one it runs as, or the version table not
// as Setup made it: in its shape, or in what other roles hold on it.
var ErrSchemaOwner = fmt.Errorf("%w: migrate: the store's schema is another role's, or not as Setup made it", limes.ErrInvalidConfig)

// sqlSchemaOwned is whether the role migrating owns the schema named $1.
const sqlSchemaOwned = `SELECT pg_get_userbyid(nspowner) = current_user FROM pg_namespace WHERE nspname = $1`

// Grants are the statements that give each runtime role what the stores
// need of the schema (Options.RuntimeRoles), for a consumer that applies
// Steps with a tool of its own: ddl.Grants.
func Grants(roles []string) ([]string, error) {
	stmts, err := ddl.Grants(roles)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return stmts, nil
}

// grant runs Grants in one transaction, so a role is granted everything or
// nothing.
func grant(ctx context.Context, conn *pgx.Conn, roles []string) error {
	stmts, err := Grants(roles)
	if err != nil || len(stmts) == 0 {
		return err
	}
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, stmt := range stmts {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("migrate: grant: %w", err)
	}
	return nil
}

// Step is one migration as a consumer's own migration tool applies it, as
// ddl.Step is, which a program that vendors the SQL imports alone.
type Step struct {
	// Version is the schema's version once the step has run, numbered from
	// one without a gap.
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

// SQL is ddl.Step.SQL: what a tool applies for a transactional step.
func (s Step) SQL() string { return ddl.Step(s).SQL() }

// Statements is ddl.Step.Statements: the step as a tool sends it.
func (s Step) Statements() []string { return ddl.Step(s).Statements() }

// Setup is the SQL a consumer's tool runs once, before the first Step:
// ddl.Setup.
func Setup() string { return ddl.Setup() }

// Steps are the migrations Run runs, in order, for a consumer's own
// migration tool to apply: ddl.Steps.
func Steps() ([]Step, error) {
	steps, err := ddl.Steps()
	if err != nil {
		return nil, err
	}
	out := make([]Step, len(steps))
	for i, s := range steps {
		out[i] = Step(s)
	}
	return out, nil
}
