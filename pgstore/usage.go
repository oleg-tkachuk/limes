package pgstore

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// Refund returns spend from one ledger entry to the counters it debited,
// running onRefunded once the refund's writes are sent, before COMMIT.
func (s *UsageStore) Refund(ctx context.Context, req meter.RefundRequest, onRefunded func(ctx context.Context, r meter.Refunded) error) (meter.RefundReceipt, error) {
	if err := req.Validate(); err != nil {
		return meter.RefundReceipt{}, err
	}
	var receipt meter.RefundReceipt
	err := s.retryDeadlock(ctx, retriedRefund, func() error {
		return s.inTx(ctx, func(tx pgx.Tx) error {
			e, c, prior, err := s.lockRefunded(ctx, tx, req)
			if err != nil {
				return err
			}
			receipt = meter.RefundReceipt{ChargeID: e.ID, TenantID: e.TenantID, UnitCode: e.UnitCode, RefundID: req.RefundID}
			if r, keyed, err := prior.answer(req, receipt); keyed || err != nil {
				receipt = r
				return err
			}
			amount, err := refundAmount(e, req)
			if err != nil {
				return err
			}
			receipt.Amount = amount
			var then []heldStmt
			if req.RefundID != uuid.Nil() {
				then = append(then, heldStmt{sql: sqlInsertRefund, args: []any{
					req.RefundID, e.ID, e.TenantID, int64(req.Amount), req.Remaining, int64(amount), s.clock(),
				}})
			}
			switch {
			case amount != 0:
				err = s.refund(ctx, tx, c, e, amount, refundedCallback(onRefunded, receipt), then)
			case len(then) > 0:
				err = (&counters{}).writeLast(ctx, tx, s.clock(), false, then...)
			}
			if err != nil {
				return refundKeyConflict(err, req.RefundID)
			}
			return nil
		})
	})
	if err != nil {
		return meter.RefundReceipt{}, err
	}
	return receipt, nil
}

// sqlShareUsageTenantLocks shares the erase lock (class $1) of the tenant
// of each counter of capabilities $2, in the order of the tenants' ids, as
// sqlShareTenantLock does for one.
const sqlShareUsageTenantLocks = `SELECT pg_advisory_xact_lock_shared(` + tenantLockKeyOpen + `t` + tenantLockKeyClose + `)
FROM (SELECT DISTINCT tenant_id AS t FROM limes.usage WHERE capability_id = ANY($2) ORDER BY t) tenants`

// sqlShareChargeTenantLock shares the erase lock (class $1) of the tenant
// of charge $2, as sqlShareTenantLock does; it takes none when there is no
// such charge.
const sqlShareChargeTenantLock = `SELECT pg_advisory_xact_lock_shared(` +
	tenantLockKeyOpen + `(SELECT tenant_id FROM limes.charges WHERE id = $2)` + tenantLockKeyClose + `)`

// readRefunded shares the erase lock of the tenant of charge id, before any
// row is locked, as a charge shares it (readPrelude), and reads the charge,
// in one batch: a refund writes the tenant's aggregate or its stripe, so
// SetTenantBudget and an erase, which take the lock alone, wait for it and
// it for them. The charge's tenant is never changed, so the lock is the
// one of the charge the call locks later.
func readRefunded(ctx context.Context, tx pgx.Tx, id uuid.UUID) (ledgerEntry, bool, error) {
	b := &pgx.Batch{}
	b.Queue(sqlShareChargeTenantLock, eraseLockClass, id)
	b.Queue(sqlChargeByID, id)
	br := tx.SendBatch(ctx, b)
	e, ok, err := func() (ledgerEntry, bool, error) {
		if _, err := br.Exec(); err != nil {
			return ledgerEntry{}, false, err
		}
		return scanEntry(br.QueryRow())
	}()
	return e, ok, errors.Join(err, br.Close())
}

// lockRefunded reads the charge req names and locks the counters it
// debited, then the charge itself, with the refund on record under
// req.RefundID read beside it. It is read once to learn which counters
// those are, which are locked first, and locked last, as every call locks
// the ledger: an erase that holds the aggregate and deletes the charges does
// not meet a refund holding the charge and waiting for the aggregate. The
// charge is locked, so a refund of it under the id that committed meanwhile
// is read.
func (s *UsageStore) lockRefunded(ctx context.Context, tx pgx.Tx, req meter.RefundRequest) (ledgerEntry, *counters, priorRefund, error) {
	e, ok, err := readRefunded(ctx, tx, req.ChargeID)
	if err != nil {
		return ledgerEntry{}, nil, priorRefund{}, err
	}
	if !ok {
		return ledgerEntry{}, nil, priorRefund{}, meter.ErrChargeNotFound
	}
	c, err := s.lock(ctx, tx, lockRequest{
		now: s.clock(), op: meter.StoreOperationRefund,
		tenantID: e.TenantID,
		existing: append([]uuid.UUID{e.CapabilityID}, e.ancestors...),
		copies:   e.copies, copiesCapID: e.CapabilityID,
	})
	if err != nil {
		return ledgerEntry{}, nil, priorRefund{}, err
	}
	b := &pgx.Batch{}
	b.Queue(sqlChargeByID+` FOR UPDATE`, req.ChargeID)
	if req.RefundID != uuid.Nil() {
		b.Queue(sqlKeyedRefund, req.RefundID)
	}
	br := tx.SendBatch(ctx, b)
	prior, err := func() (priorRefund, error) {
		var err error
		if e, ok, err = scanEntry(br.QueryRow()); err != nil {
			return priorRefund{}, err
		}
		if !ok {
			return priorRefund{}, meter.ErrChargeNotFound
		}
		if req.RefundID == uuid.Nil() {
			return priorRefund{}, nil
		}
		return scanPriorRefund(br.QueryRow())
	}()
	if err = errors.Join(err, br.Close()); err != nil {
		return ledgerEntry{}, nil, priorRefund{}, err
	}
	return e, c, prior, nil
}

const (
	sqlKeyedRefund = `SELECT charge_id, amount, remaining, refunded FROM limes.refunds WHERE id = $1`

	sqlInsertRefund = `
INSERT INTO limes.refunds (id, charge_id, tenant_id, amount, remaining, refunded, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)`
)

// refundKey is limes.refunds' primary key, which a refund recorded under
// the id of another tenant's refund, hidden from the call by row-level
// security, violates.
var refundKey = uniqueKey{table: "refunds", constraint: "refunds_pkey"}

// priorRefund is the refund on record under a Refund's RefundID, when
// found.
type priorRefund struct {
	found     bool
	chargeID  uuid.UUID
	amount    limes.Nanos
	remaining bool
	returned  limes.Nanos
}

// scanPriorRefund reads the one row of sqlKeyedRefund, if there is one.
func scanPriorRefund(row pgx.Row) (priorRefund, error) {
	var p priorRefund
	var amount, returned int64
	err := row.Scan(&p.chargeID, &amount, &p.remaining, &returned)
	if errors.Is(err, pgx.ErrNoRows) {
		return priorRefund{}, nil
	}
	if err != nil {
		return priorRefund{}, err
	}
	p.found, p.amount, p.returned = true, limes.Nanos(amount), limes.Nanos(returned)
	return p, nil
}

