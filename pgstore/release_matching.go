package pgstore

import (
	"context"
	"strconv"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes/meter"
)

// sqlMatchingHoldsHead and sqlMatchingHoldsTail surround the selectors of
// ReleaseMatching (selectorsSQL and CapabilityID, on the capability c): tenant $1's open
// holds — every tenant's, $1 being NULL — a batch of $2 in id order, each
// of a revoked capability h that is c, or was delegated from it, in its own
// tenant — over the delegation tree on record rather than a hold's
// ancestors, which drop the capabilities whose counters went — locked in
// id order, the order every call that locks several takes.
var sqlMatchingHoldsHead = `
SELECT ` + sqlHoldColumns + ` FROM limes.reservations
WHERE id IN (
    SELECT r.id FROM limes.reservations r
    JOIN ` + lineageView + ` h ON h.id = r.capability_id
    WHERE ($1::pg_catalog.uuid IS NULL OR r.tenant_id = $1) AND h.revoked
      AND EXISTS (
        SELECT 1 FROM ` + lineageView + ` c
        WHERE c.id IN (` + sqlChainUp("r.capability_id") + `) AND c.tenant_id = r.tenant_id`

const sqlMatchingHoldsTail = `)
    ORDER BY r.id
    LIMIT $2)
ORDER BY id
FOR UPDATE`

// ReleaseMatching implements meter.MatchingReleaser, scoped to the
// request's tenant (Config.CheckScope) — or, with AllTenants, to writing
// every tenant (WithAllTenants), any narrower scope refused as
// limes.ErrScopeMismatch: the holds selected are released in one
// transaction, as ReleaseExpired releases its own, their counters locked in
// the one order every call takes, tenant by tenant; then the leases of the
// matching capabilities are settled, each in a transaction of its own. Those locks are on rows, so a batch across
// tenants needs no bound on its tenants, as RevokeMatching's does.
func (s *UsageStore) ReleaseMatching(ctx context.Context, req meter.ReleaseMatchingRequest) (meter.ReleaseMatchingResult, error) {
	if err := req.Validate(); err != nil {
		return meter.ReleaseMatchingResult{}, err
	}
	limit := meter.HousekeepingLimit(req.Limit)
	var tenant any
	inTx := func(fn func(pgx.Tx) error) error { return s.inEveryTenantTx(ctx, fn) }
	if !req.AllTenants {
		tenant = req.TenantID
		inTx = func(fn func(pgx.Tx) error) error { return s.inTenantTx(ctx, req.TenantID, fn) }
	}
	where, args := selectorConditionsSQL(selection{
		subject: req.Subject, onBehalfOf: req.OnBehalfOf, clientID: req.ClientID,
		session: req.Session, subjectIssuer: req.SubjectIssuer, run: req.RunID,
	}, []any{tenant, limit})
	if req.CapabilityID != uuid.Nil() {
		args = append(args, req.CapabilityID)
		where += "\n      AND c.id = $" + strconv.Itoa(len(args))
	}
	var res meter.ReleaseMatchingResult
	err := s.retryDeadlock(ctx, string(meter.StoreOperationReleaseMatching), func() error {
		return inTx(func(tx pgx.Tx) error {
			res = meter.ReleaseMatchingResult{}
			holds, err := collectHolds(ctx, tx, sqlMatchingHoldsHead+where+sqlMatchingHoldsTail, args...)
			if err != nil {
				return err
			}
			if err := s.releaseHolds(ctx, tx, holds, true); err != nil {
				return err
			}
			res.Released = int64(len(holds))
			for _, h := range holds {
				res.Tenants = append(res.Tenants, h.tenantID)
			}
			return nil
		})
	})
	if err != nil {
		return meter.ReleaseMatchingResult{}, err
	}
	// The holds are committed: a failed settlement returns them, and the
	// leases settled before it, with its error, as ReleaseExpired does.
	settled, named, err := s.settleEach(ctx, meter.StoreOperationReleaseMatching, inTx, sqlMatchingLeasesHead+where+sqlMatchingLeasesTail, args...)
	res.SettledLeases = int64(len(settled))
	for _, h := range settled {
		res.Tenants = append(res.Tenants, h.tenantID)
	}
	if len(res.Tenants) > 0 {
		res.Tenants = sortedUnique(res.Tenants)
	}
	// Either batch full, more may match.
	res.More = res.Released >= int64(limit) || named >= limit
	return res, err
}

var _ meter.MatchingReleaser = (*UsageStore)(nil)
