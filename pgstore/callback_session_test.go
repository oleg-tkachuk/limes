package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// leftTimeout is a statement_timeout a callback sets for the session after
// ending the call's transaction, where no ROLLBACK of the store's undoes it.
const leftTimeout = "1234ms"

// sqlLeaveTimeout is what a callback sends, one statement at a time: it
// ends the call's transaction, sets leftTimeout for the session outside
// any transaction, and begins another.
var sqlLeaveTimeout = []string{`COMMIT`, `SET statement_timeout = '` + leftTimeout + `'`, `BEGIN`}

const (
	// sqlStatementTimeout reads the session's statement_timeout.
	sqlStatementTimeout = `SELECT pg_catalog.current_setting('statement_timeout')`
)

// checkPoolKeepsNoTimeout holds every connection of the store's pool at
// once and checks that none has leftTimeout, after what.
func checkPoolKeepsNoTimeout(t *testing.T, after string) {
	t.Helper()
	var conns []*pgxpool.Conn
	defer func() {
		for _, c := range conns {
			c.Release()
		}
	}()
	for range appPoolConns {
		c, err := app.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var timeout string
		if err := c.QueryRow(t.Context(), sqlStatementTimeout).Scan(&timeout); err != nil {
			t.Fatal(err)
		}
		if timeout == leftTimeout {
			t.Errorf("a pooled connection's statement_timeout after %s = %q, the callback's", after, timeout)
		}
	}
}

// A callback that ends the call's transaction with SQL of its own can leave
// anything set for the session — a timeout, a search path, a setting the
// policies read — where no ROLLBACK reaches: the connection is closed
// rather than given back, whatever the callback returns.
func TestACallbackEndingItsTransactionLeavesNothingOnThePool(t *testing.T) {
	for _, returned := range []string{returnsItsError, returnsNil} {
		for _, c := range callbackCalls {
			t.Run(returned+"/"+c.name, func(t *testing.T) {
				f := newTenantFixture(t)
				ctx := WithTenant(t.Context(), f.mine)
				_ = c.run(t, f, ctx, func(ctx context.Context) error {
					tx, _ := TxFrom(ctx)
					for _, q := range sqlLeaveTimeout {
						if _, err := tx.Exec(ctx, q); err != nil {
							return err
						}
					}
					if returned == returnsNil {
						return nil
					}
					return errConsumer
				})
				checkPoolKeepsNoTimeout(t, c.name+" whose callback ended its transaction")
			})
		}
	}
}