// answer answers a Refund whose RefundID is on record already as p: keyed
// reports that it is, with the first refund's receipt again when it was of
// the same charge for the same request, and ErrRefundConflict when not.
// receipt is the charge's, as this refund would return it.
func (p priorRefund) answer(req meter.RefundRequest, receipt meter.RefundReceipt) (meter.RefundReceipt, bool, error) {
	switch {
	case !p.found:
		return meter.RefundReceipt{}, false, nil
	case p.chargeID != req.ChargeID || p.amount != req.Amount || p.remaining != req.Remaining:
		return meter.RefundReceipt{}, true, fmt.Errorf("%w: %s", meter.ErrRefundConflict, req.RefundID)
	}
	receipt.Amount, receipt.Replayed = p.returned, true
	return receipt, true, nil
}

// refundKeyConflict is err, the error of a write that recorded a keyed
// refund, as ErrRefundConflict when the refund's id is another tenant's: a
// violation of limes.refunds' own key (keyViolated).
func refundKeyConflict(err error, id uuid.UUID) error {
	if !keyViolated(err, refundKey) {
		return err
	}
	return fmt.Errorf("%w: %s", meter.ErrRefundConflict, id)
}

// refundAmount is what req gives back of the charge e: all that is left of
// it, or the amount asked for, which may not exceed that.
func refundAmount(e ledgerEntry, req meter.RefundRequest) (limes.Nanos, error) {
	remaining := e.Amount - e.RefundedAmount
	if req.Remaining {
		return remaining, nil
	}
	if req.Amount > remaining {
		return 0, fmt.Errorf("%w: %v requested, %v of %v left", meter.ErrRefundExceedsCharge, req.Amount, remaining, e.Amount)
	}
	return req.Amount, nil
}

// refundedCallback is onRefunded bound to receipt, the refund's; nil when
// onRefunded is.
func refundedCallback(onRefunded func(context.Context, meter.Refunded) error, receipt meter.RefundReceipt) callback {
	if onRefunded == nil {
		return nil
	}
	return func(ctx context.Context) error { return onRefunded(ctx, meter.Refunded{Receipt: receipt}) }
}

// refund gives amount of the charge e back to every counter in c that spent
// it, and records it on the charge, then sends then, and runs call over
// them, as the call's last statements (writeThenCall). A charge of a period
// since closed is history: the current period's spend never counted it, so
// it has nothing to give back.
func (s *UsageStore) refund(ctx context.Context, tx pgx.Tx, c *counters, e ledgerEntry, amount limes.Nanos, call callback, then []heldStmt) error {
	if leased, err := s.refundLeased(ctx, tx, c, e, amount, call, then); leased || err != nil {
		return err
	}
	for _, u := range c.usage {
		if e.counted(u.born) {
			u.spent = max0(u.spent - amount)
		}
	}
	refundTenant := c.tenant.persisted && c.tenant.period == e.tenantPeriod
	if refundTenant {
		c.tenant.spent = max0(c.tenant.spent - amount)
	}
	for _, r := range c.copies {
		if e.counted(r.born) {
			r.spent = max0(r.spent - amount)
		}
	}
	refunded := heldStmt{sql: sqlRefunded, args: []any{e.ID, int64(amount)}}
	return c.writeThenCall(ctx, tx, s.clock(), refundTenant, true, call, append([]heldStmt{refunded}, then...))
}

const sqlRefunded = `UPDATE limes.charges SET refunded = refunded + $2 WHERE id = $1`

// GetCharge returns one charge of the ledger by its id.
func (s *UsageStore) GetCharge(ctx context.Context, chargeID uuid.UUID) (meter.ChargeRecord, error) {
	return s.readCharge(ctx, sqlChargeByID, chargeID)
}

// ChargeByRef returns the charge a capability took under an external
// reference; none is taken under the empty one.
func (s *UsageStore) ChargeByRef(ctx context.Context, req meter.ChargeByRefRequest) (meter.ChargeRecord, error) {
	if err := req.Validate(); err != nil {
		return meter.ChargeRecord{}, err
	}
	return s.readCharge(ctx, sqlChargeByRef, req.CapabilityID, req.ExternalRef)
}

func (s *UsageStore) readCharge(ctx context.Context, query string, args ...any) (meter.ChargeRecord, error) {
	var out meter.ChargeRecord
	err := s.inReadTx(ctx, func(tx pgx.Tx) error {
		e, ok, err := readEntry(ctx, tx, query, args...)
		if err != nil {
			return err
		}
		if !ok {
			return meter.ErrChargeNotFound
		}
		out = e.ChargeRecord
		return nil
	})
	return out, err
}

// GetReservation returns a hold that still counts, expired or not.
func (s *UsageStore) GetReservation(ctx context.Context, reservationID uuid.UUID) (meter.Reservation, error) {
	var out meter.Reservation
	err := s.inReadTx(ctx, func(tx pgx.Tx) error {
		h, err := scanHold(tx.QueryRow(ctx, sqlGetHold, reservationID))
		if errors.Is(err, pgx.ErrNoRows) {
			return meter.ErrReservationNotFound
		}
		out = h.reservation()
		return err
	})
	return out, err
}

// sqlListHolds pages a capability's holds soonest to expire first, ties by
// id, which PostgreSQL compares bytewise, as limes orders ids.
const sqlListHolds = `
SELECT ` + sqlHoldColumns + ` FROM limes.reservations
WHERE capability_id = $1
  AND ($2::pg_catalog.timestamptz IS NULL OR (expires_at, id) > ($2, $3))
ORDER BY expires_at, id
LIMIT $4`

// sqlListTenantHolds pages a tenant's holds in sqlListHolds' order.
const sqlListTenantHolds = `
SELECT ` + sqlHoldColumns + ` FROM limes.reservations
WHERE tenant_id = $1
  AND ($2::pg_catalog.timestamptz IS NULL OR (expires_at, id) > ($2, $3))
ORDER BY expires_at, id
LIMIT $4`

// ListReservations returns the capability's own holds a page at a time.
func (s *UsageStore) ListReservations(ctx context.Context, req meter.ListReservationsRequest) (limes.Page[meter.Reservation], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[meter.Reservation]{}, err
	}
	return s.listHolds(ctx, s.inReadTx, sqlListHolds, req.CapabilityID, req.Cursor, req.Limit)
}

// ListTenantReservations implements meter.TenantReservationLister: the
// tenant's holds a page at a time, read under a scope that admits it.
func (s *UsageStore) ListTenantReservations(ctx context.Context, req meter.ListTenantReservationsRequest) (limes.Page[meter.Reservation], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[meter.Reservation]{}, err
	}
	inTx := func(ctx context.Context, fn func(pgx.Tx) error) error { return s.inTenantReadTx(ctx, req.TenantID, fn) }
	return s.listHolds(ctx, inTx, sqlListTenantHolds, req.TenantID, req.Cursor, req.Limit)
}

// listHolds is a page, past cursor, of the holds query selects by key,
// read in a transaction inTx opens.
func (s *UsageStore) listHolds(ctx context.Context, inTx func(context.Context, func(pgx.Tx) error) error, query string, key uuid.UUID, cursor string, pageLimit int) (limes.Page[meter.Reservation], error) {
	var after holdPlace
	if cursor != "" {
		p, err := parseHoldPlace(cursor)
		if err != nil {
			return limes.Page[meter.Reservation]{}, err
		}
		after = p
	}
	limit := limes.PageLimit(pageLimit)
	var holds []hold
	err := inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, key, after.expiresOrNil(), after.id, limit+1)
		if err != nil {
			return err
		}
		holds, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (hold, error) { return scanHold(row) })
		return err
	})
	if err != nil {
		return limes.Page[meter.Reservation]{}, err
	}
	out := make([]meter.Reservation, 0, len(holds))
	for _, h := range holds {
		out = append(out, h.reservation())
	}
	if len(out) <= limit {
		return limes.Page[meter.Reservation]{Items: out}, nil
	}
	out = out[:limit]
	last := out[len(out)-1]
	return limes.Page[meter.Reservation]{Items: out, Next: holdPlace{expires: last.ExpiresAt, id: last.ID}.String()}, nil
}

