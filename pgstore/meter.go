package pgstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// UsageStore implements meter.UsageStore, meter.CopyUsageReader,
// meter.Leaser, meter.MatchingReleaser, meter.TenantReservationLister,
// meter.TenantUsageEraser and meter.FeatureGate: request and spend counters, holds, the charges ledger and the tenant
// aggregates. It reads each capability's lineage and ceilings from the
// records a Store over the same database keeps.
//
// Every call locks what it changes in one order — holds by id, then the
// capabilities' counters by id, then the copies' by revocation id, then the
// tenant aggregate, then the ledger — so two calls never wait on each other
// in a cycle (lock_order_test.go; docs/adr/0018-fewer-round-trips-per-charge.md).
// onCharged, onBumped and onRefunded run on the call's own transaction,
// which TxFrom reads from the context each is handed.
//
// A call whose COMMIT left and whose answer did not come back — the
// connection failed or the context ended first — returns an error matching
// meter.ErrOutcomeUnknown, wrapping the cause: it may have committed. Bump,
// Charge, Reserve, Settle, Release, Refund and the leases' calls log it at
// WARN. One the database answered, or that sent nothing, never
// does. A keyed id (ChargeRequest.ExternalRef, BumpRequest.ExternalRef,
// ReserveRequest.ReservationID, RefundRequest.RefundID) makes the call safe
// to send again; refunds recorded under one are kept in limes.refunds,
// removed with their charge, and bumps in limes.bumps, removed by
// PurgeCharges past its retention, by DeleteUsage and by an erase.
type UsageStore struct {
	conn
}

// NewUsageStore returns a usage store over cfg.DB, whose schema migrate.Run
// created.
func NewUsageStore(cfg Config) (*UsageStore, error) {
	c, err := newConn(cfg)
	if err != nil {
		return nil, err
	}
	c.outcomes = true
	return &UsageStore{c}, nil
}

// ancestor is a capability above the one metered, with the ceilings its
// record carries.
type ancestor struct {
	id       uuid.UUID
	requests limes.RequestCeiling
	budget   limes.BudgetCeiling
	// copies is its quota of Biscuit copies; a record written before it was
	// kept has none, the zero quota.
	copies limes.CopyQuota
}

// lineageView is what the meter and the erase read of the records
// (migrate/ddl/migrations/022_capability_lineage.sql), never the records table.
const lineageView = schema + ".capability_lineage"

// sqlChain is the chain of $1 up to one ancestor past $2
// (limes.MaxDelegationDepth), each with its depth: what sqlLineageHeld and
// sqlLeasesOnChain read.
const sqlChain = `
WITH RECURSIVE chain (id, parent_id, depth) AS (
    SELECT id, parent_id, 0 FROM ` + lineageView + ` WHERE id = $1
  UNION ALL
    SELECT c.id, c.parent_id, chain.depth + 1
    FROM ` + lineageView + ` c
    JOIN chain ON c.id = chain.parent_id
    WHERE chain.depth <= $2
)`

// sqlChainUp is the ids of the capability column names and of each
// ancestor on record above it, up to one past limes.MaxDelegationDepth: a
// subquery that may name a column of the query around it, which a
// parameter of sqlChain's cannot.
func sqlChainUp(column string) string {
	return `
        WITH RECURSIVE up (id, parent_id, depth) AS (
            SELECT id, parent_id, 0 FROM ` + lineageView + ` WHERE id = ` + column + `
          UNION ALL
            SELECT l.id, l.parent_id, up.depth + 1
            FROM ` + lineageView + ` l
            JOIN up ON l.id = up.parent_id
            WHERE up.depth <= ` + strconv.Itoa(limes.MaxDelegationDepth) + `
        )
        SELECT id FROM up`
}

const (
	// sqlLineage walks up from $1 to one ancestor past $2
	// (limes.MaxDelegationDepth), nearest first.
	sqlLineage = `
WITH RECURSIVE chain (id, parent_id, depth) AS (
    SELECT id, parent_id, 0 FROM ` + lineageView + ` WHERE id = $1
  UNION ALL
    SELECT c.id, c.parent_id, chain.depth + 1
    FROM ` + lineageView + ` c
    JOIN chain ON c.id = chain.parent_id
    WHERE chain.depth <= $2
)
SELECT id FROM chain ORDER BY depth`

	// sqlCapabilityExpiry reads when a capability's record expires, NULL for
	// one that never does.
	sqlCapabilityExpiry = `SELECT expires_at FROM ` + lineageView + ` WHERE id = $1`

	// sqlLineageHeld is sqlLineage's chain, each record on it locked for
	// key share, in id order, so Purge cannot drop one while the call counts
	// against it, with its depth and ceilings: the walk and the lock in one
	// statement. The view is a plain projection, so the lock reaches the
	// record rows. Key share conflicts with that delete and not with the
	// revoked flag a revocation sets (migrate/ddl/migrations/015_revoked_flag.sql):
	// with FOR SHARE, metered calls overlapping one another would hold a
	// record without a gap, and its revoke's mark would wait behind them for
	// as long. A record deleted between the walk and its lock is not
	// returned, and the chain is cut there (heldLineage). Calls overlapping
	// on a record make a MultiXact of their key-share locks, about one per
	// call on a hot root, which autovacuum freezes from the records table;
	// an advisory lock per record instead would take up to
	// limes.MaxDelegationDepth+1 lock-table slots per call and hold Purge
	// to a convention Postgres does not enforce
	// (docs/adr/0007-pgstore-components.md, amendment of 2026-11-08).
	sqlLineageHeld = sqlChain + `
SELECT l.id, chain.depth, l.requests, l.budget, l.copies
FROM ` + lineageView + ` l JOIN chain ON l.id = chain.id
ORDER BY l.id
FOR KEY SHARE OF l`
)

