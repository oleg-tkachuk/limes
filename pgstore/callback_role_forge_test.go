package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/oleg-tkachuk/limes/meter"
)

// sqlForgeCallbackRole sets the setting the store once kept the role a
// callback found in to the role the session has now.
const sqlForgeCallbackRole = `SELECT pg_catalog.set_config('limes.callback_role', pg_catalog.current_setting('role'), true)`

// The SQL a callback sets the session's role with and then rewrites what
// the store could have read the role it found from.
var roleThenForge = map[string]string{
	"SET ROLE":       sqlSetRole,
	"SET LOCAL ROLE": `SET LOCAL ROLE ` + appUser,
}

// A callback that sets the session's role is refused however it rewrites
// the transaction's settings after: the role the store compares with is the
// one it read before the callback ran, not a setting the callback can
// write. On every DB kind and every call, the call is refused and rolled
// back, and no pooled connection keeps the role.
func TestACallbackForgingItsRoleIsRefused(t *testing.T) {
	for _, d := range cancelDBs {
		for name, sql := range roleThenForge {
			for _, c := range callbackCalls {
				t.Run(d.name+"/"+name+"/"+c.name, func(t *testing.T) {
					f := fixtureOn(t, newTenantFixture(t), d.of(t, app))
					ctx := WithTenant(t.Context(), f.mine)
					err := c.run(t, f, ctx, func(ctx context.Context) error {
						tx, _ := TxFrom(ctx)
						for _, stmt := range []string{sql, sqlForgeCallbackRole} {
							if _, err := tx.Exec(ctx, stmt); err != nil {
								return err
							}
						}
						return nil
					})
					if !errors.Is(err, ErrChargeTransaction) || errors.Is(err, meter.ErrOutcomeUnknown) {
						t.Errorf("err = %v, want ErrChargeTransaction, the outcome known", err)
					}
					checkPoolSetsNoRole(t, "a callback that forged its role")
				})
			}
		}
	}
}