// holdPlace is a hold's place in ListReservations' order, and the cursor:
// its expiry and id.
type holdPlace struct {
	expires time.Time
	id      uuid.UUID
}

func (p holdPlace) expiresOrNil() *time.Time {
	if p.expires.IsZero() {
		return nil
	}
	return &p.expires
}

// holdCursorSep separates a cursor's fields: the expiry's Unix seconds, its
// microseconds within the second, and the id.
const holdCursorSep = "_"

// holdCursorFields is how many fields a cursor has.
const holdCursorFields = 3

// microsPerSecond bounds a cursor's microseconds.
const microsPerSecond = int64(time.Second / time.Microsecond)

// The years a cursor's time may fall in, as a time Go formats and every
// expiry the store writes do: a cursor past them is refused as the
// client's, never handed to PostgreSQL, whose timestamptz range it may
// leave.
const (
	cursorFirstYear = 1
	cursorLastYear  = 9999
)

// cursorFirstUnix and cursorLastUnix are the seconds of the first and the
// last instant of those years.
var (
	cursorFirstUnix = time.Date(cursorFirstYear, time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
	cursorLastUnix  = time.Date(cursorLastYear+1, time.January, 1, 0, 0, 0, 0, time.UTC).Unix() - 1
)

func (p holdPlace) String() string {
	return strings.Join([]string{
		strconv.FormatInt(p.expires.Unix(), 10),
		strconv.FormatInt(int64(p.expires.Nanosecond())/int64(time.Microsecond), 10),
		p.id.String(),
	}, holdCursorSep)
}

func parseHoldPlace(cursor string) (holdPlace, error) {
	invalid := fmt.Errorf("%w: pgstore: cursor %q", limes.ErrInvalidRequest, cursor)
	fields := strings.Split(cursor, holdCursorSep)
	if len(fields) != holdCursorFields {
		return holdPlace{}, invalid
	}
	sec, err1 := strconv.ParseInt(fields[0], 10, 64)
	usec, err2 := strconv.ParseInt(fields[1], 10, 64)
	id, err3 := uuid.Parse(fields[2])
	if err1 != nil || err2 != nil || err3 != nil || usec < 0 || usec >= microsPerSecond || sec < cursorFirstUnix || sec > cursorLastUnix {
		return holdPlace{}, invalid
	}
	return holdPlace{expires: time.Unix(sec, usec*int64(time.Microsecond)).UTC(), id: id}, nil
}

const sqlGetUsage = `SELECT request_count, spent, reserved, unit_code, reserved_requests FROM limes.usage WHERE capability_id = $1`

// GetUsage returns a capability's counters, its children's included.
func (s *UsageStore) GetUsage(ctx context.Context, capID uuid.UUID) (meter.Usage, error) {
	u := meter.Usage{CapabilityID: capID}
	err := s.inReadTx(ctx, func(tx pgx.Tx) error {
		var spent, reserved int64
		err := tx.QueryRow(ctx, sqlGetUsage, capID).Scan(&u.RequestCount, &spent, &reserved, &u.UnitCode, &u.ReservedRequests)
		if errors.Is(err, pgx.ErrNoRows) {
			return meter.ErrUsageNotFound
		}
		u.SpentAmount, u.ReservedAmount = limes.Nanos(spent), limes.Nanos(reserved)
		return err
	})
	if err != nil {
		return meter.Usage{}, err
	}
	return u, nil
}

const sqlCopyUsage = `
SELECT revocation_id, capability_id, request_count, spent, reserved
FROM limes.copy_usage WHERE capability_id = $1 AND revocation_id = ANY ($2)`

// CopyUsage returns the counters of each copy named that has been used.
func (s *UsageStore) CopyUsage(ctx context.Context, req meter.CopyUsageRequest) (meter.CopyUsageResult, error) {
	if err := req.Validate(); err != nil {
		return meter.CopyUsageResult{}, err
	}
	var out []meter.CopyUsage
	err := s.inReadTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sqlCopyUsage, req.CapabilityID, req.RevocationIDs)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (meter.CopyUsage, error) {
			var c meter.CopyUsage
			var spent, reserved int64
			err := row.Scan(&c.RevocationID, &c.CapabilityID, &c.RequestCount, &spent, &reserved)
			c.SpentAmount, c.ReservedAmount = limes.Nanos(spent), limes.Nanos(reserved)
			return c, err
		})
		return err
	})
	if err != nil {
		return meter.CopyUsageResult{}, err
	}
	if len(out) == 0 {
		out = nil
	}
	return meter.CopyUsageResult{Copies: out}, nil
}

// GetTenantBudget returns a tenant's aggregate.
func (s *UsageStore) GetTenantBudget(ctx context.Context, tenantID uuid.UUID) (meter.TenantBudget, error) {
	var out meter.TenantBudget
	err := s.inTenantReadTx(ctx, tenantID, func(tx pgx.Tx) error {
		b, err := readTenant(ctx, tx, sqlGetTenant, tenantID)
		if err != nil {
			return err
		}
		if !b.persisted {
			return meter.ErrTenantBudgetNotFound
		}
		out = b.budget()
		return nil
	})
	return out, err
}

// sqlSummedTenants reads every tenant's aggregate as its row and the sum of
// its stripes together, in one statement and so of one snapshot
// (docs/adr/0022-unlimited-tenant-aggregate.md, Decision 5): the spend and
// the holds clamped at zero, as max0 clamps the row's, and UpdatedAt the
// latest of the row's and the stripes'.
const sqlSummedTenants = `
SELECT b.tenant_id, b.ceiling_max, b.ceiling_unlimited,
       GREATEST(b.spent + COALESCE(s.spent, 0), 0)::bigint AS spent,
       GREATEST(b.reserved + COALESCE(s.reserved, 0), 0)::bigint AS reserved,
       b.unit_code, b.period_start, b.period_end,
       GREATEST(b.updated_at, s.updated_at) AS updated_at, b.resource_version, b.period
FROM limes.tenant_budgets b
LEFT JOIN LATERAL (
    SELECT sum(x.spent) AS spent, sum(x.reserved) AS reserved, max(x.updated_at) AS updated_at
    FROM limes.tenant_budget_stripes x WHERE x.tenant_id = b.tenant_id
) s ON true`

const sqlGetTenant = sqlSummedTenants + `
WHERE b.tenant_id = $1`

// readTenant reads one aggregate with query, sqlGetTenant or sqlLockTenant.
func readTenant(ctx context.Context, tx pgx.Tx, query string, tenantID uuid.UUID) (budgetRow, error) {
	return scanTenant(tx.QueryRow(ctx, query, tenantID), tenantID)
}