// lineage returns capID's ancestors still on record, nearest first, holding
// their records for the rest of tx. ErrNotFound when capID itself is not on
// record: with no record its ancestors cannot be read, and metering it alone
// would let it spend past every live ancestor's ceiling.
func lineage(ctx context.Context, tx pgx.Tx, capID uuid.UUID) ([]ancestor, error) {
	rows, err := tx.Query(ctx, sqlLineageHeld, capID, limes.MaxDelegationDepth)
	if err != nil {
		return nil, err
	}
	held, err := pgx.CollectRows(rows, scanHeldAncestor)
	if err != nil {
		return nil, err
	}
	return heldLineage(capID, held)
}

// prelude is what a meter call reads before it locks a counter, in one
// batch (readPrelude).
type prelude struct {
	// ancestors is the lineage, nearest first, and lineageErr why it could
	// not be read: a call that answers a replay needs neither.
	ancestors  []ancestor
	lineageErr error
	// replay is the charge on record under the call's reference, and
	// bumped the bump, when replayed.
	replay   ledgerEntry
	bumped   priorBump
	replayed bool
	// leases are the leases held on the chain, by capability, when the
	// prelude was asked for them: read, not locked.
	leases map[uuid.UUID]leaseState
	// now is the database's time (sqlNow), which conn.asOf measures expiry
	// against.
	now time.Time
}

// refLookup is the call a prelude reads a replay for: a reference, and
// whether it is a bump's (limes.bumps) rather than a charge's
// (limes.charges). An empty reference reads none.
type refLookup struct {
	ref  string
	bump bool
}

// readPrelude shares tenant's erase lock and refuses it erased, reads the
// charge or the bump on record under capID's ref, when ref names one,
// capID's lineage holding its records, and the database's time, in one
// batch: what notErased, a replay's lookup and lineage read one at a time.
func readPrelude(ctx context.Context, tx pgx.Tx, tenant, capID uuid.UUID, ref refLookup, leases bool) (prelude, error) {
	b := &pgx.Batch{}
	b.Queue(sqlShareTenantLock, eraseLockClass, tenant)
	b.Queue(sqlIsErased, tenant)
	switch {
	case ref.ref == "":
	case ref.bump:
		b.Queue(sqlBumpByRef, capID, ref.ref)
	default:
		b.Queue(sqlChargeByRef, capID, ref.ref)
	}
	b.Queue(sqlLineageHeld, capID, limes.MaxDelegationDepth)
	if leases {
		b.Queue(sqlLeasesOnChain, capID, limes.MaxDelegationDepth)
	}
	b.Queue(sqlNow)
	br := tx.SendBatch(ctx, b)
	p, err := readPreludeResults(br, tenant, capID, ref, leases)
	return p, errors.Join(err, br.Close())
}

// readPreludeResults reads readPrelude's batch from br.
func readPreludeResults(br pgx.BatchResults, tenant, capID uuid.UUID, ref refLookup, leases bool) (prelude, error) {
	var p prelude
	if _, err := br.Exec(); err != nil {
		return p, err
	}
	var erased bool
	if err := br.QueryRow().Scan(&erased); err != nil {
		return p, err
	}
	if erased {
		return p, fmt.Errorf("%w: %s", limes.ErrTenantErased, tenant)
	}
	var err error
	switch {
	case ref.ref == "":
	case ref.bump:
		p.bumped, p.replayed, err = scanBump(br.QueryRow())
	default:
		p.replay, p.replayed, err = scanEntry(br.QueryRow())
	}
	if err != nil {
		return p, err
	}
	rows, err := br.Query()
	if err != nil {
		return p, err
	}
	held, err := pgx.CollectRows(rows, scanHeldAncestor)
	if err != nil {
		return p, err
	}
	p.ancestors, p.lineageErr = heldLineage(capID, held)
	if leases {
		rows, err := br.Query()
		if err != nil {
			return p, err
		}
		p.leases, err = collectLeases(rows)
		if err != nil {
			return p, err
		}
	}
	return p, br.QueryRow().Scan(&p.now)
}

// readLineage is readPrelude with no reference: tenant not erased, capID's
// lineage, and the database's time.
func readLineage(ctx context.Context, tx pgx.Tx, tenant, capID uuid.UUID) ([]ancestor, time.Time, error) {
	p, err := readPrelude(ctx, tx, tenant, capID, refLookup{}, false)
	if err != nil {
		return nil, time.Time{}, err
	}
	return p.ancestors, p.now, p.lineageErr
}

