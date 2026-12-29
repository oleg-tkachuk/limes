package pgstore

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// beforeStatement is a tracer that runs hook once, before the first
// statement holding text: a call can be made to meet another's inside its
// own transaction.
type beforeStatement struct {
	text  string
	hook  func()
	fired atomic.Bool
}

func (b *beforeStatement) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.Contains(d.SQL, b.text) && b.fired.CompareAndSwap(false, true) {
		b.hook()
	}
	return ctx
}

func (*beforeStatement) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// tracedStore is a usage store over a pool of its own, as appUser, whose
// statements b meets.
func tracedStore(t *testing.T, b *beforeStatement) *UsageStore {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.User, cfg.ConnConfig.Password = appUser, appPassword
	cfg.ConnConfig.Tracer = b
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s, err := NewUsageStore(Config{DB: pool})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The amounts the renewal races lease, and what the two add up to.
const (
	renewFirst  = limes.Nanos(30)
	renewSecond = limes.Nanos(20)
	renewBoth   = renewFirst + renewSecond
)

// expiredLease opens a lease of renewFirst on f.a and puts its end in the
// past.
func (f *settleRaceFixture) expiredLease(t *testing.T) {
	t.Helper()
	if _, err := f.other.Lease(f.ctx, meter.LeaseRequest{Subject: f.a, Amount: renewFirst}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(t.Context(), `UPDATE limes.usage SET lease_expires = now() - interval '1 minute' WHERE capability_id = $1`, f.a.CapabilityID()); err != nil {
		t.Fatal(err)
	}
}

// txSettleDue is ReleaseExpired's settlement of the first due lease, after
// its release of the holds and its read of the leases due.
const txSettleDue = 3

// A lease renewed after ReleaseExpired read it as due stays open: only the
// one that expired is ReleaseExpired's to settle.
func TestReleaseExpiredLeavesALeaseRenewedMeanwhile(t *testing.T) {
	f := newSettleRaceFixture(t)
	f.expiredLease(t)
	var renewed meter.Lease
	f.db.at = txSettleDue
	f.db.hook = func() {
		var err error
		if renewed, err = f.other.Lease(f.ctx, meter.LeaseRequest{Subject: f.a, Amount: renewSecond}); err != nil {
			t.Errorf("Lease in the window: %v", err)
		}
	}
	res, err := f.hooked.ReleaseExpired(f.ctx, meter.ReleaseExpiredRequest{})
	f.mustHaveMet(t)
	if err != nil || res.SettledLeases != 0 {
		t.Errorf("ReleaseExpired = %+v, %v; want no lease settled", res, err)
	}
	if l, err := f.other.GetLease(f.ctx, f.a.CapabilityID()); err != nil || l.ID != renewed.ID || l.Amount != renewSecond {
		t.Errorf("the renewed lease = %+v, %v; want %s open", l, err, renewed.ID)
	}
}

// txSettleStale is a Lease's settlement of the capability's expired one,
// after the transaction that found it.
const txSettleStale = 2

// Of two calls renewing one expired lease, the second tops up what the
// first opened rather than settling it.
func TestASecondRenewalTopsUpTheFirst(t *testing.T) {
	f := newSettleRaceFixture(t)
	f.expiredLease(t)
	f.db.at = txSettleStale
	f.db.hook = func() {
		if _, err := f.other.Lease(f.ctx, meter.LeaseRequest{Subject: f.a, Amount: renewFirst}); err != nil {
			t.Errorf("the first renewal: %v", err)
		}
	}
	l, err := f.hooked.Lease(f.ctx, meter.LeaseRequest{Subject: f.a, Amount: renewSecond})
	f.mustHaveMet(t)
	if err != nil || l.Amount != renewBoth {
		t.Errorf("the second renewal = %+v, %v; want %v held", l, err, renewBoth)
	}
}

// A hold that commits after DeleteUsage listed the capability's holds is
// released with the others: left behind, its release later would take
// another hold's amount off the restarted counters.
func TestDeleteUsageReleasesAHoldMadeMeanwhile(t *testing.T) {
	f := newSettleRaceFixture(t)
	if _, err := f.other.Bump(f.ctx, meter.BumpRequest{Subject: f.a}, nil); err != nil {
		t.Fatal(err)
	}
	var held meter.Reservation
	met := &beforeStatement{text: sqlDeleteUsage, hook: func() {
		var err error
		if held, err = f.other.Reserve(f.ctx, meter.ReserveRequest{Subject: f.a, Amount: settleRaceCeiling}); err != nil {
			t.Errorf("Reserve in the window: %v", err)
		}
	}}
	if err := tracedStore(t, met).DeleteUsage(f.ctx, meter.DeleteUsageRequest{CapabilityID: f.a.CapabilityID()}); err != nil {
		t.Fatalf("DeleteUsage: %v", err)
	}
	if !met.fired.Load() {
		t.Fatal("DeleteUsage never deleted the counters")
	}
	if r, err := f.other.GetReservation(f.ctx, held.ID); !errors.Is(err, meter.ErrReservationNotFound) {
		t.Errorf("the hold outlived the counters: %+v, %v", r, err)
	}
	if b, err := f.other.GetTenantBudget(f.ctx, f.tenant); err != nil || b.ReservedAmount != 0 {
		t.Errorf("the tenant = %+v, %v; want nothing held", b, err)
	}
}

// foldWait is long enough for a ReleaseExpired started beside a call to
// reach the locks that call holds, or to finish.
const foldWait = 300 * time.Millisecond

// foldRace opens a lease on f.a and an expired hold on a capability of
// another chain, at a tenant with no ceiling whose every stripe is written,
// as a pool of many connections leaves them; and returns the tenant's
// version, and a hook that starts ReleaseExpired, with its answer.
func foldRace(t *testing.T, f *settleRaceFixture) (version int64, hook func(), released chan error) {
	t.Helper()
	b, err := f.other.SetTenantBudget(f.ctx, meter.SetTenantBudgetRequest{
		TenantID: f.tenant, Ceiling: limes.BudgetCeiling{Unlimited: true, UnitCode: testUnit}, ExpectedVersion: f.version,
	})
	if err != nil {
		t.Fatal(err)
	}
	records, err := NewStore(Config{DB: app, CheckTenant: checkTenant})
	if err != nil {
		t.Fatal(err)
	}
	apart := limes.Capability{
		ID: uuid.New(), ExpiresAt: time.Now().Add(time.Hour).Truncate(time.Second),
		Subject: limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: f.tenant, Subject: "apart"},
		Caveats: limes.Caveats{Ops: []limes.Op{limes.OpGet}, Budget: limes.BudgetCeiling{Unlimited: true, UnitCode: testUnit}},
	}
	if err := records.Insert(f.ctx, limes.InsertRequest{Capability: apart}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.other.Reserve(f.ctx, meter.ReserveRequest{Subject: meterSubject(apart.ID, f.tenant), Amount: renewFirst}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.other.Lease(f.ctx, meter.LeaseRequest{Subject: f.a, Amount: renewSecond}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`UPDATE limes.reservations SET expires_at = now() - interval '1 minute' WHERE tenant_id = $1`,
		`INSERT INTO limes.tenant_budget_stripes (tenant_id, stripe, period, spent, reserved, updated_at)
SELECT $1, n, 0, 0, 0, now() FROM generate_series(0, 63) n ON CONFLICT DO NOTHING`,
	} {
		if _, err := owner.Exec(t.Context(), sql, f.tenant); err != nil {
			t.Fatal(err)
		}
	}
	released = make(chan error, 1)
	return b.ResourceVersion, func() {
		go func() {
			_, err := f.other.ReleaseExpired(f.ctx, meter.ReleaseExpiredRequest{})
			released <- err
		}()
		time.Sleep(foldWait)
	}, released
}

// deadlocks is how many deadlocks PostgreSQL has broken in the database.
func deadlocks(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := owner.QueryRow(t.Context(), `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A call that settles leases folds the tenant's stripes once and writes
// none after, so a ReleaseExpired folding them at any point of it waits for
// it rather than deadlocking with it. Each case meets the call right after
// its settlement.
func TestSettlingLeasesDoesNotDeadlockWithAFold(t *testing.T) {
	cases := []struct {
		name, before string
		call         func(f *settleRaceFixture, s *UsageStore, version int64) error
	}{
		{name: "SetTenantBudget", before: sqlCreateTenant, call: func(f *settleRaceFixture, s *UsageStore, version int64) error {
			_, err := s.SetTenantBudget(f.ctx, meter.SetTenantBudgetRequest{
				TenantID: f.tenant, Ceiling: limes.BudgetCeiling{Unlimited: true, UnitCode: testUnit}, ResetSpend: true, ExpectedVersion: version,
			})
			return err
		}},
		{name: "DeleteUsage", before: sqlDeleteUsage, call: func(f *settleRaceFixture, s *UsageStore, _ int64) error {
			return s.DeleteUsage(f.ctx, meter.DeleteUsageRequest{CapabilityID: f.a.CapabilityID()})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSettleRaceFixture(t)
			version, hook, released := foldRace(t, f)
			met := &beforeStatement{text: tc.before, hook: hook}
			was := deadlocks(t)
			err := tc.call(f, tracedStore(t, met), version)
			if !met.fired.Load() {
				t.Fatalf("the call never reached the race: %v", err)
			}
			if rerr := <-released; err != nil || rerr != nil {
				t.Errorf("the call = %v, ReleaseExpired beside it = %v; want both done", err, rerr)
			}
			if n := deadlocks(t); n != was {
				t.Errorf("PostgreSQL broke %d deadlocks", n-was)
			}
			if b, err := f.other.GetTenantBudget(f.ctx, f.tenant); err != nil || b.ReservedAmount != 0 {
				t.Errorf("the tenant = %+v, %v; want nothing held", b, err)
			}
		})
	}
}