// scanTenant reads one aggregate of tenantID from row; an unpersisted one
// when there is none.
func scanTenant(row pgx.Row, tenantID uuid.UUID) (budgetRow, error) {
	b := budgetRow{tenantID: tenantID}
	var ceilingMax, spent, reserved int64
	err := row.Scan(
		&b.tenantID, &ceilingMax, &b.ceiling.Unlimited, &spent, &reserved, &b.unit,
		&b.start, &b.end, &b.updated, &b.version, &b.period)
	if errors.Is(err, pgx.ErrNoRows) {
		return budgetRow{tenantID: tenantID}, nil
	}
	if err != nil {
		return budgetRow{}, err
	}
	b.ceiling.Max, b.spent, b.reserved, b.persisted = limes.Nanos(ceilingMax), limes.Nanos(spent), limes.Nanos(reserved), true
	return b, nil
}

// SetTenantBudget upserts a tenant's ceiling under its version guard.
func (s *UsageStore) SetTenantBudget(ctx context.Context, req meter.SetTenantBudgetRequest) (meter.TenantBudget, error) {
	if err := req.Validate(); err != nil {
		return meter.TenantBudget{}, err
	}
	var out meter.TenantBudget
	set := func() error {
		return s.retryDeadlock(ctx, string(settledReset), func() error {
			return s.inTenantTx(ctx, req.TenantID, func(tx pgx.Tx) error {
				// Alone on the tenant, the call sees none of its calls in
				// flight, and none starts until it commits: no call reads the
				// aggregate as it was, stripes after the fold, or charges
				// against the ceiling it replaces.
				if err := s.takeTenantAlone(ctx, tx, req.TenantID); err != nil {
					return err
				}
				// A reset closes the period: what the tenant's leases spent is
				// the closing period's, so they are settled into it first, in
				// the reset's own transaction, which a lease opening meanwhile
				// waits for rather than slipping in between.
				if req.ResetSpend {
					if err := s.settleTenantLeases(ctx, tx, req.TenantID); err != nil {
						return err
					}
				}
				var err error
				out, err = s.setTenantBudget(ctx, tx, req)
				return err
			})
		})
	}
	if !req.ResetSpend {
		return out, set()
	}
	err := s.settledThen(ctx, settledReset, settledNothing, set)
	return out, err
}

// settledNothing is the settle step of a call that settles in its own
// transaction (settledThen).
func settledNothing() error { return nil }

// settleTenantLeases settles every open lease of tenant in tx, their
// counters and the tenant's aggregate locked first, together.
func (s *UsageStore) settleTenantLeases(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	leases, err := readLeases(ctx, tx, sqlTenantLeases, tenant)
	if err != nil || len(leases.holders) == 0 {
		return err
	}
	return s.settleAndRelease(ctx, tx, settledReset, leases, nil, false)
}

// leasesToSettle are the leases a call settles in its own transaction:
// their holders, with the ancestors each lease was held against when read,
// and the counters and tenant aggregates settling them writes, which the
// call locks with its own, together, in the order every call takes. A lease
// that opens meanwhile waits for the call; one that opened between the read
// of the leases and the lock is found by the call's check, and the call
// runs again (errLeaseOpened).
type leasesToSettle struct {
	holders, counters, tenants []uuid.UUID
	// ancestors are by holder, in holders' order.
	ancestors [][]uuid.UUID
}

// readLeases reads the leaseholders query names with arg, and what settling
// each writes.
func readLeases(ctx context.Context, tx pgx.Tx, query string, arg any) (leasesToSettle, error) {
	var l leasesToSettle
	rows, err := tx.Query(ctx, query, arg)
	if err != nil {
		return l, err
	}
	holders, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return l, err
	}
	for _, holder := range holders {
		var tenant uuid.UUID
		var unit string
		var read leaseColumns
		err := tx.QueryRow(ctx, sqlReadLease, holder).Scan(append([]any{&tenant, &unit}, read.dest()...)...)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return l, err
		}
		l.holders = append(l.holders, holder)
		l.ancestors = append(l.ancestors, read.ancestors)
		l.counters = append(append(l.counters, holder), read.ancestors...)
		l.tenants = append(l.tenants, tenant)
	}
	return l, nil
}

// setTenantBudget is SetTenantBudget in tx.
func (s *UsageStore) setTenantBudget(ctx context.Context, tx pgx.Tx, req meter.SetTenantBudgetRequest) (meter.TenantBudget, error) {
	if err := notErased(ctx, tx, req.TenantID); err != nil {
		return meter.TenantBudget{}, err
	}
	// The aggregate is created, with no unit yet, before it is locked:
	// locking a row that is not there locks nothing, and a first charge
	// that created it meanwhile would be overwritten by the write below.
	// Created here, the call waits for that charge and reads its counts.
	if _, err := tx.Exec(ctx, sqlCreateTenant, req.TenantID, "", s.clock()); err != nil {
		return meter.TenantBudget{}, err
	}
	// The stripes are folded into the row before anything reads it: the
	// ceiling is checked, and a reset closes the period, on the whole
	// spend. Under the tenant's lock alone no call of it stripes
	// meanwhile; the fold is no change of the ceiling, and keeps the
	// version.
	if err := s.foldTenant(ctx, tx, meter.StoreOperationSetTenantBudget, req.TenantID); err != nil {
		return meter.TenantBudget{}, err
	}
	b, err := lockTenant(ctx, tx, req.TenantID)
	if err != nil {
		return meter.TenantBudget{}, err
	}
	// Every lease locks the aggregate once it exists, so none opens between
	// this check and the reset's commit; one that committed before the
	// leases were locked is seen here, and the reset runs again. At a tenant
	// with no aggregate yet, whose first reset this is, a lease of requests
	// alone locks nothing and can open at any point of the transaction; it
	// too is seen here, and once the reset commits the aggregate exists.
	if req.ResetSpend {
		var leased bool
		if err := tx.QueryRow(ctx, sqlTenantLeased, req.TenantID).Scan(&leased); err != nil {
			return meter.TenantBudget{}, err
		}
		if leased {
			return meter.TenantBudget{}, errLeaseOpened
		}
	}
	// A budget with no ceiling set yet expects version 0; an existing one
	// its current version.
	if req.ExpectedVersion != b.version {
		return meter.TenantBudget{}, meter.ErrTenantBudgetVersionMismatch
	}
	// A ceiling that names no unit — the zero one — keeps the tenant's.
	unit := cmp.Or(req.Ceiling.UnitCode, b.unit)
	if err := checkBudgetUnit(b, req, unit); err != nil {
		return meter.TenantBudget{}, err
	}
	now := s.clock()
	c := &counters{tenant: setBudget(b, req, unit, now)}
	if err := c.write(ctx, tx, now, true); err != nil {
		return meter.TenantBudget{}, err
	}
	return c.tenant.budget(), nil
}

// checkBudgetUnit refuses moving b to unit while it counts anything in
// another. A reset closes the spend, never the holds still open in the old
// unit.
func checkBudgetUnit(b budgetRow, req meter.SetTenantBudgetRequest, unit string) error {
	if !b.persisted || b.unit == "" || unit == b.unit {
		return nil
	}
	if b.reserved > 0 || (b.spent > 0 && !req.ResetSpend) {
		return fmt.Errorf("%w: tenant %s has %s counted in %s",
			limes.ErrUnitCodeMismatch, req.TenantID, b.spent+b.reserved, b.unit)
	}
	return nil
}

// setBudget is b set as req asks, in unit, at now, at a new version: a
// reset closes the spend and opens a period.
func setBudget(b budgetRow, req meter.SetTenantBudgetRequest, unit string, now time.Time) budgetRow {
	b.ceiling, b.unit, b.end = req.Ceiling, unit, nil
	if !req.PeriodEnd.IsZero() {
		end := req.PeriodEnd.UTC().Truncate(timeResolution)
		b.end = &end
	}
	if req.ResetSpend {
		b.spent, b.start = 0, now
		b.period++
	}
	if b.start.IsZero() {
		b.start = now
	}
	b.version++
	return b
}