// heldLineage is capID's ancestors among held, sqlLineageHeld's rows,
// nearest first, cut at the first depth not held, or ErrNotFound when capID
// itself is not, and ErrDelegationTooDeep past limes.MaxDelegationDepth.
func heldLineage(capID uuid.UUID, held []heldAncestor) ([]ancestor, error) {
	if len(held) > limes.MaxDelegationDepth+1 {
		return nil, fmt.Errorf("%w: %s has more than %d ancestors", limes.ErrDelegationTooDeep, capID, limes.MaxDelegationDepth)
	}
	byDepth := make(map[int]ancestor, len(held))
	for _, h := range held {
		byDepth[h.depth] = h.ancestor
	}
	if self, ok := byDepth[0]; !ok || self.id != capID {
		return nil, fmt.Errorf("%w: pgstore: capability %s is not on record", limes.ErrNotFound, capID)
	}
	var out []ancestor
	for depth := 1; ; depth++ {
		a, ok := byDepth[depth]
		if !ok {
			return out, nil
		}
		out = append(out, a)
	}
}

// heldAncestor is one row of sqlLineageHeld.
type heldAncestor struct {
	ancestor
	depth int
}

// scanHeldAncestor reads one row of sqlLineageHeld.
func scanHeldAncestor(row pgx.CollectableRow) (heldAncestor, error) {
	var id uuid.UUID
	var depth int
	var requests, budget, copies ceilingRecord
	if err := row.Scan(&id, &depth, &requests, &budget, &copies); err != nil {
		return heldAncestor{}, err
	}
	return heldAncestor{ancestor: ancestorOf(id, requests, budget, copies), depth: depth}, nil
}

// ancestorOf is a capability's ceilings as its record holds them.
func ancestorOf(id uuid.UUID, requests, budget, copies ceilingRecord) ancestor {
	return ancestor{
		id:       id,
		requests: limes.RequestCeiling{Max: requests.Max, Unlimited: requests.Unlimited},
		budget:   limes.BudgetCeiling{Max: limes.Nanos(budget.Max), Unlimited: budget.Unlimited},
		copies:   limes.CopyQuota{Max: copies.Max, Unlimited: copies.Unlimited},
	}
}

// usageRow is one capability's counters.
type usageRow struct {
	id       uuid.UUID
	requests int64
	spent    limes.Nanos
	reserved limes.Nanos
	unit     string
	// copiesUnder counts the copies of the capability and of those
	// delegated from it.
	copiesUnder int64
	// reservedRequests is what the leases of the capability, and of those
	// below it, hold of its requests.
	reservedRequests int64
	// lease is the lease the capability holds, none when its id is nil.
	lease leaseState
	// born numbers the row among the charges (migration 037).
	born int64
}

// copyRow is one Biscuit copy's counters.
type copyRow struct {
	revocationID []byte
	capID        uuid.UUID
	requests     int64
	spent        limes.Nanos
	reserved     limes.Nanos
	// born numbers the row among the charges (migration 037).
	born int64
}

// budgetRow is a tenant aggregate.
type budgetRow struct {
	tenantID  uuid.UUID
	ceiling   limes.BudgetCeiling
	spent     limes.Nanos
	reserved  limes.Nanos
	unit      string
	start     time.Time
	end       *time.Time
	updated   time.Time
	version   int64
	period    int64
	persisted bool // false for a tenant with no row yet
	// striped is an aggregate read without its row locked, its row and its
	// stripes summed, whose change the call adds to its stripe rather than
	// writing the row (stripes); readSpent and readReserved are what it
	// read, which the change is measured from.
	striped                 bool
	readSpent, readReserved limes.Nanos
}

func (b budgetRow) budget() meter.TenantBudget {
	// The row keeps one unit, the tenant's; the ceiling is in it.
	ceiling := b.ceiling
	ceiling.UnitCode = b.unit
	out := meter.TenantBudget{
		TenantID: b.tenantID, Ceiling: ceiling, SpentAmount: b.spent, ReservedAmount: b.reserved,
		PeriodStart: b.start, UpdatedAt: b.updated, ResourceVersion: b.version,
	}
	if b.end != nil {
		out.PeriodEnd = *b.end
	}
	return out
}

