package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleg-tkachuk/limes/meter"
)

// connlessDB is a DB of one's own whose transactions name no connection
// (Tx.Conn nil), as a wrapper over a driver of its own may.
type connlessDB struct{ pool *pgxpool.Pool }

func (d connlessDB) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := d.pool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return connlessTx{tx}, nil
}

func (d connlessDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return d.pool.QueryRow(ctx, sql, args...)
}

// connlessTx is a transaction that names no connection.
type connlessTx struct{ pgx.Tx }

func (connlessTx) Conn() *pgx.Conn { return nil }

// A callback over a transaction that names no connection is answered as on
// any other: its own failure, or the call counted, with no panic while the
// tenant's locks are held — the transaction's status is read through it.
func TestACallbackOnATransactionWithNoConnection(t *testing.T) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	usage, err := NewUsageStore(Config{DB: connlessDB{app}, Now: f.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	subject := meterSubject(f.child.ID, f.mine)
	failing := func(context.Context, meter.Charged) error { return errConsumer }
	if _, err := usage.Charge(ctx, meter.ChargeRequest{Subject: subject, Amount: 1}, failing); !errors.Is(err, errConsumer) || errors.Is(err, meter.ErrOutcomeUnknown) {
		t.Errorf("a charge whose callback failed: err = %v, want its failure alone", err)
	}
	if _, err := usage.Charge(ctx, meter.ChargeRequest{Subject: subject, Amount: 1}, func(context.Context, meter.Charged) error { return nil }); err != nil {
		t.Errorf("a charge whose callback succeeded: %v", err)
	}
}