// The classes ListTenantBudgets ranks by: a ceiling of 0 allows nothing and
// leads, a bounded one ranks by its utilization, and an unlimited one has
// none and trails.
const (
	classZero = iota
	classBounded
	classUnlimited
)

// utilizationScale makes spent / max an integer that orders as the fraction
// does: two different fractions with denominators within MaxNanos differ by
// more than 1/MaxNanos², which this scale keeps apart, and equal ones meet.
const utilizationScale = "1e40"

// The rows sqlListTenants keeps, as its $1 names them: never the filter's
// number, which is limes's to renumber.
const (
	keepEvery     = "every"
	keepUnlimited = "unlimited"
	keepAtOrPast  = "at-or-past"
)

// keepOf is the rows f keeps, as sqlListTenants names them. A filter this
// package does not name — one a later limes adds — is refused rather than
// read as another: a filter that narrows must never list every tenant.
func keepOf(f meter.TenantBudgetFilter) (string, error) {
	switch f {
	case meter.TenantBudgetFilterUnspecified, meter.TenantBudgetFilterAll:
		return keepEvery, nil
	case meter.TenantBudgetFilterUnlimited:
		return keepUnlimited, nil
	case meter.TenantBudgetFilterAtOrPast:
		return keepAtOrPast, nil
	}
	return "", fmt.Errorf("%w: pgstore: list tenant budgets: filter %s is not one this store knows", limes.ErrInvalidRequest, f)
}

// sqlListTenants pages the aggregates most at risk first, ties by tenant id,
// after the place ($4 class, $5 spent, $6 max, $7 tenant) when $4 is set.
// $1 is the rows to keep, as keepOf names them, $2 the threshold in basis
// points and $3 the basis points in a whole.
const sqlListTenants = `
WITH ranked AS (
    SELECT b.*,
        CASE WHEN ceiling_unlimited THEN 2 WHEN ceiling_max = 0 THEN 0 ELSE 1 END AS class,
        CASE WHEN NOT ceiling_unlimited AND ceiling_max > 0
             THEN div(spent::numeric * $9::numeric, ceiling_max) ELSE 0 END AS utilization
    FROM (` + sqlSummedTenants + `) b
), place AS (
    SELECT $4::int AS class,
        CASE WHEN $4::int = 1 THEN div($5::bigint::numeric * $9::numeric, $6::bigint) ELSE 0 END AS utilization,
        $7::pg_catalog.uuid AS tenant_id
)
SELECT r.tenant_id, r.ceiling_max, r.ceiling_unlimited, r.spent, r.reserved, r.unit_code,
       r.period_start, r.period_end, r.updated_at, r.resource_version, r.period
FROM ranked r, place p
WHERE CASE $1::pg_catalog.text
        WHEN '` + keepEvery + `' THEN true
        WHEN '` + keepUnlimited + `' THEN r.class = 2
        WHEN '` + keepAtOrPast + `' THEN r.class = 0 OR (r.class = 1 AND r.spent::numeric * $3::numeric >= $2::numeric * r.ceiling_max)
      END
  AND (p.class IS NULL
       OR r.class > p.class
       OR (r.class = p.class AND (r.utilization < p.utilization
           OR (r.utilization = p.utilization AND r.tenant_id > p.tenant_id))))
ORDER BY r.class, r.utilization DESC, r.tenant_id
LIMIT $8`

// ListTenantBudgets returns the aggregates most at risk first.
func (s *UsageStore) ListTenantBudgets(ctx context.Context, req meter.ListTenantBudgetsRequest) (limes.Page[meter.TenantBudget], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	after, err := tenantCursorArgs(req.Cursor)
	if err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	keep, err := keepOf(req.Filter)
	if err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	limit := limes.PageLimit(req.Limit)
	var rows []budgetRow
	// A list across tenants refuses a scope that admits fewer, as the
	// census does: under it the page would read as every tenant's.
	err = s.inEveryTenantReadTx(ctx, func(tx pgx.Tx) error {
		args := append([]any{keep, req.ThresholdBasisPoints, meter.BasisPointsPerWhole}, after...)
		r, err := tx.Query(ctx, sqlListTenants, append(args, limit+1, utilizationScale)...)
		if err != nil {
			return err
		}
		rows, err = pgx.CollectRows(r, scanListedBudget)
		return err
	})
	if err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	return tenantBudgetPage(rows, limit), nil
}

// tenantCursorArgs is the place a tenant budget cursor names, as
// sqlListTenants takes it: its class, nil for none, spent, ceiling and
// tenant.
func tenantCursorArgs(cursor string) ([]any, error) {
	if cursor == "" {
		return []any{(*int)(nil), int64(0), int64(0), uuid.Nil()}, nil
	}
	p, err := parseTenantPlace(cursor)
	if err != nil {
		return nil, err
	}
	return []any{&p.class, int64(p.spent), int64(p.max), p.tenantID}, nil
}

// scanListedBudget reads one listed tenant budget.
func scanListedBudget(row pgx.CollectableRow) (budgetRow, error) {
	var b budgetRow
	var ceilingMax, spent, reserved int64
	err := row.Scan(&b.tenantID, &ceilingMax, &b.ceiling.Unlimited, &spent, &reserved, &b.unit,
		&b.start, &b.end, &b.updated, &b.version, &b.period)
	b.ceiling.Max, b.spent, b.reserved, b.persisted = limes.Nanos(ceilingMax), limes.Nanos(spent), limes.Nanos(reserved), true
	return b, err
}

// tenantBudgetPage is the first limit of rows, and the cursor past the last
// when more follow.
func tenantBudgetPage(rows []budgetRow, limit int) limes.Page[meter.TenantBudget] {
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = placeOf(rows[limit-1]).encode()
	}
	out := make([]meter.TenantBudget, 0, len(rows))
	for _, b := range rows {
		out = append(out, b.budget())
	}
	return limes.Page[meter.TenantBudget]{Items: out, Next: next}
}

// tenantPlace is an aggregate's place in ListTenantBudgets' order, and the
// cursor: its class, the spend and ceiling that give its utilization
// exactly, and its tenant id.
type tenantPlace struct {
	class      int
	spent, max limes.Nanos
	tenantID   uuid.UUID
}

func placeOf(b budgetRow) tenantPlace {
	p := tenantPlace{tenantID: b.tenantID}
	switch {
	case b.ceiling.Unlimited:
		p.class = classUnlimited
	case b.ceiling.Max == 0:
		p.class = classZero
	default:
		p.class, p.spent, p.max = classBounded, b.spent, b.ceiling.Max
	}
	return p
}

// tenantCursorSep separates the cursor's fields; neither a class, an
// integer nor a uuid contains it.
const tenantCursorSep = "|"

// tenantCursorFields is how many fields a cursor has.
const tenantCursorFields = 4

// encode is the cursor as ListTenantBudgets hands it out: opaque, URL-safe.
func (p tenantPlace) encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{
		strconv.Itoa(p.class), strconv.FormatInt(int64(p.spent), 10), strconv.FormatInt(int64(p.max), 10), p.tenantID.String(),
	}, tenantCursorSep)))
}