const (
	sqlCreateUsage = `
INSERT INTO limes.usage (capability_id, tenant_id)
SELECT id, $2 FROM unnest($1::pg_catalog.uuid[]) AS id ORDER BY id
ON CONFLICT (capability_id) DO NOTHING`

	sqlLockUsage = `
SELECT capability_id, request_count, spent, reserved, unit_code, copies_under, reserved_requests, born,
       ` + sqlLeaseColumns + `
FROM limes.usage WHERE capability_id = ANY ($1)
ORDER BY capability_id
FOR UPDATE`

	sqlWriteUsage = `
UPDATE limes.usage u
SET request_count = v.request_count, spent = v.spent, reserved = v.reserved, unit_code = v.unit_code,
    copies_under = v.copies_under, reserved_requests = v.reserved_requests
FROM unnest($1::pg_catalog.uuid[], $2::bigint[], $3::bigint[], $4::bigint[], $5::pg_catalog.text[], $6::bigint[], $7::bigint[])
    AS v (capability_id, request_count, spent, reserved, unit_code, copies_under, reserved_requests)
WHERE u.capability_id = v.capability_id`

	sqlCreateCopies = `
INSERT INTO limes.copy_usage (revocation_id, capability_id, tenant_id)
SELECT id, $2, $3 FROM unnest($1::pg_catalog.bytea[]) AS id ORDER BY id
ON CONFLICT (capability_id, revocation_id) DO NOTHING`

	sqlCountCopies = `SELECT count(*) FROM limes.copy_usage WHERE capability_id = $1`

	sqlLockCopies = `
SELECT revocation_id, capability_id, request_count, spent, reserved, born
FROM limes.copy_usage WHERE capability_id = $1 AND revocation_id = ANY ($2)
ORDER BY revocation_id
FOR UPDATE`

	sqlWriteCopies = `
UPDATE limes.copy_usage c
SET request_count = v.request_count, spent = v.spent, reserved = v.reserved
FROM unnest($1::pg_catalog.bytea[], $2::pg_catalog.uuid[], $3::bigint[], $4::bigint[], $5::bigint[])
    AS v (revocation_id, capability_id, request_count, spent, reserved)
WHERE c.capability_id = v.capability_id AND c.revocation_id = v.revocation_id`

	// sqlCreateTenant starts a tenant's aggregate with no ceiling: it counts
	// from the first charge or hold, so a ceiling set later is measured
	// against what the tenant already spent and holds.
	sqlCreateTenant = `
INSERT INTO limes.tenant_budgets (tenant_id, ceiling_max, ceiling_unlimited, unit_code, period_start, updated_at)
VALUES ($1, 0, true, $2, $3, $3)
ON CONFLICT (tenant_id) DO NOTHING`

	// sqlClock reads the database's clock as the statement runs, not as
	// its transaction began: clock_timestamp(), not now().
	sqlClock = `SELECT clock_timestamp()`

	sqlLockTenant = `
SELECT tenant_id, ceiling_max, ceiling_unlimited, spent, reserved, unit_code,
       period_start, period_end, updated_at, resource_version, period
FROM limes.tenant_budgets WHERE tenant_id = $1
FOR UPDATE`

	sqlWriteTenant = `
INSERT INTO limes.tenant_budgets
    (tenant_id, ceiling_max, ceiling_unlimited, spent, reserved, unit_code,
     period_start, period_end, updated_at, resource_version, period)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (tenant_id) DO UPDATE SET
    ceiling_max = EXCLUDED.ceiling_max, ceiling_unlimited = EXCLUDED.ceiling_unlimited,
    spent = EXCLUDED.spent, reserved = EXCLUDED.reserved, unit_code = EXCLUDED.unit_code,
    period_start = EXCLUDED.period_start, period_end = EXCLUDED.period_end,
    updated_at = EXCLUDED.updated_at, resource_version = EXCLUDED.resource_version,
    period = EXCLUDED.period`
)

// counters is every row one call reads and changes, locked for the rest of
// its transaction.
type counters struct {
	tenant budgetRow
	usage  map[uuid.UUID]*usageRow
	copies map[string]*copyRow
	// replay is the charge on record under the lock request's replayRef
	// once the locks were held, when replayed.
	replay   ledgerEntry
	replayed bool
	// bumped is the bump on record under the lock request's bumpRef once
	// the capability's counters were locked, when bumpReplayed.
	bumped       priorBump
	bumpReplayed bool
	// holdTaken reports that the lock request's holdID named a hold, or a
	// settled one, once the locks were held.
	holdTaken bool
	// tenantWait is how long locking the tenant's aggregate took, by the
	// database's clock; zero when the lock request named no tenant.
	tenantWait time.Duration
	// folded is how many of the tenant's stripes the lock folded into its
	// aggregate's row.
	folded int64
	// onStripeWait is called with how long writing the tenant's stripe
	// waited, once it is written, when the tenant's aggregate is striped.
	onStripeWait func(time.Duration)
}

// usageOf is the counters of id, zero when it has none.
func (c *counters) usageOf(id uuid.UUID) usageRow {
	if u, ok := c.usage[id]; ok {
		return *u
	}
	return usageRow{id: id}
}

// copyOf is the counters of a copy, zero when it has none.
func (c *counters) copyOf(id []byte) copyRow {
	if r, ok := c.copies[string(id)]; ok {
		return *r
	}
	return copyRow{revocationID: id}
}

