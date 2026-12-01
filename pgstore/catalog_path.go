package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
)

// The store's own statements resolve the catalog's operators, functions and
// types whatever search path the deployment gives its role: every
// transaction it runs pins search_path, local to the transaction, to the
// catalog alone (pinnedSearchPath) once the consumer's Scope has run, and
// gives the consumer's path back around the consumer's own code that runs
// in it — a callback, CheckTenant, CheckScope — pinning it again after.
// A schema another role can create in, anywhere on the consumer's path,
// then holds nothing a store statement calls: neither a same-named
// operator or function listed before pg_catalog nor a more exact overload
// of a polymorphic one (unnest(uuid[]) over unnest(anyarray)) listed after.
// The pin runs in a round trip of its own, before any store statement is
// prepared (deferTx.heldFirst): pgx prepares every new statement of a batch
// before it executes any, and PostgreSQL fixes a prepared statement's
// parameter types when it parses it, so a statement batched with the pin
// would take its types — a domain named text or uuid — from the path the
// pin replaces. Store SQL names its types in full besides. Statements
// that run where the pin may not hold — after a callback, or outside a store
// transaction — name the catalog's in full instead.

// settingSearchPath is the run-time parameter the search path is.
const settingSearchPath = pgschema.SettingSearchPath

// settingConsumerPath keeps the consumer's search path, local to the
// transaction, while the store's is pinned.
const settingConsumerPath = "limes.consumer_search_path"

// pinnedSearchPath is the search path the store's statements run under:
// the catalog, and the session's temporary schema last, so that no
// temporary table stands in for a relation either. A variable so that the
// package's tests can put their clock schema before pg_catalog
// (db_clock_test.go); nothing else sets it.
var pinnedSearchPath = pgschema.PinnedSearchPath

const (
	// sqlPinSearchPath keeps the search path in force as the consumer's
	// and pins the store's ($1).
	sqlPinSearchPath = `SELECT pg_catalog.set_config('` + settingConsumerPath + `', pg_catalog.current_setting('` + settingSearchPath + `'), true),
       pg_catalog.set_config('` + settingSearchPath + `', $1, true)`

	// sqlRestoreSearchPath gives the consumer's search path back.
	sqlRestoreSearchPath = `SELECT pg_catalog.set_config('` + settingSearchPath + `', pg_catalog.current_setting('` + settingConsumerPath + `'), true)`
)

// pinSearchPath is sqlPinSearchPath as a statement held back for the
// transaction's next batch.
func pinSearchPath() heldStmt {
	return heldStmt{sql: sqlPinSearchPath, args: []any{pinnedSearchPath}}
}

// restoreSearchPath is sqlRestoreSearchPath as a statement held back for
// the transaction's next batch.
func restoreSearchPath() heldStmt {
	return heldStmt{sql: sqlRestoreSearchPath}
}

// asConsumer runs hook, the consumer's code, on tx under the consumer's
// search path, and pins the store's again after it. The path is given back
// in a batch of its own before the hook's first statement, which is then
// prepared under it, and the pin again in one of its own before the store's
// next statement (deferTx.heldFirst). A hook that sends nothing costs
// nothing: the restore and the pin go out with what else is held.
func asConsumer(tx pgx.Tx, hook func() error) error {
	d, ok := tx.(*deferTx)
	if !ok {
		return hook()
	}
	d.held = append(d.held, restoreSearchPath())
	d.heldFirst = true
	err := hook()
	d.held = append(d.held, pinSearchPath())
	d.heldFirst = true
	return err
}

// execPinned runs sqlPinSearchPath, then sql, as the first statements of
// tx, a transaction the store begins outside conn.runTx, each in a round trip
// of its own: sql is prepared only once the pin holds, so it and every
// statement after it resolve the catalog's names whatever the session's
// path.
func execPinned(ctx context.Context, tx pgx.Tx, sql string, args ...any) (pgconn.CommandTag, error) {
	if _, err := tx.Exec(ctx, sqlPinSearchPath, pinnedSearchPath); err != nil {
		return pgconn.CommandTag{}, err
	}
	return tx.Exec(ctx, sql, args...)
}