// parseTenantPlace reads a cursor encode wrote. Anything else is
// ErrInvalidRequest: a class this store does not rank by, a spend or ceiling
// that is negative or past MaxNanos, a bounded place with no ceiling.
func parseTenantPlace(s string) (tenantPlace, error) {
	bad := fmt.Errorf("%w: pgstore: tenant budget cursor %q", limes.ErrInvalidRequest, s)
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return tenantPlace{}, bad
	}
	fields := strings.Split(string(raw), tenantCursorSep)
	if len(fields) != tenantCursorFields {
		return tenantPlace{}, bad
	}
	p, ok := readTenantPlace(fields)
	if !ok {
		return tenantPlace{}, bad
	}
	return p, nil
}

// readTenantPlace reads a cursor's fields — class, spent, ceiling, tenant —
// refusing any out of range, or a ceiling its class contradicts.
func readTenantPlace(fields []string) (tenantPlace, bool) {
	class, err := strconv.Atoi(fields[0])
	if err != nil || class < classZero || class > classUnlimited {
		return tenantPlace{}, false
	}
	spent, err1 := strconv.ParseInt(fields[1], 10, 64)
	ceiling, err2 := strconv.ParseInt(fields[2], 10, 64)
	tenant, err3 := uuid.Parse(fields[3])
	if err := errors.Join(err1, err2, err3); err != nil ||
		limes.Nanos(spent).Validate() != nil || limes.Nanos(ceiling).Validate() != nil ||
		(class == classBounded) != (ceiling > 0) {
		return tenantPlace{}, false
	}
	return tenantPlace{class: class, spent: limes.Nanos(spent), max: limes.Nanos(ceiling), tenantID: tenant}, true
}

const (
	// sqlDueHolds reads the soonest holds past their expiry at $1 — the
	// database's now() when $1 is NULL (conn.dueAt) — at most $2, and locks
	// them in id order, the order every call that locks several takes.
	sqlDueHolds = `
SELECT ` + sqlHoldColumns + ` FROM limes.reservations
WHERE id IN (
    SELECT id FROM limes.reservations
    WHERE expires_at <= coalesce($1::pg_catalog.timestamptz, now())
    ORDER BY expires_at, id
    LIMIT $2)
ORDER BY id
FOR UPDATE`

	// sqlHoldsNaming locks every hold of the capabilities $1 or naming one
	// of them as an ancestor, in id order, before any counter is: dropping
	// those capabilities releases the first and rewrites the second.
	sqlHoldsNaming = `
SELECT ` + sqlHoldColumns + ` FROM limes.reservations
WHERE capability_id = ANY ($1) OR ancestors && $1
ORDER BY id
FOR UPDATE`

	// sqlOrphans are the capabilities with counters or holds and no record,
	// in id order so batches repeat.
	sqlOrphans = `
SELECT id FROM (
    SELECT capability_id AS id FROM limes.usage
    UNION
    SELECT capability_id FROM limes.reservations
) o
WHERE NOT EXISTS (SELECT 1 FROM ` + lineageView + ` c WHERE c.id = o.id)
ORDER BY id
LIMIT $1`

	// sqlDeleteUsage drops the counters of $1 that hold no lease; one that
	// does waits for its lease's settlement (dropUsage).
	sqlDeleteUsage = `DELETE FROM limes.usage WHERE capability_id = ANY ($1) AND lease_id IS NULL`

	// sqlUsageLeft is whether any counters or holds of $1 remain.
	sqlUsageLeft = `
SELECT EXISTS (SELECT 1 FROM limes.usage WHERE capability_id = ANY ($1))
    OR EXISTS (SELECT 1 FROM limes.reservations WHERE capability_id = ANY ($1))`

	// sqlTenantLeased is whether tenant $1 has a lease open.
	sqlTenantLeased = `SELECT EXISTS (SELECT 1 FROM limes.usage WHERE tenant_id = $1 AND lease_id IS NOT NULL)`

	sqlDeleteCopies = `DELETE FROM limes.copy_usage WHERE capability_id = ANY ($1)`

	// sqlDeleteBumps drops the keyed bumps of $1 (044_keyed_bumps.sql).
	sqlDeleteBumps = `DELETE FROM limes.bumps WHERE capability_id = ANY ($1)`

	// sqlForgetAncestors strikes dropped capabilities from the ancestors of
	// the holds that remain: releasing or settling one later must not write
	// a dropped row back.
	sqlForgetAncestors = `
UPDATE limes.reservations
SET ancestors = coalesce(
    (SELECT array_agg(a ORDER BY n) FROM unnest(ancestors) WITH ORDINALITY AS t (a, n) WHERE a <> ALL ($1)),
    '{}')
WHERE ancestors && $1`
)

// ReleaseExpired releases the holds past their expiry, oldest first, in one
// transaction, then settles the leases past theirs, each in a transaction
// of its own. A scope that admits no tenant is refused with
// limes.ErrScopeMismatch, rather than releasing nothing on every call.
func (s *UsageStore) ReleaseExpired(ctx context.Context, req meter.ReleaseExpiredRequest) (meter.ReleaseExpiredResult, error) {
	if err := req.Validate(); err != nil {
		return meter.ReleaseExpiredResult{}, err
	}
	limit := meter.HousekeepingLimit(req.Limit)
	var released int64
	err := s.retryDeadlock(ctx, string(meter.StoreOperationReleaseExpired), func() error {
		return s.inHousekeepingTx(ctx, func(tx pgx.Tx) error {
			holds, err := collectHolds(ctx, tx, sqlDueHolds, s.dueAt(), limit)
			if err != nil {
				return err
			}
			if err := s.releaseHolds(ctx, tx, holds, true); err != nil {
				return err
			}
			released = int64(len(holds))
			return nil
		})
	})
	if err != nil {
		return meter.ReleaseExpiredResult{}, err
	}
	settled, _, err := s.settleEach(ctx, meter.StoreOperationReleaseExpired, func(fn func(pgx.Tx) error) error { return s.inTx(ctx, fn) }, sqlDueLeases, s.dueAt(), limit)
	res := meter.ReleaseExpiredResult{Released: released, SettledLeases: int64(len(settled))}
	return res, err
}

func collectHolds(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]hold, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (hold, error) { return scanHold(row) })
}

// releaseHolds releases each of holds, locked, from every counter that
// still holds it, and deletes them, as settleAndRelease does with no lease
// to settle.
func (s *UsageStore) releaseHolds(ctx context.Context, tx pgx.Tx, holds []hold, last bool) error {
	if len(holds) == 0 {
		return nil
	}
	return s.settleAndRelease(ctx, tx, "", leasesToSettle{}, holds, last)
}

// settleAndRelease settles leases, for op, and releases holds, locked, and
// deletes them: every counter that writes is locked and read together first
// (lockReleased), the settlements and releases summed in memory, and all of
// it written in one batch, with COMMIT when last — a batch of any size takes
// as many round trips as one hold.
//
// The tenants' stripes are folded once, by that lock, and none is written
// after it: a call that wrote or folded a stripe while it held the aggregate
// or another stripe would wait on a second fold, ReleaseExpired's say, that
// waits on it.
func (s *UsageStore) settleAndRelease(ctx context.Context, tx pgx.Tx, op meter.StoreOperation, leases leasesToSettle, holds []hold, last bool) error {
	r, err := lockReleased(ctx, tx, holds, leases)
	if err != nil {
		return err
	}
	s.logBulkFold(ctx, r.folded)
	settled, err := r.settle(leases)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(holds))
	for _, h := range holds {
		r.release(h)
		ids = append(ids, h.id)
	}
	writes := r.writes(s.clock())
	for _, holder := range settled {
		writes = append(writes, heldStmt{sql: sqlClearLease, args: []any{holder}})
	}
	if len(ids) > 0 {
		writes = append(writes, heldStmt{sql: sqlDeleteHolds, args: []any{ids}})
	}
	if err := sendWrites(ctx, tx, writes, last); err != nil {
		return err
	}
	if len(leases.holders) > 0 {
		for _, tenant := range sortedUnique(leases.tenants) {
			s.reportTenantWait(ctx, lockRequest{op: op, tenantID: tenant}, r.waits[tenant])
		}
		s.log.InfoContext(ctx, "pgstore: settled the leases a call must not leave open", slog.String(logKeyOp, string(op)), slog.Int(logKeyLeases, len(settled)))
	}
	return nil
}