// lockTenant reads the tenant's aggregate for update; persisted is false when
// it has no row.
func lockTenant(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (budgetRow, error) {
	return readTenant(ctx, tx, sqlLockTenant, tenantID)
}

// lock reads, for update and in the one order every call takes, the
// counters of ids, created first for created, the counters of copies,
// created first under capID, and last the tenant's aggregate — created
// first, without a ceiling, when create names a unit — which every call of
// the tenant waits on, so it is held for as little of the call as it can be
// (docs/adr/0018-fewer-round-trips-per-charge.md). Counters of ids not
// created and not on record stay absent.
func (s *UsageStore) lock(ctx context.Context, tx pgx.Tx, l lockRequest) (*counters, error) {
	c := &counters{usage: map[uuid.UUID]*usageRow{}, copies: map[string]*copyRow{}}
	if err := lockUsageOf(ctx, tx, l, c); err != nil {
		return nil, err
	}
	if len(l.copies) > 0 {
		if l.createCopies {
			if err := createCopies(ctx, tx, l, c); err != nil {
				return nil, err
			}
		}
		if err := lockCopiesOf(ctx, tx, l, c); err != nil {
			return nil, err
		}
	}
	l.stripes = s.stripes
	err := lockTenantOf(ctx, tx, l, c)
	if l.tenantID != uuid.Nil() {
		s.logFold(ctx, l.op, l.tenantID, c.folded, err)
	}
	if err != nil {
		return nil, err
	}
	switch {
	case l.tenantID == uuid.Nil():
	case c.tenant.striped:
		// The call waits for its stripe, not the row, and only once it
		// writes it.
		c.onStripeWait = func(wait time.Duration) { s.reportTenantWait(ctx, l, wait) }
	default:
		s.reportTenantWait(ctx, l, c.tenantWait)
	}
	return c, nil
}

// lockTenantOf reads l's tenant aggregate into c, created first, without a
// ceiling, when l names its unit; nothing when l names no tenant.
//
// The aggregate is created, its stripes folded, locked and read, and the
// replay looked up after it, in one batch. The database's clock is read on
// each side of the lock in the same batch, so timing the wait costs no
// round trip: the statements of a batch run one after another, and the
// second reading is taken once the row is locked.
//
// Under l.stripes, a tenant with no ceiling is neither folded nor locked:
// its row and stripes are read together, unlocked, in the same batch, and
// the call's change goes to its stripe
// (docs/adr/0022-unlimited-tenant-aggregate.md).
func lockTenantOf(ctx context.Context, tx pgx.Tx, l lockRequest, c *counters) error {
	if l.tenantID == uuid.Nil() {
		return nil
	}
	b := &pgx.Batch{}
	if l.tenantUnit != "" {
		b.Queue(sqlCreateTenant, l.tenantID, l.tenantUnit, l.now)
	}
	// A striped tenant's row and stripes are read before the lock, so
	// that a tenant whose row is locked holds it no longer for the read.
	if l.stripes {
		b.Queue(sqlGetTenant, l.tenantID)
	}
	b.Queue(sqlClock)
	b.Queue(sqlFoldStripes, l.tenantID, l.stripes)
	b.Queue(sqlLockUnstripedTenant, l.tenantID, l.stripes)
	b.Queue(sqlClock)
	if l.replayRef != "" {
		b.Queue(sqlChargeByRef, l.replayCapID, l.replayRef)
	}
	if l.holdID != uuid.Nil() {
		b.Queue(sqlHoldTaken, l.holdID)
	}
	br := tx.SendBatch(ctx, b)
	err := func() error {
		if l.tenantUnit != "" {
			if _, err := br.Exec(); err != nil {
				return err
			}
		}
		var read budgetRow
		if l.stripes {
			var err error
			if read, err = scanTenant(br.QueryRow(), l.tenantID); err != nil {
				return err
			}
		}
		var before, after time.Time
		if err := br.QueryRow().Scan(&before); err != nil {
			return err
		}
		folded, err := scanFold(br.QueryRow())
		c.folded = folded
		if err != nil {
			return err
		}
		t, err := scanTenant(br.QueryRow(), l.tenantID)
		if err != nil {
			return err
		}
		c.tenant = t
		if err := br.QueryRow().Scan(&after); err != nil {
			return err
		}
		c.tenantWait = max(after.Sub(before), 0)
		// A row the lock did not return is a striped tenant's, or one
		// created between the read and the lock, which counts as not
		// there.
		if !t.persisted && stripes(read, l.stripes) {
			read.striped, read.readSpent, read.readReserved = true, read.spent, read.reserved
			c.tenant = read
		}
		if l.replayRef != "" {
			if c.replay, c.replayed, err = scanEntry(br.QueryRow()); err != nil {
				return err
			}
		}
		if l.holdID != uuid.Nil() {
			return br.QueryRow().Scan(&c.holdTaken)
		}
		return nil
	}()
	return errors.Join(err, br.Close())
}

// lockUsageOf reads the usage counters of l's ids into c, created first for
// l.created. A row created that the transaction cannot see is another
// tenant's under the same id, which ON CONFLICT DO NOTHING left in place:
// refused, never counted as zero or written through nil.
//
// A row of l.created that was on record when the call created it is not
// locked by that insert, and a DeleteUsage or PurgeOrphans that held it can
// delete it while the call waits for its lock: it is then created again, as
// the call would have created it had it come after them, at most
// usageCreateAttempts times. A row the call inserts itself is locked by the
// insert, so the second attempt holds.
func lockUsageOf(ctx context.Context, tx pgx.Tx, l lockRequest, c *counters) error {
	ids := append(slices.Clone(l.created), l.existing...)
	for attempt := 1; ; attempt++ {
		if len(ids) == 0 {
			return nil
		}
		scanned, err := createAndLockUsage(ctx, tx, l, ids, c)
		if err != nil {
			return err
		}
		for _, u := range scanned {
			c.usage[u.id] = u
		}
		missing := slices.DeleteFunc(slices.Clone(l.created), func(id uuid.UUID) bool { _, ok := c.usage[id]; return ok })
		if len(missing) == 0 {
			return nil
		}
		if attempt == usageCreateAttempts {
			return fmt.Errorf("%w: %s", errCounterHidden, missing[0])
		}
	}
}

// createAndLockUsage creates l.created's counters if missing and locks
// those of ids, and then reads l's bump under l.bumpRef into c, in one
// batch.
func createAndLockUsage(ctx context.Context, tx pgx.Tx, l lockRequest, ids []uuid.UUID, c *counters) ([]*usageRow, error) {
	b := &pgx.Batch{}
	if len(l.created) > 0 {
		b.Queue(sqlCreateUsage, l.created, l.usageTenant)
	}
	b.Queue(sqlLockUsage, ids)
	if l.bumpRef != "" {
		b.Queue(sqlBumpByRef, l.bumpCapID, l.bumpRef)
	}
	br := tx.SendBatch(ctx, b)
	scanned, err := func() ([]*usageRow, error) {
		if len(l.created) > 0 {
			if _, err := br.Exec(); err != nil {
				return nil, err
			}
		}
		rows, err := br.Query()
		if err != nil {
			return nil, err
		}
		scanned, err := pgx.CollectRows(rows, scanUsage)
		if err != nil || l.bumpRef == "" {
			return scanned, err
		}
		c.bumped, c.bumpReplayed, err = scanBump(br.QueryRow())
		return scanned, err
	}()
	return scanned, errors.Join(err, br.Close())
}

// usageCreateAttempts is how many times lockUsageOf creates and locks a
// call's counters before it reads one still missing as another tenant's.
const usageCreateAttempts = 2

// scanUsage reads one locked usage counter.
func scanUsage(row pgx.CollectableRow) (*usageRow, error) {
	u := &usageRow{}
	var spent, reserved int64
	var l leaseColumns
	if err := row.Scan(append([]any{&u.id, &u.requests, &spent, &reserved, &u.unit, &u.copiesUnder, &u.reservedRequests, &u.born}, l.dest()...)...); err != nil {
		return nil, err
	}
	u.spent, u.reserved, u.lease = limes.Nanos(spent), limes.Nanos(reserved), l.state()
	return u, nil
}

// createCopies creates the counters of l's copies under l.copiesCapID.
// Copies new to the capability count against its quota, and each
// capability on the chain counts the copies of everything delegated from it
// against its own, on its usage row: locked above, it keeps two calls under
// one ancestor from counting past it together.
func createCopies(ctx context.Context, tx pgx.Tx, l lockRequest, c *counters) error {
	tag, err := tx.Exec(ctx, sqlCreateCopies, l.copies, l.copiesCapID, l.usageTenant)
	if err != nil {
		return err
	}
	added := tag.RowsAffected()
	if added == 0 {
		return nil
	}
	var counted int64
	if err := tx.QueryRow(ctx, sqlCountCopies, l.copiesCapID).Scan(&counted); err != nil {
		return err
	}
	if counted > l.maxCopies {
		return fmt.Errorf("%w: capability %s would count %d, quota %d", meter.ErrCopyLimitExceeded, l.copiesCapID, counted, l.maxCopies)
	}
	return countChainCopies(l, c, added)
}

// countChainCopies adds added copies to what each capability on l's chain
// counts under it, refusing a count past its quota.
func countChainCopies(l lockRequest, c *counters, added int64) error {
	for _, q := range l.chainQuotas {
		u, ok := c.usage[q.id]
		if !ok {
			return fmt.Errorf("%w: %s", errCounterHidden, q.id)
		}
		u.copiesUnder += added
		if !q.quota.Admits(u.copiesUnder) {
			return fmt.Errorf("%w: capability %s and those delegated from it would count %d, quota %s", meter.ErrCopyLimitExceeded, q.id, u.copiesUnder, q.quota)
		}
	}
	return nil
}

// lockCopiesOf reads the counters of l's copies into c; when they were
// created, one the transaction cannot see is refused.
func lockCopiesOf(ctx context.Context, tx pgx.Tx, l lockRequest, c *counters) error {
	rows, err := tx.Query(ctx, sqlLockCopies, l.copiesCapID, l.copies)
	if err != nil {
		return err
	}
	scanned, err := pgx.CollectRows(rows, scanCopy)
	if err != nil {
		return err
	}
	for _, r := range scanned {
		c.copies[string(r.revocationID)] = r
	}
	if !l.createCopies {
		return nil
	}
	for _, id := range l.copies {
		if _, ok := c.copies[string(id)]; !ok {
			return fmt.Errorf("%w: copy %x of %s", errCounterHidden, id, l.copiesCapID)
		}
	}
	return nil
}

// scanCopy reads one locked copy counter.
func scanCopy(row pgx.CollectableRow) (*copyRow, error) {
	r := &copyRow{}
	var spent, reserved int64
	if err := row.Scan(&r.revocationID, &r.capID, &r.requests, &spent, &reserved, &r.born); err != nil {
		return nil, err
	}
	r.spent, r.reserved = limes.Nanos(spent), limes.Nanos(reserved)
	return r, nil
}

// errCounterHidden is a counter row lock created that the transaction cannot
// see: one of another tenant holds the same id. Ids are random or signed, so
// it means a store written outside pgstore, and the call is refused.
var errCounterHidden = fmt.Errorf("%w: pgstore: a counter row of the same id belongs to another tenant", limes.ErrScopeMismatch)

// lockRequest names what lock reads.
type lockRequest struct {
	now time.Time
	// op is the store call that locks, which the wait for the tenant's
	// aggregate is reported under (Config.Events).
	op meter.StoreOperation
	// stripes is the negation of Config.DisableTenantStripes: a tenant with no ceiling is
	// read, not locked, and its change added to a stripe.
	stripes bool
	// tenantID is the aggregate to lock, none when nil; tenantUnit, when
	// set, creates it first.
	tenantID   uuid.UUID
	tenantUnit string
	// created are capabilities whose counters are created if missing, under
	// usageTenant; existing are locked only if they have counters.
	created, existing []uuid.UUID
	usageTenant       uuid.UUID
	// copies are revocation ids of copies of copiesCapID, created first when
	// createCopies. A copy is counted under its capability: a block's
	// revocation id alone can turn up on another capability's chain.
	copies       [][]byte
	createCopies bool
	// maxCopies is the quota of copies per capability — the capability's
	// own, bounded by the store's — which createCopies may not take
	// copiesCapID past.
	maxCopies   int64
	copiesCapID uuid.UUID
	// chainQuotas are the quotas of copiesCapID and its ancestors, each
	// counting the copies of its whole subtree on its usage row.
	chainQuotas []chainQuota
	// replayCapID's charge under replayRef is read once every lock is held,
	// with the tenant's aggregate, when replayRef is set: one committed while
	// the call waited for them.
	replayCapID uuid.UUID
	replayRef   string
	// holdID, when set, is looked for among the holds and the charges that
	// settled one once every lock is held, with the tenant's aggregate: a
	// keyed Reserve of the id committed while the call waited for them.
	holdID uuid.UUID
	// bumpCapID's bump under bumpRef is read once the usage counters are
	// locked, in the batch that locks them, when bumpRef is set: one
	// committed while the call waited for them. A bump locks no tenant
	// aggregate, so it cannot wait for replayRef's read.
	bumpCapID uuid.UUID
	bumpRef   string
}

// chainQuota is one capability's quota of copies, over its subtree.
type chainQuota struct {
	id    uuid.UUID
	quota limes.CopyQuota
}

// quotasOf is the chain's quotas: self's, from its token, then each
// ancestor's, from its record.
func quotasOf(self uuid.UUID, quota limes.CopyQuota, ancestors []ancestor) []chainQuota {
	out := []chainQuota{{self, quota}}
	for _, a := range ancestors {
		out = append(out, chainQuota{a.id, a.copies})
	}
	return out
}

// write stores every counter c holds, as it now stands — the tenant's
// aggregate with writeTenant — and then the statements then, in one batch.
func (c *counters) write(ctx context.Context, tx pgx.Tx, now time.Time, writeTenant bool, then ...heldStmt) error {
	return c.writeBatch(ctx, tx, now, writeTenant, false, then)
}

// writeLast is write as the call's last statement: its batch carries the
// call's COMMIT when tx can send it there (queueCommit), and tx takes no
// statement after it.
func (c *counters) writeLast(ctx context.Context, tx pgx.Tx, now time.Time, writeTenant bool, then ...heldStmt) error {
	return c.writeBatch(ctx, tx, now, writeTenant, true, then)
}

// writeBatch is write, COMMIT queued after it when last.
func (c *counters) writeBatch(ctx context.Context, tx pgx.Tx, now time.Time, writeTenant, last bool, then []heldStmt) error {
	var writes []heldStmt
	switch {
	case writeTenant && c.tenant.striped:
		writes = append(writes, c.stripeStmts(now)...)
	case writeTenant:
		c.tenant.updated = now
		writes = append(writes, writeTenantStmt(c.tenant))
	}
	if len(c.usage) > 0 {
		writes = append(writes, writeUsageStmt(slices.Collect(maps.Values(c.usage))))
	}
	if len(c.copies) > 0 {
		writes = append(writes, writeCopiesStmt(slices.Collect(maps.Values(c.copies))))
	}
	return sendWrites(ctx, tx, append(writes, then...), last)
}

// writeTenantStmt writes the tenant's aggregate t.
func writeTenantStmt(t budgetRow) heldStmt {
	return heldStmt{sql: sqlWriteTenant, args: []any{
		t.tenantID, int64(t.ceiling.Max), t.ceiling.Unlimited, int64(t.spent), int64(t.reserved), t.unit,
		t.start, t.end, t.updated, t.version, t.period,
	}}
}

// writeUsageStmt writes the usage counters rows, in one statement.
func writeUsageStmt(rows []*usageRow) heldStmt {
	var ids []uuid.UUID
	var requests, spent, reserved, copiesUnder, reservedRequests []int64
	var units []string
	for _, u := range rows {
		ids = append(ids, u.id)
		requests = append(requests, u.requests)
		spent = append(spent, int64(u.spent))
		reserved = append(reserved, int64(u.reserved))
		units = append(units, u.unit)
		copiesUnder = append(copiesUnder, u.copiesUnder)
		reservedRequests = append(reservedRequests, u.reservedRequests)
	}
	return heldStmt{sql: sqlWriteUsage, args: []any{ids, requests, spent, reserved, units, copiesUnder, reservedRequests}}
}

// writeCopiesStmt writes the copy counters rows, of any capability, in one
// statement.
func writeCopiesStmt(rows []*copyRow) heldStmt {
	var ids [][]byte
	var caps []uuid.UUID
	var requests, spent, reserved []int64
	for _, r := range rows {
		ids = append(ids, r.revocationID)
		caps = append(caps, r.capID)
		requests = append(requests, r.requests)
		spent = append(spent, int64(r.spent))
		reserved = append(reserved, int64(r.reserved))
	}
	return heldStmt{sql: sqlWriteCopies, args: []any{ids, caps, requests, spent, reserved}}
}

// sendWrites sends stmts in one batch, COMMIT queued after them when last
// and tx can send it there (queueCommit); none sends nothing.
func sendWrites(ctx context.Context, tx pgx.Tx, stmts []heldStmt, last bool) error {
	b := &pgx.Batch{}
	for _, st := range stmts {
		b.Queue(st.sql, st.args...)
	}
	if b.Len() == 0 {
		return nil
	}
	// COMMIT's result is read by Close, which fails the batch when it did
	// not commit.
	committing := last && queueCommit(tx, b)
	br := tx.SendBatch(ctx, b)
	var err error
	for _, st := range stmts {
		if st.into != nil {
			err = st.into(br)
		} else {
			_, err = br.Exec()
		}
		if err != nil {
			break
		}
	}
	err = errors.Join(err, br.Close())
	if committing {
		err = commitOutcome(tx, err)
	}
	if err == nil {
		for _, st := range stmts {
			if st.done != nil {
				st.done()
			}
		}
	}
	return err
}

// copyIDs are the revocation ids of copies, in order.
func copyIDs(copies []limes.CopyCeiling) [][]byte {
	out := make([][]byte, 0, len(copies))
	for _, c := range copies {
		out = append(out, c.RevocationID)
	}
	return out
}

func ancestorIDs(ancestors []ancestor) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ancestors))
	for _, a := range ancestors {
		out = append(out, a.id)
	}
	return out
}

