package pgstore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleg-tkachuk/limes/meter"
)

// sqlSetRole sets the session's role, not the transaction's: a SET a
// callback leaves would outlast the call on the pooled connection were
// the call to commit.
const sqlSetRole = `SET ROLE ` + appUser

// sqlRole reads the session's role setting.
const sqlRole = `SELECT current_setting('role')`

// roleNone is the role setting of a session that set none.
const roleNone = "none"

// A callback that sets the session's role is refused, the call rolled back
// with it, so the role does not outlast the call on the pooled connection:
// the next call on it would run as that role.
func TestTxFromRefusesACallbacksRole(t *testing.T) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	onCharged := func(ctx context.Context, _ meter.Charged) error {
		tx, _ := TxFrom(ctx)
		_, err := tx.Exec(ctx, sqlSetRole)
		return err
	}
	_, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, onCharged)
	if !errors.Is(err, ErrChargeTransaction) || errors.Is(err, meter.ErrOutcomeUnknown) {
		t.Errorf("a charge whose onCharged set the role: err = %v, want ErrChargeTransaction, the outcome known", err)
	}
	if u, err := f.usage.GetUsage(ctx, f.child.ID); err == nil && u.SpentAmount != 0 {
		t.Errorf("a refused charge spent %v", u.SpentAmount)
	}
	checkPoolSetsNoRole(t, "the refused charge")
}

// checkPoolSetsNoRole holds every connection of the store's pool at once
// and checks that none has set a role, after what.
func checkPoolSetsNoRole(t *testing.T, after string) {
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
		var role string
		if err := c.QueryRow(t.Context(), sqlRole).Scan(&role); err != nil {
			t.Fatal(err)
		}
		if role != roleNone {
			t.Errorf("a pooled connection's role after %s = %q, want %q", after, role, roleNone)
		}
	}
}

// errConsumer is a callback's own failure.
var errConsumer = errors.New("the consumer's own failure")

// The SQL a callback ends the call's transaction with around a SET ROLE of
// the session, which no ROLLBACK of the store's reaches.
var roleAroundItsOwnEnd = map[string]string{
	"SET ROLE, COMMIT":        sqlSetRole + `; COMMIT`,
	"COMMIT, SET ROLE":        `COMMIT; ` + sqlSetRole,
	"SET ROLE, COMMIT, BEGIN": sqlSetRole + `; COMMIT; BEGIN`,
}

// A callback that sets the session's role around a COMMIT of its own, where
// no ROLLBACK reaches it, fails the call, and the connection it ran on goes
// back to no pool under that role: closed instead. That holds whether the
// callback returns nil or an error of its own.
func TestTxFromKeepsNoRoleSetAroundTheCallbacksOwnEnd(t *testing.T) {
	for name, sql := range roleAroundItsOwnEnd {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, failing %v", name, fail), func(t *testing.T) {
				f := newTenantFixture(t)
				ctx := WithTenant(t.Context(), f.mine)
				onCharged := func(ctx context.Context, _ meter.Charged) error {
					tx, _ := TxFrom(ctx)
					if _, err := tx.Exec(ctx, sql); err != nil {
						return err
					}
					if fail {
						return errConsumer
					}
					return nil
				}
				_, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, onCharged)
				if err == nil {
					t.Error("a charge whose onCharged ended its transaction succeeded")
				}
				checkPoolSetsNoRole(t, "a charge whose onCharged set a role around its own COMMIT")
			})
		}
	}
}

// sqlSetLocalRole sets the role for the rest of the transaction, and
// sqlSetLocalRoleBack sets it back to none for the rest of it.
const (
	sqlSetLocalRole     = `SET LOCAL ROLE ` + appUser
	sqlSetLocalRoleBack = `SET LOCAL ROLE NONE`
)

// The store's statements after the callback run under the role the
// callback found: one that returns under another, set for the transaction
// alone (SET LOCAL ROLE) as much as for the session, is refused; one that
// sets the role for its own statements and back before it returns is not.
func TestTxFromRefusesACallbackReturningUnderALocalRole(t *testing.T) {
	for name, tc := range map[string]struct {
		sql     []string
		refused bool
	}{
		"left set":         {sql: []string{sqlSetLocalRole}, refused: true},
		"set back in time": {sql: []string{sqlSetLocalRole, sqlOne, sqlSetLocalRoleBack}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTenantFixture(t)
			ctx := WithTenant(t.Context(), f.mine)
			onCharged := func(ctx context.Context, _ meter.Charged) error {
				tx, _ := TxFrom(ctx)
				for _, q := range tc.sql {
					if _, err := tx.Exec(ctx, q); err != nil {
						return err
					}
				}
				return nil
			}
			_, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, onCharged)
			if tc.refused != errors.Is(err, ErrChargeTransaction) || (!tc.refused && err != nil) {
				t.Errorf("a charge whose onCharged's role was %s: err = %v, want refused %v", name, err, tc.refused)
			}
		})
	}
}

// A callback that sets the session's role and hides it behind SET LOCAL
// ROLE NONE passes the in-transaction check. On a lent connection the
// COMMIT sent in the call's last batch keeps the session's role, and the
// connection is closed rather than given back; on a DB of one's own the
// session's role is set back to the one it had before the call, the
// consumer's Scope setting one for the transaction or not. No later call on
// the pool runs as that role.
func TestTxFromKeepsNoSessionRoleMaskedByALocalOne(t *testing.T) {
	masked := func(ctx context.Context) error {
		tx, _ := TxFrom(ctx)
		for _, q := range []string{sqlSetRole, sqlSetLocalRoleBack} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	}
	for _, d := range cancelDBs {
		for scopeName, scope := range scopesSettingRoles {
			for _, c := range callbackCalls {
				t.Run(d.name+"/"+scopeName+"/"+c.name, func(t *testing.T) {
					app.Reset() // no role an earlier case left on the pool
					f := newTenantFixture(t)
					db := d.of(t, app)
					var err error
					if f.records, err = NewStore(Config{DB: db, Now: f.clock.Now, Scope: scope}); err != nil {
						t.Fatal(err)
					}
					if f.usage, err = NewUsageStore(Config{DB: db, Now: f.clock.Now, Scope: scope}); err != nil {
						t.Fatal(err)
					}
					ctx := WithTenant(t.Context(), f.mine)
					if err := c.run(t, f, ctx, masked); err != nil && !errors.Is(err, ErrChargeTransaction) {
						t.Errorf("%s whose callback masked a session role: err = %v", c.name, err)
					}
					checkPoolSetsNoRole(t, c.name+" whose callback masked a session role")
				})
			}
		}
	}
}

// scopesSettingRoles are Scopes the masked role is set back past: the
// default, and one that also sets a role for the transaction, which the
// session must not keep.
var scopesSettingRoles = map[string]func(context.Context, pgx.Tx) error{
	"the default Scope": ScopeFromContext,
	"a Scope setting a local role": func(ctx context.Context, tx pgx.Tx) error {
		if err := ScopeFromContext(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, sqlSetLocalRole)
		return err
	},
}