// sqlDeleteHolds deletes the holds $1.
const sqlDeleteHolds = `DELETE FROM limes.reservations WHERE id = ANY ($1)`

// releasedRows are the counters releasing holds writes, as lockReleased
// read them.
type releasedRows struct {
	usage map[uuid.UUID]*usageRow
	// copies are by capability, then revocation id.
	copies  map[uuid.UUID]map[string]*copyRow
	tenants map[uuid.UUID]*budgetRow
	// folded is how many stripes the lock folded into the tenants'
	// aggregates.
	folded int64
	// waits is how long locking each tenant's aggregate took, by the
	// database's clock.
	waits map[uuid.UUID]time.Duration
}

// settle settles on r each lease of leases still held, as it stands now
// that its row is locked, and returns the holders whose lease it settled.
// A lease held against other ancestors than when it was read, which r may
// not hold, is errLeaseOpened: the call runs again.
func (r *releasedRows) settle(leases leasesToSettle) ([]uuid.UUID, error) {
	var settled []uuid.UUID
	for i, holder := range leases.holders {
		self, ok := r.usage[holder]
		if !ok || !self.lease.held() {
			continue
		}
		if !slices.Equal(self.lease.ancestors, leases.ancestors[i]) {
			return nil, errLeaseOpened
		}
		c := &counters{usage: r.usage}
		t := r.tenants[leases.tenants[i]]
		c.tenant = *t
		settleLeaseInto(c, self, self.lease)
		*t = c.tenant
		settled = append(settled, holder)
	}
	return settled, nil
}

// release returns h to every counter of r that still holds it, as
// releaseHold returns it to its own.
func (r *releasedRows) release(h hold) {
	c := &counters{usage: r.usage, copies: r.copies[h.capID]}
	t, ok := r.tenants[h.tenantID]
	if ok {
		c.tenant = *t
	}
	applyHold(c, h, -1)
	if ok {
		*t = c.tenant
	}
}

// writes are the statements that write r, at now: every usage and copy
// counter, and the aggregate of each tenant that has one.
func (r *releasedRows) writes(now time.Time) []heldStmt {
	var out []heldStmt
	for _, id := range sortedUnique(slices.Collect(maps.Keys(r.tenants))) {
		if t := r.tenants[id]; t.persisted {
			t.updated = now
			out = append(out, writeTenantStmt(*t))
		}
	}
	if len(r.usage) > 0 {
		out = append(out, writeUsageStmt(slices.Collect(maps.Values(r.usage))))
	}
	var copies []*copyRow
	for _, byID := range r.copies {
		copies = append(copies, slices.Collect(maps.Values(byID))...)
	}
	if len(copies) > 0 {
		out = append(out, writeCopiesStmt(copies))
	}
	return out
}

// lockReleased locks and reads every counter releasing holds writes, and
// those of leases, before any is written, in one batch and in the one order
// every call takes: the counters of every capability the holds are on or
// under, together, in capability id order, then each capability's copies,
// then the tenants' aggregates in tenant id order.
// Locked hold by hold instead, each hold's would be in order and the
// transaction's would not: one hold's root, then another's middle, against
// a call that holds the middle and waits for the root.
func lockReleased(ctx context.Context, tx pgx.Tx, holds []hold, leases leasesToSettle) (*releasedRows, error) {
	tenants, counterIDs := slices.Clone(leases.tenants), slices.Clone(leases.counters)
	copies := map[uuid.UUID][][]byte{}
	for _, h := range holds {
		tenants = append(tenants, h.tenantID)
		counterIDs = append(counterIDs, h.capID)
		counterIDs = append(counterIDs, h.ancestors...)
		copies[h.capID] = append(copies[h.capID], copyIDs(h.copies)...)
	}
	copyCaps := slices.DeleteFunc(sortedUnique(slices.Collect(maps.Keys(copies))), func(id uuid.UUID) bool { return len(copies[id]) == 0 })
	tenants = sortedUnique(tenants)
	b := &pgx.Batch{}
	b.Queue(sqlLockUsage, sortedUnique(counterIDs))
	for _, capID := range copyCaps {
		b.Queue(sqlLockCopies, capID, copies[capID])
	}
	for _, t := range tenants {
		b.Queue(sqlClock)
		b.Queue(sqlFoldStripes, t, false)
		b.Queue(sqlLockTenant, t)
		b.Queue(sqlClock)
	}
	br := tx.SendBatch(ctx, b)
	r, err := readReleased(br, copyCaps, tenants)
	return r, errors.Join(err, br.Close())
}

// readReleased reads lockReleased's batch from br.
func readReleased(br pgx.BatchResults, copyCaps, tenants []uuid.UUID) (*releasedRows, error) {
	r := &releasedRows{usage: map[uuid.UUID]*usageRow{}, copies: map[uuid.UUID]map[string]*copyRow{}, tenants: map[uuid.UUID]*budgetRow{}, waits: map[uuid.UUID]time.Duration{}}
	rows, err := br.Query()
	if err != nil {
		return nil, err
	}
	usage, err := pgx.CollectRows(rows, scanUsage)
	if err != nil {
		return nil, err
	}
	for _, u := range usage {
		r.usage[u.id] = u
	}
	for _, capID := range copyCaps {
		rows, err := br.Query()
		if err != nil {
			return nil, err
		}
		scanned, err := pgx.CollectRows(rows, scanCopy)
		if err != nil {
			return nil, err
		}
		byID := map[string]*copyRow{}
		for _, c := range scanned {
			byID[string(c.revocationID)] = c
		}
		r.copies[capID] = byID
	}
	for _, id := range tenants {
		var before, after time.Time
		if err := br.QueryRow().Scan(&before); err != nil {
			return nil, err
		}
		folded, err := scanFold(br.QueryRow())
		r.folded += folded
		if err != nil {
			return nil, err
		}
		t, err := scanTenant(br.QueryRow(), id)
		if err != nil {
			return nil, err
		}
		r.tenants[id] = &t
		if err := br.QueryRow().Scan(&after); err != nil {
			return nil, err
		}
		r.waits[id] = max(after.Sub(before), 0)
	}
	return r, nil
}

// sortedUnique is ids in id order, each once.
func sortedUnique(ids []uuid.UUID) []uuid.UUID {
	ids = slices.Clone(ids)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return slices.Compact(ids)
}

// logKeyLeases is how many leases a call settled, as a log line counts.
const logKeyLeases = "leases"

// settleAttempts bounds how often a call that settles leases before it acts
// settles them again, for leases or holds opened in between.
const settleAttempts = 3

// errLeaseOpened is a call's own transaction finding a lease or a hold
// opened since the call settled or listed those before it.
var errLeaseOpened = fmt.Errorf("%w: pgstore: a lease or a hold was opened after a call settled those before it", limes.ErrInternal)

