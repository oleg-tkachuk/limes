package pgstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"uuid"

	"github.com/oleg-tkachuk/limes/meter"
)

// A violation of the store's own key is a conflict that changed nothing —
// unless the call's outcome is unknown already, a callback having committed
// the call and then met it, which says more than the conflict and stays.
func TestAKeyConflictKeepsAnUnknownOutcome(t *testing.T) {
	violation := func(key uniqueKey) error {
		return &pgconn.PgError{Code: uniqueViolation, SchemaName: schema, TableName: key.table, ConstraintName: key.constraint}
	}
	unknown := func(err error) error {
		return fmt.Errorf("%w: %w: %w", meter.ErrOutcomeUnknown, ErrChargeTransaction, deadlockOutside{err})
	}
	id := uuid.New()
	for name, tc := range map[string]struct {
		err      error
		conflict func(error) error
		want     error
	}{
		"a hold's key":                    {violation(settledHoldKey), func(err error) error { return settledKeyConflict(err, id) }, meter.ErrReserveConflict},
		"a hold's key, outcome unknown":   {unknown(violation(settledHoldKey)), func(err error) error { return settledKeyConflict(err, id) }, meter.ErrOutcomeUnknown},
		"a bump's key":                    {violation(bumpKey), func(err error) error { return bumpKeyConflict(err, "ref") }, meter.ErrExternalRefConflict},
		"a bump's key, outcome unknown":   {unknown(violation(bumpKey)), func(err error) error { return bumpKeyConflict(err, "ref") }, meter.ErrOutcomeUnknown},
		"a refund's key":                  {violation(refundKey), func(err error) error { return refundKeyConflict(err, id) }, meter.ErrRefundConflict},
		"a refund's key, outcome unknown": {unknown(violation(refundKey)), func(err error) error { return refundKeyConflict(err, id) }, meter.ErrOutcomeUnknown},
	} {
		got := tc.conflict(tc.err)
		if !errors.Is(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		if errors.Is(tc.want, meter.ErrOutcomeUnknown) && !errors.Is(got, ErrChargeTransaction) {
			t.Errorf("%s: %v, want the unknown outcome kept as it was", name, got)
		}
	}
}