func max0(n limes.Nanos) limes.Nanos {
	if n < 0 {
		return 0
	}
	return n
}

// heldCopyRecord is one Biscuit copy a hold is on, as the copies column
// holds it.
type heldCopyRecord struct {
	RevocationID []byte         `json:"revocation_id"`
	Requests     *ceilingRecord `json:"requests"`
	Budget       *ceilingRecord `json:"budget"`
}

func encodeHeldCopies(copies []limes.CopyCeiling) ([]byte, error) {
	out := make([]heldCopyRecord, 0, len(copies))
	for _, c := range copies {
		r := heldCopyRecord{RevocationID: c.RevocationID}
		if c.Requests != nil {
			r.Requests = &ceilingRecord{Max: c.Requests.Max, Unlimited: c.Requests.Unlimited}
		}
		if c.Budget != nil {
			r.Budget = &ceilingRecord{Max: int64(c.Budget.Max), Unlimited: c.Budget.Unlimited}
		}
		out = append(out, r)
	}
	return json.Marshal(out)
}

// decodeHeldCopies reads the copies of a hold in unit: a copy's budget is
// in its hold's unit, which the row keeps once, beside them.
func decodeHeldCopies(b []byte, unit string) ([]limes.CopyCeiling, error) {
	var records []heldCopyRecord
	if err := json.Unmarshal(b, &records); err != nil {
		return nil, fmt.Errorf("pgstore: decode held copies: %w", err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	out := make([]limes.CopyCeiling, 0, len(records))
	for _, r := range records {
		c := limes.CopyCeiling{RevocationID: r.RevocationID}
		if r.Requests != nil {
			c.Requests = &limes.RequestCeiling{Max: r.Requests.Max, Unlimited: r.Requests.Unlimited}
		}
		if r.Budget != nil {
			c.Budget = &limes.BudgetCeiling{Max: limes.Nanos(r.Budget.Max), Unlimited: r.Budget.Unlimited, UnitCode: unit}
		}
		out = append(out, c)
	}
	return out, nil
}

// sameCopyIDs reports whether ids are the revocation ids of copies, in order:
// a hold is settled under the copies it was made under.
func sameCopyIDs(ids [][]byte, copies []limes.CopyCeiling) bool {
	return slices.EqualFunc(ids, copies, func(id []byte, c limes.CopyCeiling) bool { return bytes.Equal(id, c.RevocationID) })
}