// The calls settledThen runs, as a log line names them.
const (
	settledReset        = meter.StoreOperationSetTenantBudget
	settledDeleteUsage  = meter.StoreOperationDeleteUsage
	settledPurgeOrphans = meter.StoreOperationPurgeOrphans
)

// settledThen runs settle, which settles the leases op must not outlive,
// then act, op's own transaction; when act finds a lease or a hold opened
// in between, it has rolled back, and both run again, at most settleAttempts
// times in all. Past them the call is refused as limes.ErrConflict.
func (s *UsageStore) settledThen(ctx context.Context, op meter.StoreOperation, settle, act func() error) error {
	for attempt := 1; ; attempt++ {
		if err := settle(); err != nil {
			return err
		}
		err := act()
		if !errors.Is(err, errLeaseOpened) {
			return err
		}
		if attempt == settleAttempts {
			s.log.ErrorContext(ctx, "pgstore: leases or holds kept opening while a call settled them", slog.String(logKeyOp, string(op)), slog.Int(logKeyAttempts, attempt))
			return fmt.Errorf("%w: %s: leases or holds kept opening while it settled them", limes.ErrConflict, op)
		}
		s.log.WarnContext(ctx, "pgstore: settling a lease or a hold opened while a call settled them", slog.String(logKeyOp, string(op)), slog.Int(logKeyAttempts, attempt))
	}
}

// DeleteUsage drops a capability's counters, its copies' and its keyed
// bumps, settling its lease and those below it and releasing its holds
// first: nothing could settle or release them once it is gone.
func (s *UsageStore) DeleteUsage(ctx context.Context, req meter.DeleteUsageRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	// Its lease and those below it are settled in the drop's own
	// transaction: the ancestors and the tenant they hold budget of are
	// charged and released, none is left charging under a hold the
	// restarted counters no longer keep, and a lease opening meanwhile
	// waits for the drop rather than slipping in between.
	drop := func() error {
		return s.retryDeadlock(ctx, string(settledDeleteUsage), func() error {
			return s.inTx(ctx, func(tx pgx.Tx) error {
				ids := []uuid.UUID{req.CapabilityID}
				leases, err := readLeases(ctx, tx, sqlLeasesFrom, req.CapabilityID)
				if err != nil {
					return err
				}
				if err := s.dropUsage(ctx, tx, ids, leases); err != nil {
					return err
				}
				// Its counters restart, and its keyed bumps with them; an
				// orphan's, which PurgeOrphans drops, stay to replay.
				if _, err := tx.Exec(ctx, sqlDeleteBumps, ids); err != nil {
					return err
				}
				var below bool
				if err := tx.QueryRow(ctx, sqlLeasedBelow, ids).Scan(&below); err != nil {
					return err
				}
				if below {
					return errLeaseOpened
				}
				return nil
			})
		})
	}
	// No lease is left to forget the capability: the drop refused one held
	// against it (sqlLeasedBelow), and one opened since holds against the
	// counters restarted for it, which its settlement must reach.
	return s.settledThen(ctx, settledDeleteUsage, settledNothing, drop)
}

// PurgeOrphans drops the counters of capabilities no longer on record, as
// DeleteUsage does, a batch at a time, and forgets the erase mark of each
// erased tenant none of whose records is left. A scope that admits no
// tenant is refused with limes.ErrScopeMismatch, rather than purging nothing
// on every call.
func (s *UsageStore) PurgeOrphans(ctx context.Context, req meter.PurgeOrphansRequest) (meter.PurgeOrphansResult, error) {
	if err := req.Validate(); err != nil {
		return meter.PurgeOrphansResult{}, err
	}
	limit := meter.HousekeepingLimit(req.Limit)
	// The orphans' leases first, each in a transaction of its own, and
	// again should one open before their counters go.
	scoped := func(fn func(pgx.Tx) error) error { return s.inHousekeepingTx(ctx, fn) }
	settle := func() error {
		_, _, err := s.settleEach(ctx, meter.StoreOperationPurgeOrphans, scoped, sqlOrphanLeases, limit)
		return err
	}
	var purged int64
	var dropped []uuid.UUID
	drop := func() error {
		return s.retryDeadlock(ctx, string(settledPurgeOrphans), func() error {
			return scoped(func(tx pgx.Tx) error {
				return s.dropOrphans(ctx, tx, limit, &purged, &dropped)
			})
		})
	}
	err := s.settledThen(ctx, settledPurgeOrphans, settle, drop)
	if err != nil {
		return meter.PurgeOrphansResult{}, err
	}
	if err := s.forgetLeaseAncestors(ctx, dropped); err != nil {
		return meter.PurgeOrphansResult{Purged: purged}, err
	}
	return meter.PurgeOrphansResult{Purged: purged}, nil
}

// dropOrphans drops the counters of at most limit capabilities no longer
// on record in tx, and says how many and which.
func (s *UsageStore) dropOrphans(ctx context.Context, tx pgx.Tx, limit int, purged *int64, dropped *[]uuid.UUID) error {
	if _, err := tx.Exec(ctx, sqlForgetErased); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, sqlOrphans, limit)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	*purged, *dropped = int64(len(ids)), ids
	if len(ids) == 0 {
		return nil
	}
	return s.dropUsage(ctx, tx, ids, leasesToSettle{})
}

// dropUsage settles leases and releases the holds of ids — first, as each
// writes its ancestors' counters, all of which it locks together first —
// then drops their counters and their copies', and strikes them from the
// ancestors of the holds that remain.
func (s *UsageStore) dropUsage(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, leases leasesToSettle) error {
	if len(leases.holders) > 0 {
		// Settling a lease writes the tenant's aggregate or stripe, under
		// the tenant's erase lock shared: shared here, before any row is
		// locked, as every such call shares it, or a SetTenantBudget or an
		// erase holding it alone and waiting on these rows deadlocks
		// with the drop.
		if _, err := tx.Exec(ctx, sqlShareUsageTenantLocks, eraseLockClass, ids); err != nil {
			return err
		}
	}
	locked, err := collectHolds(ctx, tx, sqlHoldsNaming, ids)
	if err != nil {
		return err
	}
	holds := slices.DeleteFunc(locked, func(h hold) bool { return !slices.Contains(ids, h.capID) })
	if len(leases.holders) > 0 {
		err = s.settleAndRelease(ctx, tx, settledDeleteUsage, leases, holds, false)
	} else {
		err = s.releaseHolds(ctx, tx, holds, false)
	}
	if err != nil {
		return err
	}
	for _, q := range []string{sqlDeleteUsage, sqlDeleteCopies, sqlForgetAncestors} {
		if _, err := tx.Exec(ctx, q, ids); err != nil {
			return err
		}
	}
	// sqlDeleteUsage keeps a row holding a lease, which only one opened
	// since its settlement can: settled first, it must not go unsettled. A
	// hold of ids left was made since the holds were listed, by a Reserve
	// the delete then waited for: it must be released with the counters that
	// held it, or its release later would take another hold's amount off
	// the restarted ones.
	var left bool
	if err := tx.QueryRow(ctx, sqlUsageLeft, ids).Scan(&left); err != nil {
		return err
	}
	if left {
		return errLeaseOpened
	}
	return nil
}

var (
	_ meter.UsageStore      = (*UsageStore)(nil)
	_ meter.CopyUsageReader = (*UsageStore)(nil)
)

var _ meter.TenantReservationLister = (*UsageStore)(nil)
