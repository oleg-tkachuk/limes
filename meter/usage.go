package meter

import (
	"context"
	"fmt"
	"time"
	"unicode"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/internal/storable"
)

// UsageStore is everything a consumer implements for runtime accounting. It
// is the union of narrower contracts so that code which only meters (an
// interceptor, a handler) can depend on Meter alone — on RequestCounter
// when it counts requests and spends nothing — a reporter on
// MeterReader, and code which only administers tenant ceilings on
// TenantBudgets.
//
// # A call whose answer is lost
//
// A store over a database can lose the answer to a call after the call's
// commit has left: the connection drops, or the context ends, before the
// database replies. Such a call returns an error matching ErrOutcomeUnknown,
// beside its cause: it may have committed or not, and the store cannot tell.
// Only a call keyed to its cost is safe to send again — Charge with an
// ExternalRef, Bump with an ExternalRef, Reserve with a ReservationID,
// Refund with a RefundID, and Settle, keyed to its reservation: a repeat of one that committed replays
// it and moves nothing, and a repeat of one that did not commits it now. An
// unkeyed call sent again may count twice; one not sent again may never
// count. A store that commits in memory never returns it.
//
// # Growth from 1.0
//
// UsageStore's method set, and that of each interface it is made of, is
// frozen at 1.0: a method added to an interface breaks every store written
// against it. A capability added later arrives as an interface of its own,
// optional, which a caller discovers by a type assertion on the store, as
// Leaser, CopyUsageReader and TenantUsageEraser are.
type UsageStore interface {
	Meter
	MeterReader
	TenantBudgets
	UsageHousekeeping
}

// Meter enforces the request and budget ceilings (Caveats.Requests,
// Caveats.Budget) and keeps the
// charges ledger: a RequestCounter and a BudgetMeter together. Separated
// from Store so the issuance / revocation surface stays focused on identity,
// not runtime state.
//
// # Delegation trees
//
// A capability's counters cover its whole subtree: Bump and Charge
// apply to the capability AND to every ancestor in its delegation chain, and
// each ancestor's own ceiling — read from its stored record, not from the
// caller — must admit the increment. So an orchestrator holding 25.00 that
// delegates 2.00 to each of a hundred workers can still spend 25.00 in total,
// not 200.00. Narrowing at delegation bounds each child; this bounds the sum.
// An ancestor whose record is gone (Store.Purge, after expiry) no longer bounds
// anything — its children expired with it, since a child cannot outlive its
// parent. The capability itself must be on record: Bump, Charge, Reserve and
// Settle refuse one that is not — never recorded, or purged — with
// limes.ErrNotFound, since none of its ancestors' ceilings could be read. A cost
// reported late is charged only while the record lasts, so keep records
// (PurgeRequest.ExpiredFor) as long as costs may still arrive.
//
// # Copies of a Biscuit
//
// A Biscuit's holder can give a copy limits of its own (CopyCeiling), which
// arrive through the Subject of BumpRequest, ChargeRequest and ReserveRequest
// (MeterSubject.Copies). Each is counted under its capability and revocation
// id, apart from its siblings, and checked
// before the capability's ceilings; the capability's counters still take
// every copy's requests and spend. A charge or reservation records the copies
// it debited, so Refund, Settle, Release and ReleaseExpired return to them
// without being handed them again. A Meter that does not count copies must
// not be paired with a verifier that sets BiscuitConfig.MeterCopies.
//
// A holder mints copies offline, as many as it likes, and each one metered
// is a counter the store keeps until the capability's usage goes. So each
// capability bounds the copies counted for it and for every capability
// delegated from it by its quota (limes.Caveats.Copies — the subject's from
// its token, an ancestor's from its record), as it bounds their requests and
// spend, and a store counts at most its own bound of copies per capability
// — its configuration's, or DefaultMaxCopiesPerCapability. Bump, Charge and
// Reserve refuse a call that would take any of these past it as
// ErrCopyLimitExceeded, counting nothing. A copy already counted goes on
// being metered, and it stays counted under the ancestors once its
// capability's usage is dropped (DeleteUsage, PurgeOrphans), as its requests
// and spend do; dropping an ancestor's own usage restarts its count with its
// other counters. A store keeps that count on each capability's counters
// rather than walking its subtree, so admitting a copy costs the length of
// the chain, not the size of the tree.
//
// All methods are concurrency-safe. A rejected call mutates nothing, so a
// retry after rejection is safe. Each method first refuses a request whose
// Validate does, before it reads anything: a store that calls Validate
// enforces a rule added to it without a change of its own.
//
// A store over a database holds at most one connection per call: the reads of
// the lineage, the ceilings and the ledger, the writes, and onCharged all run
// on the one transaction the call opens. A call that takes a second
// connection while it holds its transaction deadlocks once as many
// calls run as the pool has connections — each holds one and waits for
// another — which a large pool under a light load never shows. Run metertest
// against a pool of one or two connections to catch it.
type Meter interface {
	RequestCounter
	BudgetMeter
}

// RequestCounter enforces the request ceilings (Caveats.Requests) alone, as
// Meter describes them: on the capability, on each ancestor still on record
// and on each Biscuit copy. Code that spends nothing through limes depends
// on it alone, and metertest.RunCounter checks a store against it.
//
// It does not enforce Caveats.Budget. A capability whose cost is spent
// outside limes, beside a store held only as a RequestCounter, has no budget
// limes checks; meter its spend with a BudgetMeter.
type RequestCounter interface {
	// Bump increments the request counter of the capability and of
	// each ancestor, and returns the capability's new count. When any
	// ceiling in the chain would be crossed it returns
	// limes.ErrRequestLimitExceeded and nothing is mutated. Under a lease that
	// keeps moving while the call locks it, a store may refuse it as
	// limes.ErrConflict, mutating nothing, for the caller to send again
	// (Leaser).
	//
	// Any rejection, or an error from onBumped, counts nothing. onBumped
	// runs inside the bump, atomically with it, once every ceiling has
	// passed, as onCharged runs inside a charge: it receives a context
	// carrying the store's transaction, which the store's own accessor reads
	// (pgstore.TxFrom; a store with none hands the caller's context on), and
	// the receipt the call will return (Bumped), so a side effect such as an
	// outbox write commits with the count. Pass nil to skip it. It must not
	// call back into the Meter, keeps to that store's database through the
	// transaction it is handed, and is short: the chain's counters are held
	// while it runs. A store that retries a transaction it lost to a deadlock
	// runs onBumped again on the retry, the first run having rolled back with
	// its count, so a side effect outside that transaction is no place for
	// it.
	//
	// With req.ExternalRef set, Bump is idempotent on (CapabilityID,
	// ExternalRef): a bump whose pair was already counted counts nothing,
	// does not run onBumped, and returns that bump's receipt with Replayed
	// set — also once the capability is no longer on record, as Charge
	// replays a charge — for as long as the store keeps the pair: at least
	// MinChargeRetention, as a ledger keeps a charge. LedgerHousekeeping's
	// PurgeCharges removes a keyed bump older than its retention, an erase
	// of the tenant's usage (TenantUsageEraser) the tenant's, and DeleteUsage
	// the capability's, whose counters restart and its keys with them; the
	// pair then counts anew. The pair names one request: arriving again
	// under another TenantID, or under other Biscuit copies than req.Subject
	// carries, it returns ErrExternalRefConflict and counts nothing. Empty:
	// every call counts.
	Bump(ctx context.Context, req BumpRequest, onBumped func(ctx context.Context, b Bumped) error) (BumpReceipt, error)
}

// BudgetMeter enforces the budget ceilings (Caveats.Budget, a tenant's
// aggregate ceiling) and keeps the charges ledger, as Meter describes them.
type BudgetMeter interface {
	// Charge adds req.Amount to the spend counters of the capability, of
	// each ancestor and of the tenant aggregate, writes one charges-ledger
	// row, and runs onCharged — ALL atomically. Checks, in order:
	//
	//   1. Each Biscuit copy's own budget (req.Subject.Copies), innermost
	//      first → limes.ErrBudgetExceeded.
	//   2. The capability's own ceiling (req.Subject.Budget()) →
	//      limes.ErrBudgetExceeded.
	//   3. Each ancestor's ceiling → limes.ErrBudgetExceeded.
	//   4. The tenant aggregate ceiling → limes.ErrTenantBudgetExceeded.
	//
	// Before them, and under either OverrunPolicy, an amount that would take
	// a counter past MaxNanos is ErrCounterOverflow, and a counter that
	// counts in another unit limes.ErrUnitCodeMismatch.
	//
	// Any rejection, or an error from onCharged, leaves every counter and
	// the ledger untouched. onCharged runs inside the charge, atomically
	// with it, once every ceiling has passed. It receives a context carrying
	// the store's transaction, which the store's own accessor reads
	// (pgstore.TxFrom; a store with none hands the caller's context on), and
	// the receipt the call will return (Charged), so
	// a side effect such as an outbox write commits with the spend and names
	// the ChargeID. Whether the ledger row is there yet to read is the
	// store's: pgstore writes it before onCharged runs, memstore after.
	// pgstore does so that what onCharged writes — an outbox row with a
	// foreign key to the ledger, say — sees the charge's row; it costs a
	// round trip, since COMMIT then goes after onCharged rather than with
	// the last writes, and it shortens no lock, which the call holds to
	// COMMIT in either order. Pass
	// nil to skip it. It must not call back into the Meter: an
	// implementation may hold its counters while onCharged runs, so a nested
	// call can wait on itself. A store with transactions runs it inside the
	// locked transaction — the chain's counters and the tenant's aggregate,
	// which every other charge of the tenant waits for — so it is short, and
	// touches only that store's database, through the transaction it is
	// handed: no network call. A store that retries a transaction it lost
	// to a deadlock runs onCharged again on the retry, the first run having
	// rolled back with its charge, so a side effect outside that
	// transaction is no place for it.
	//
	// The returned receipt carries the ledger row's ID; Refund takes it.
	//
	// With req.ExternalRef set, Charge is idempotent on (CapabilityID,
	// ExternalRef): a charge whose pair is already in the ledger moves
	// nothing, does not run onCharged, and returns that charge's receipt
	// with Replayed set — also once the capability is no longer on record,
	// as Settle replays a settled hold — for as long as that charge stays in
	// the ledger: a ledger may remove charges older than a retention of at
	// least MinChargeRetention, and the pair then charges anew. The pair names one cost: arriving again with a
	// different Amount, UnitCode or TenantID, or under other Biscuit copies
	// than req.Subject carries, it returns ErrExternalRefConflict and moves
	// nothing. With req.Overrun = OverrunPolicyRecord, a charge that
	// would cross a ceiling is committed anyway and the receipt reports it
	// (ChargeReceipt.Overrun); see OverrunPolicy.
	//
	// Under a lease that keeps moving while the call locks it, a store may
	// refuse a charge as limes.ErrConflict, moving nothing and running no
	// onCharged; the caller sends it again (Leaser).
	Charge(ctx context.Context, req ChargeRequest, onCharged func(ctx context.Context, c Charged) error) (ChargeReceipt, error)

	// Refund returns spend from one recorded charge to every counter that
	// charge debited (capability, ancestors, tenant aggregate), and records
	// the refund against the charge. req.Remaining refunds whatever
	// remains, which makes a full refund idempotent; a partial refund that
	// would take the total refunded past the charge returns
	// ErrRefundExceedsCharge and changes nothing. An unknown charge ID —
	// never charged, or removed from the ledger past its retention
	// (MinChargeRetention) — returns ErrChargeNotFound, and a request naming neither an Amount nor
	// Remaining, or both, limes.ErrInvalidRequest. The receipt carries the amount
	// actually refunded.
	//
	// A charge counted in a tenant accounting period that has since been
	// closed (SetTenantBudget with ResetSpend) is refunded to the
	// capability, its ancestors and its copies, but not to the tenant
	// aggregate: the current period never counted it.
	// Likewise a counter restarted since the charge (DeleteUsage on a
	// capability still on record) never counted it, and is left alone.
	//
	// With req.RefundID set, Refund is idempotent on it: a refund already
	// on record under the id, of the same charge for the same request — the
	// same Amount, or Remaining again — moves nothing and returns the first
	// receipt, with Replayed set and Amount what that refund returned. The
	// id names one refund: one on record for another charge or another
	// request returns ErrRefundConflict and changes nothing. The key lasts
	// as long as its charge does in the ledger (MinChargeRetention), and
	// goes with it. Without one, a partial refund sent twice refunds twice.
	//
	// onRefunded runs inside the refund, atomically with it, as onCharged
	// runs inside a charge: once the refund's writes are made, before they
	// commit, with a context carrying the store's transaction (read through
	// the store's own accessor, pgstore.TxFrom) and the receipt the call
	// will return (Refunded), so a side effect such as an outbox event
	// commits with the refund. pgstore writes the charge's refunded amount,
	// and a keyed refund's record, before onRefunded runs; memstore after.
	// An error from it leaves every counter, the charge's refunded amount
	// and the RefundID untouched, and is returned. Pass nil to skip it. It
	// must not call back into the Meter, and is short and touches only the
	// store's database, through the transaction it is handed, for the
	// reasons given under Charge. A store that retries a transaction it
	// lost to a deadlock runs it again on the retry, the first run having
	// rolled back with its refund.
	//
	// onRefunded does not run on a replay under req.RefundID, nor when
	// nothing is refunded (Remaining, once nothing remains): a keyed refund
	// of nothing is still recorded, so its retry replays and runs none
	// either. A call that returns ErrOutcomeUnknown is retried under the
	// same RefundID: a first attempt that committed wrote its side effect
	// with it, and the retry replays without running onRefunded; one that
	// did not commit wrote nothing, and the retry refunds and runs it.
	//
	// For a cost only known afterwards, prefer Reserve/Settle: a
	// reservation lapses on its own if the caller never settles it, where
	// an estimate charged up front stays charged.
	Refund(ctx context.Context, req RefundRequest, onRefunded func(ctx context.Context, r Refunded) error) (RefundReceipt, error)

	// Reserve holds req.Amount against the capability, each ancestor and
	// the tenant aggregate, checking every ceiling against spend plus
	// what is already held. Holds count against later charges and
	// reservations exactly as spend does, until the reservation is
	// settled, released or expires. A hold expires req.TTL from now, or with
	// its capability's record if that comes sooner: past it no one can
	// settle the hold. Whether a token has expired is its verifier's to
	// decide, by its own clock and leeway, so a store whose clock is not the
	// verifier's may end the hold up to the leeway past the record's expiry
	// that a verifier may still accept the token for. A capability past
	// that — one a late cost names through StoredMeterSubject — is refused
	// limes.ErrExpired; a store that shares the verifier's clock may refuse it
	// from the record's expiry on.
	// Rejections return the Charge sentinels and hold nothing.
	//
	// With req.ReservationID set, Reserve is idempotent on it: a hold
	// already on record under the id, made for the same request — the same
	// capability, tenant and Biscuit copies, Amount, unit, Op and Actor —
	// moves nothing and is returned as on record, with Replayed set and its
	// ExpiresAt unchanged. The id names one hold: one on record for another
	// request returns ErrReserveConflict and moves nothing, and so does the
	// id of a hold already settled, whose charge carries it. The key holds
	// while the hold, or the charge that settled it, is on record: once the
	// hold is released — by Release, by ReleaseExpired past its expiry, or
	// with its capability's usage — the id may hold anew.
	Reserve(ctx context.Context, req ReserveRequest) (Reservation, error)

	// Settle ends a reservation and charges the actual cost in its place,
	// atomically: the hold is released and req.Amount is charged as
	// Charge would, with onCharged run inside. The actual cost may be
	// below, equal to or above the hold; above it, the excess must fit
	// every ceiling, or Settle returns the Charge sentinel and the
	// reservation stays in place for the caller to settle lower or
	// release — unless req.Overrun is OverrunPolicyRecord, when the cost is
	// charged anyway and the receipt reports it.
	//
	// Settle is idempotent on the reservation: settling one already
	// settled for the same Amount moves nothing, does not run onCharged, and
	// returns the receipt of the charge that settled it, with Replayed set,
	// while that charge stays in the ledger (MinChargeRetention); past it,
	// the reservation is unknown. Settling it again for another Amount returns ErrSettleConflict and
	// moves nothing: the reservation names one cost, and replaying its
	// receipt would report the second as booked. An unknown,
	// released or expired reservation returns ErrReservationNotFound, and so
	// does the zero id, which names none — never a direct charge. So does a
	// reservation made by another capability or tenant, or under other Biscuit copies
	// than req.Subject carries: a hold is settled by the copy that made it,
	// so a copy cannot settle a sibling's hold past its own limits.
	Settle(ctx context.Context, req SettleRequest, onCharged func(ctx context.Context, c Charged) error) (ChargeReceipt, error)

	// Release ends a reservation without charging. Idempotent: releasing
	// one that is gone is a no-op. So is releasing a reservation made by
	// another capability or tenant, or under other Biscuit copies than req.Subject
	// carries: it is none of this subject's, and stays held, so a copy
	// cannot free a sibling's hold to spend past its own limits.
	Release(ctx context.Context, req ReleaseRequest) error
}

// MeterReader reads back what the Meter recorded: charges, reservations and
// counters. A reporter or an admin view depends on it alone.
type MeterReader interface {
	// GetCharge returns one charge of the ledger, by the ChargeID its
	// receipt carried — the id Refund takes. ErrChargeNotFound when there
	// is none.
	GetCharge(ctx context.Context, chargeID uuid.UUID) (ChargeRecord, error)

	// ChargeByRef returns the charge a capability took under an external
	// reference (ChargeRequest.ExternalRef), so a reporter can reconcile
	// its own records with the ledger. ErrChargeNotFound when there is none.
	// It refuses what ChargeByRefRequest.Validate refuses, an empty
	// reference among them: no charge is taken under no name.
	ChargeByRef(ctx context.Context, req ChargeByRefRequest) (ChargeRecord, error)

	// GetReservation returns a reservation still holding budget — open,
	// or expired and not yet released, since until ReleaseExpired runs it
	// still counts (ExpiresAt tells which). ErrReservationNotFound once it
	// is settled or released.
	GetReservation(ctx context.Context, reservationID uuid.UUID) (Reservation, error)

	// ListReservations returns, a page at a time, every reservation
	// GetReservation would return that was made against the capability
	// itself — not its delegated children — soonest to expire first, and
	// holds expiring at the same instant in ascending ID, compared bytewise.
	// It refuses what ListReservationsRequest.Validate refuses.
	ListReservations(ctx context.Context, req ListReservationsRequest) (limes.Page[Reservation], error)

	// GetUsage returns the current snapshot. Returns ErrUsageNotFound when no
	// row exists for the capability — typically means it's never been
	// used (no requests, no charges). For a capability with delegated
	// children the counters include the children's usage.
	GetUsage(ctx context.Context, capID uuid.UUID) (Usage, error)
}

// TenantBudgets administers the tenant-aggregate ceilings Charge enforces.
type TenantBudgets interface {
	// GetTenantBudget returns the tenant-aggregate snapshot. Returns
	// ErrTenantBudgetNotFound when no row exists (tenant has no cap
	// configured AND has never been charged).
	//
	// The aggregate counts from the tenant's first charge or reservation,
	// whether or not a ceiling has been set: Charge, Reserve and a
	// Leaser.Lease of an amount create the row, with no ceiling and
	// ResourceVersion 0, when it is missing. A
	// ceiling set afterwards is measured against that spend and those holds.
	GetTenantBudget(ctx context.Context, tenantID uuid.UUID) (TenantBudget, error)

	// SetTenantBudget upserts the tenant cap. ResetSpend=true rolls
	// the accounting period and zeroes the spend — operators call
	// this on each billing close. ResetSpend=false adjusts the cap
	// mid-cycle without affecting accumulated spend. It refuses what
	// SetTenantBudgetRequest.Validate refuses — a ceiling outside
	// 0..MaxNanos is limes.ErrInvalidAmount — and changes nothing. A ceiling in a
	// unit other than the row's returns limes.ErrUnitCodeMismatch while anything
	// is held in the old unit, or spent in it and not reset. A reset settles
	// the tenant's leases first; a store that cannot keep new ones out
	// meanwhile may refuse it as limes.ErrConflict, changing nothing, and
	// the caller tries again.
	SetTenantBudget(ctx context.Context, req SetTenantBudgetRequest) (TenantBudget, error)

	// ListTenantBudgets returns tenant budget rows; a consumer joins its
	// own tenant data to them by TenantID. Filter picks the rows:
	//   - TenantBudgetFilterUnspecified, TenantBudgetFilterAll: every one.
	//   - TenantBudgetFilterAtOrPast: rows with a ceiling — a bound or 0 — where
	//     spent * BasisPointsPerWhole >= max * ThresholdBasisPoints, in
	//     integers; a ceiling of 0 is
	//     spent through at any threshold. At a threshold of 0, every row
	//     with a ceiling.
	//   - TenantBudgetFilterUnlimited: rows whose ceiling is Unlimited.
	// Limit is the page size, as PageLimit reads it.
	// It refuses what ListTenantBudgetsRequest.Validate refuses, and a store
	// that scopes tenants refuses with limes.ErrScopeMismatch a call whose scope
	// admits fewer than every tenant, as limes.RecordCensus.CountRecords does: under it the
	// page would read as every tenant's while it showed fewer.
	//
	// Rows come most at risk first. Ceilings of 0, which allow nothing,
	// lead; bounded ceilings follow by spent / max descending, compared
	// exactly as fractions — unclamped, so of two tenants past their
	// ceilings the further one leads; unlimited ceilings, with no utilization, trail. Within each,
	// ties go by tenant id. A page ends with a cursor that fetches
	// the next one, empty on the last page. Spend moves between pages, so
	// a tenant may show on two of them, or on none; a cursor is a place in
	// the order, not a snapshot.
	ListTenantBudgets(ctx context.Context, req ListTenantBudgetsRequest) (limes.Page[TenantBudget], error)
}

// A day, and the two spans MinChargeRetention adds up.
const (
	day = 24 * time.Hour
	// billingYear is a year of charges, a leap year's, so a yearly bill is
	// drawn from the ledger itself whichever year it covers.
	billingYear = 366 * day
	// disputeWindow is how long after that a charge may still be disputed
	// and refunded, or a payment retried under its reference.
	disputeWindow = 35 * day
)

// MinChargeRetention is the least a ledger keeps a charge: until then the
// charge's ExternalRef replays it rather than charging again, its settled
// hold replays its receipt, Refund finds it, and SumCharges counts it; a
// keyed bump's ExternalRef replays it for as long. A ledger may remove a
// charge or a keyed bump older than its retention, which is no shorter
// than this, and those promises then lapse for it. Removing charges by hand
// is held to it too. Erasing a tenant (TenantUsageEraser) is not: it removes
// every charge of the tenant, whatever its age. Its value holds for all of
// v1: raising or lowering it moves what PurgeCharges accepts
// (docs/adr/0002-ledger-retention.md).
const MinChargeRetention = billingYear + disputeWindow

// UsageHousekeeping reclaims usage rows of capabilities that are gone.
type UsageHousekeeping interface {
	// DeleteUsage drops the capability's row and the counters of its Biscuit
	// copies. Called when the capability is reaped: on a capability still on
	// record it restarts the capability's own counters, and its ceilings with
	// them, from zero, and removes its keyed bumps (BumpRequest.ExternalRef),
	// whose pairs then count anew — PurgeOrphans drops only the rows of
	// records gone, and keeps their keyed bumps for Bump to replay. It releases the
	// capability's open reservations first,
	// returning their holds to its ancestors and its tenant: nothing could
	// settle or release them afterwards. A capability with no row is no
	// error: there is nothing to drop. It settles the leases of the
	// capability and of those below it first; a store that cannot keep new
	// leases, or new holds of the capability, out meanwhile may refuse it as
	// limes.ErrConflict, dropping nothing, and the caller tries again. It refuses what
	// DeleteUsageRequest.Validate refuses.
	DeleteUsage(ctx context.Context, req DeleteUsageRequest) error

	// PurgeOrphans deletes the usage rows of capabilities no longer on
	// record (Store.Purge), with their copies' counters, releasing their
	// reservations as DeleteUsage does, at
	// most req.Limit of them (HousekeepingLimit); the caller loops while a
	// batch comes back full. It refuses what PurgeOrphansRequest.Validate
	// refuses.
	PurgeOrphans(ctx context.Context, req PurgeOrphansRequest) (PurgeOrphansResult, error)

	// ReleaseExpired releases the reservations past their expiry, at most
	// req.Limit of them (HousekeepingLimit), refusing what
	// ReleaseExpiredRequest.Validate refuses; a hold expires with its capability at the latest
	// (Meter.Reserve). A revoked capability's hold is not released early: it
	// can still be settled, as a cost already incurred belongs in the ledger
	// (StoredMeterSubject). Run on a timer: until it runs, an expired hold
	// keeps counting against the ceilings, which errs towards refusing
	// spend, never towards allowing too much.
	ReleaseExpired(ctx context.Context, req ReleaseExpiredRequest) (ReleaseExpiredResult, error)
}

// BumpRequest is the input to Meter.Bump.
type BumpRequest struct {
	// Subject is the capability counted, with its ceiling and copy limits:
	// VerifiedCapability.MeterSubject. Ancestors' ceilings come from their
	// records.
	Subject limes.MeterSubject
	// ExternalRef names the request in the consumer's own records — the id
	// of the call it counts — and makes the bump idempotent on
	// (capability, ExternalRef), as ChargeRequest.ExternalRef makes a
	// charge. Empty: every call counts. At most MaxExternalRefBytes long.
	ExternalRef string
}

// Validate refuses an external ref ValidateExternalRef refuses, and a
// subject that names no capability, no tenant or an unknown unit.
func (r BumpRequest) Validate() error {
	if err := ValidateExternalRef(r.ExternalRef); err != nil {
		return err
	}
	return r.Subject.Validate()
}

// ChargeRequest is the input to Meter.Charge.
type ChargeRequest struct {
	// Subject is the capability charged — its tenant, its own ceiling, its
	// unit and the presented copy's limits: VerifiedCapability.MeterSubject.
	// No conversion happens: a counter the charge moves — the
	// capability's, an ancestor's, the tenant's — that already counts in
	// another unit refuses it with limes.ErrUnitCodeMismatch, and so does a
	// reservation.
	Subject limes.MeterSubject
	// Amount is the cost, in the subject's unit. Within 0..MaxNanos
	// (Nanos.Validate).
	Amount limes.Nanos
	// Op and Actor are stamped on the ledger row for attribution only;
	// both may be empty and neither affects enforcement.
	Op    limes.Op
	Actor string
	// ExternalRef names the cost in the consumer's own records — the id of
	// the call or the event that reported it — and makes the charge
	// idempotent on (capability, ExternalRef). Empty: every call charges.
	// At most MaxExternalRefBytes long.
	ExternalRef string
	// Overrun is what happens when Amount would cross a ceiling.
	Overrun OverrunPolicy
}

// Validate refuses an amount out of range, an unknown overrun policy, an
// external ref ValidateExternalRef refuses, an Op or Actor that is not valid
// UTF-8 or holds a NUL, and a subject that names no capability, no tenant or
// no unit, or an unknown unit.
func (r ChargeRequest) Validate() error {
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	if err := r.Overrun.Validate(); err != nil {
		return err
	}
	if err := ValidateExternalRef(r.ExternalRef); err != nil {
		return err
	}
	if err := checkText("charge", string(r.Op), r.Actor); err != nil {
		return err
	}
	return r.Subject.ValidateAmounts()
}

// ChargeRecord is one charge as the ledger holds it.
type ChargeRecord struct {
	ID           uuid.UUID
	CapabilityID uuid.UUID
	TenantID     uuid.UUID
	// Amount is what the charge took; RefundedAmount is what has been returned
	// from it since.
	Amount         limes.Nanos
	RefundedAmount limes.Nanos
	UnitCode       string
	// ExternalRef is the charge's ChargeRequest.ExternalRef; empty for none.
	ExternalRef string
	// Overrun reports that the charge crossed a ceiling (OverrunPolicyRecord).
	Overrun bool
	// Op and Actor are what the charge was for and who made it, as the
	// request named them; At is when it was committed.
	Op    limes.Op
	Actor string
	At    time.Time
	_     noCompare
}

// MaxExternalRefBytes bounds ChargeRequest.ExternalRef and
// BumpRequest.ExternalRef: long enough for any
// UUID, ULID or provider call id, short enough to index.
const MaxExternalRefBytes = 200

// OverrunPolicy is what a charge does when its amount would cross a ceiling —
// a Biscuit copy's, the capability's, an ancestor's or the tenant's.
type OverrunPolicy uint8

const (
	// OverrunPolicyUnspecified takes the default, OverrunPolicyReject: a
	// caller that says nothing never commits past a ceiling.
	OverrunPolicyUnspecified OverrunPolicy = iota
	// OverrunPolicyReject refuses the charge with the ceiling's sentinel and
	// changes nothing. Use it for a cost not yet incurred: the refusal is
	// what stops it.
	OverrunPolicyReject
	// OverrunPolicyRecord commits the charge past the ceiling and reports it in
	// ChargeReceipt.Overrun. Use it for a cost already incurred — reported
	// after the fact, out of the request path — where refusing would only
	// leave the ledger short of what was spent. The crossed ceiling then
	// refuses every later charge and reservation under OverrunPolicyReject.
	OverrunPolicyRecord
)

// ChargeReceipt is the result of a committed charge.
type ChargeReceipt struct {
	// ChargeID identifies the ledger row; pass it to Meter.Refund.
	ChargeID uuid.UUID
	// SpentAmount is the capability's spend as this call returns (its subtree's,
	// when it has delegated children).
	SpentAmount limes.Nanos
	// Replayed reports that the charge was already in the ledger — the same
	// ExternalRef, or a reservation already settled — so this call moved
	// nothing and ChargeID names the earlier charge.
	Replayed bool
	// Overrun reports that the charge crossed at least one ceiling, which
	// only OverrunPolicyRecord allows.
	Overrun bool
	// TenantID and UnitCode are the charge's tenant and unit, so a caller
	// holding only the receipt — logged, or passed on — can attribute it. A
	// refusal by a ceiling or by onCharged still sets them.
	TenantID uuid.UUID
	UnitCode string
	_        noCompare
}

// Charged is what Meter.Charge and Meter.Settle hand onCharged: the charge
// it runs inside, before the call commits it. The transaction it commits on
// travels in onCharged's context, read through the store's own accessor.
type Charged struct {
	// Receipt is the receipt the call returns once the charge commits:
	// ChargeID names the ledger row it writes. Replayed is never set, as a
	// replay runs no onCharged.
	Receipt ChargeReceipt
	_       noCompare
}

// RefundReceipt is the result of Meter.Refund.
type RefundReceipt struct {
	// ChargeID is the charge refunded from.
	ChargeID uuid.UUID
	// Amount is the amount this call returned; zero when nothing was
	// left to refund. On a replay, what the refund it replays returned.
	Amount limes.Nanos
	// Replayed reports that a refund under the request's RefundID was
	// already on record, so this call moved nothing and Amount is that
	// refund's.
	Replayed bool
	// TenantID and UnitCode are the charge's.
	TenantID uuid.UUID
	UnitCode string
	// RefundID is the request's: the refund's own id, zero for an unkeyed
	// refund.
	RefundID uuid.UUID
	_        noCompare
}

// Refunded is what Meter.Refund hands onRefunded: the refund it runs
// inside, before the call commits it. The transaction it commits on
// travels in onRefunded's context, read through the store's own accessor.
type Refunded struct {
	// Receipt is the receipt the call returns once the refund commits.
	// Amount is above zero, as a refund of nothing runs no onRefunded, and
	// Replayed is never set, as a replay runs none either.
	Receipt RefundReceipt
	_       noCompare
}

// DefaultReservationTTL is how long a reservation lasts when the request
// does not say.
const DefaultReservationTTL = 5 * time.Minute

// ReserveRequest is the input to Meter.Reserve.
type ReserveRequest struct {
	// Subject is the capability the hold counts against
	// (VerifiedCapability.MeterSubject). The reservation keeps the
	// presented copy's limits, and Settle checks and charges them.
	Subject limes.MeterSubject
	// Amount to hold, in the subject's unit. Within 0..MaxNanos
	// (Nanos.Validate).
	Amount limes.Nanos
	// TTL is how long the hold lasts if never settled or released, at most
	// until its capability expires (Meter.Reserve). 0 =
	// DefaultReservationTTL; negative is limes.ErrInvalidRequest.
	TTL time.Duration
	// Op and Actor are carried onto the charge Settle records.
	Op    limes.Op
	Actor string
	// ReservationID is the id the hold is made under, which makes Reserve
	// idempotent on it (Meter.Reserve): the caller's own, so a Reserve sent
	// again after its answer was lost (ErrOutcomeUnknown) finds the hold
	// the first one made. The zero id: the store picks one, and every call
	// holds anew. An id is one across every tenant: one another tenant's
	// hold holds conflicts (ErrReserveConflict), so it is random, or derived
	// from the tenant as well as the caller's own key, never from a
	// per-tenant key alone that another tenant may share.
	ReservationID uuid.UUID
}

// Validate refuses an amount out of range, a subject that names no
// capability, no tenant or no unit, or an unknown unit, a negative TTL, and
// an Op or Actor that is not valid UTF-8 or holds a NUL.
func (r ReserveRequest) Validate() error {
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	if err := r.Subject.ValidateAmounts(); err != nil {
		return err
	}
	if r.TTL < 0 {
		return refuseRequestf("reservation TTL is negative", "reservation TTL %s is negative", r.TTL)
	}
	return checkText("reserve", string(r.Op), r.Actor)
}

// HeldCopy is a Biscuit copy a hold is on: a hold counts no requests, so it
// carries the copy's budget alone.
type HeldCopy struct {
	// RevocationID is the copy's revocation id.
	RevocationID []byte
	// Budget is the copy's own budget the hold counts against; nil when the
	// copy has none of its own.
	Budget *limes.BudgetCeiling
}

// Reservation is a committed hold, as Reserve made it and as GetReservation
// and ListReservations read it back.
type Reservation struct {
	ID           uuid.UUID
	CapabilityID uuid.UUID
	TenantID     uuid.UUID
	// Amount is held in UnitCode.
	Amount   limes.Nanos
	UnitCode string
	// Op and Actor are what Settle will stamp on the charge.
	Op    limes.Op
	Actor string
	// Copies are the Biscuit copies the hold is also on, innermost first,
	// with the budget each is held against.
	Copies    []HeldCopy
	ExpiresAt time.Time
	// Replayed reports that Reserve found the hold already on record under
	// its ReservationID, so the call moved nothing. Only Reserve sets it;
	// GetReservation and ListReservations never do.
	Replayed bool
}

// SettleRequest is the input to Meter.Settle.
type SettleRequest struct {
	// Subject is the capability settling, whose ceiling the charge meets
	// (VerifiedCapability.MeterSubject). A reservation of another
	// capability is ErrReservationNotFound.
	Subject       limes.MeterSubject
	ReservationID uuid.UUID
	// Amount is the actual cost to charge. Within 0..MaxNanos (Nanos.Validate).
	Amount limes.Nanos
	// Overrun is what happens when Amount would cross a ceiling.
	Overrun OverrunPolicy
}

// Validate refuses a subject that names no capability, no tenant or no
// unit, or an unknown unit, an amount out of range, and an unknown overrun
// policy. The zero ReservationID is not refused here: it names no
// reservation, which Settle reports as ErrReservationNotFound.
func (r SettleRequest) Validate() error {
	if err := r.Subject.ValidateAmounts(); err != nil {
		return err
	}
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	return r.Overrun.Validate()
}

// RefundRequest is the input to Meter.Refund. It names either an Amount or
// Remaining, never both and never neither.
type RefundRequest struct {
	ChargeID uuid.UUID
	// Amount to refund, above zero and within MaxNanos (Nanos.Validate).
	Amount limes.Nanos
	// Remaining refunds whatever of the charge is not yet refunded, which
	// makes a full refund idempotent: once nothing remains, it returns
	// nothing.
	Remaining bool
	// RefundID names the refund, which makes Refund idempotent on it
	// (Meter.Refund): the caller's own, so a partial refund sent again
	// after its answer was lost (ErrOutcomeUnknown) returns the first one's
	// receipt rather than refunding again. The zero id: every call refunds.
	// An id is one across every tenant, as ReserveRequest.ReservationID is:
	// one another tenant's refund holds conflicts (ErrRefundConflict).
	RefundID uuid.UUID
}

// Validate refuses a request that names no amount, both an amount and
// Remaining, or an amount out of range.
func (r RefundRequest) Validate() error {
	switch {
	case r.Remaining && r.Amount != 0:
		return refuseRequestf("refund: Amount and Remaining both set", "refund: Amount %v and Remaining both set", r.Amount)
	case r.Remaining:
		return nil
	case r.Amount == 0:
		return refuseRequest("refund: neither an Amount nor Remaining")
	}
	return r.Amount.Validate()
}

// TenantBudget is the snapshot view of the tenant aggregate cap. Amounts are
// Nanos, exact; a store keeps them exactly too (an integer or decimal column),
// so that sums do not drift.
type TenantBudget struct {
	TenantID uuid.UUID
	// Ceiling bounds the tenant's spend in the current period, in the unit
	// the tenant counts in: Ceiling.UnitCode, which the first charge or
	// hold records when no ceiling named it. A tenant whose ceiling was
	// never set counts Unlimited.
	Ceiling     limes.BudgetCeiling
	SpentAmount limes.Nanos
	// ReservedAmount is held by the tenant's open reservations.
	ReservedAmount limes.Nanos
	PeriodStart    time.Time
	// PeriodEnd is when the accounting window closes; zero for an
	// open-ended one.
	PeriodEnd time.Time
	// UpdatedAt is when the store last wrote the aggregate, by its clock.
	UpdatedAt time.Time
	// ResourceVersion is the OCC token a caller passes back as
	// SetTenantBudgetRequest.ExpectedVersion. Zero means no ceiling has
	// ever been set — the row, if there is one, holds only what Charge and
	// Reserve counted.
	ResourceVersion int64
	_               noCompare
}

// wholePct is a whole, in percent.
const wholePct = 100

// Utilization is how much of the ceiling is spent, in percent, clamped to
// 0..100: a tenant past its ceiling, or with a ceiling of 0, is at 100.
// limited is false for an unlimited tenant, which has no utilization to
// report; pct is then 0.
func (b TenantBudget) Utilization() (pct float64, limited bool) {
	switch {
	case b.Ceiling.Unlimited:
		return 0, false
	case b.Ceiling.Max == 0:
		return wholePct, true
	}
	return min(max(float64(b.SpentAmount)/float64(b.Ceiling.Max)*wholePct, 0), wholePct), true
}

// SetTenantBudgetRequest is the input for UsageStore.SetTenantBudget.
type SetTenantBudgetRequest struct {
	TenantID uuid.UUID
	// Ceiling is the tenant's new ceiling, in the unit it names: the zero
	// value freezes the tenant's spend, in whatever unit it counts, and
	// BudgetCeiling{Unlimited: true, UnitCode: u} lifts it.
	Ceiling limes.BudgetCeiling
	// PeriodEnd pins a closing time for the accounting window; zero leaves
	// it open-ended (typical for "just set the cap, I'll roll later").
	PeriodEnd time.Time
	// ResetSpend=true zeroes the spend and rolls PeriodStart to
	// now. false leaves the counter alone — the cap changes mid-
	// window.
	ResetSpend bool
	// ExpectedVersion is the optimistic-concurrency guard, checked
	// atomically with the write. 0 asserts no ceiling has been set yet (the
	// budget is missing, or holds only counted spend) and is itself a
	// conflict if one has, so two operators editing one ceiling cannot
	// overwrite each other unseen.
	ExpectedVersion int64
}

// Validate refuses a request with no tenant, a ceiling that does not
// validate — among them one that lets something be spent and names no unit
// — or a negative ExpectedVersion, as limes.ErrInvalidRequest. A store calls it before reading the
// tenant's row, so a malformed request is refused as one, never as a
// version conflict.
func (r SetTenantBudgetRequest) Validate() error {
	switch {
	case r.TenantID == uuid.Nil():
		return refuseRequest("set tenant budget: no tenant")
	case r.ExpectedVersion < 0:
		return refuseRequestf("set tenant budget: ExpectedVersion is negative", "set tenant budget: ExpectedVersion %d is negative", r.ExpectedVersion)
	}
	return r.Ceiling.Validate()
}

// TenantBudgetFilter picks the rows ListTenantBudgets lists.
type TenantBudgetFilter uint8

const (
	// TenantBudgetFilterUnspecified takes the default, TenantBudgetFilterAll: a
	// request that names no filter lists every tenant.
	TenantBudgetFilterUnspecified TenantBudgetFilter = iota
	// TenantBudgetFilterAll lists every tenant: no filter.
	TenantBudgetFilterAll
	// TenantBudgetFilterAtOrPast lists tenants with a ceiling spent to
	// ListTenantBudgetsRequest.ThresholdBasisPoints or past it.
	TenantBudgetFilterAtOrPast
	// TenantBudgetFilterUnlimited lists tenants with no ceiling.
	TenantBudgetFilterUnlimited
)

// String names the filter for logs and errors.
func (f TenantBudgetFilter) String() string {
	switch f {
	case TenantBudgetFilterUnspecified:
		return "unspecified"
	case TenantBudgetFilterAll:
		return "all"
	case TenantBudgetFilterAtOrPast:
		return "at-or-past"
	case TenantBudgetFilterUnlimited:
		return "unlimited"
	}
	return fmt.Sprintf("TenantBudgetFilter(%d)", uint8(f))
}

// Validate refuses a filter this package does not define, as
// limes.ErrInvalidRequest.
func (f TenantBudgetFilter) Validate() error {
	if f > TenantBudgetFilterUnlimited {
		return refuseRequestf("list tenant budgets: the filter is unknown", "list tenant budgets: unknown filter %s", f)
	}
	return nil
}

// ListTenantBudgetsRequest is the input shape for
// UsageStore.ListTenantBudgets.
type ListTenantBudgetsRequest struct {
	// Filter picks the rows; the zero value lists every tenant.
	Filter TenantBudgetFilter
	// ThresholdBasisPoints is the utilization TenantBudgetFilterAtOrPast
	// lists from, in basis points — hundredths of a percent, so 2900 is 29%
	// and 110 is 1.1% — 0..BasisPointsPerWhole. An integer, so a threshold
	// means one exact fraction and a store compares it without rounding.
	// Any other filter takes none.
	ThresholdBasisPoints int
	// Limit is the page size; see PageLimit. Negative is refused.
	Limit int
	// Cursor is the one the previous page returned; empty for the first.
	Cursor string
}

// BasisPointsPerWhole is the basis points in a whole: a ceiling spent
// through is at BasisPointsPerWhole, the highest threshold there is.
const BasisPointsPerWhole = 10_000

// Validate refuses a request no page can answer: a negative page size, an
// unknown filter, a threshold outside 0..BasisPointsPerWhole, or a threshold
// beside a filter that takes none.
func (r ListTenantBudgetsRequest) Validate() error {
	if err := r.Filter.Validate(); err != nil {
		return err
	}
	switch {
	case r.Limit < 0:
		return refuseRequestf("list tenant budgets: limit is negative", "list tenant budgets: limit %d is negative", r.Limit)
	case r.ThresholdBasisPoints < 0 || r.ThresholdBasisPoints > BasisPointsPerWhole:
		return refuseRequestf("list tenant budgets: the threshold is out of range", "list tenant budgets: threshold of %d basis points is outside 0..%d", r.ThresholdBasisPoints, BasisPointsPerWhole)
	case r.ThresholdBasisPoints != 0 && r.Filter != TenantBudgetFilterAtOrPast:
		return refuseRequestf("list tenant budgets: a threshold with a filter that takes none", "list tenant budgets: a threshold with filter %s, which takes none", r.Filter)
	}
	return nil
}

// Usage is the snapshot view of a capability's runtime counters.
type Usage struct {
	CapabilityID uuid.UUID
	RequestCount int64
	SpentAmount  limes.Nanos
	// ReservedAmount is held by open reservations (its subtree's, for a
	// capability with delegated children).
	ReservedAmount limes.Nanos
	// ReservedRequests is held by open leases (Leaser): the requests a
	// lease of the capability's, or of one below it, holds and has not yet
	// made, or not yet settled. A Bump not under a lease counts them
	// against the ceiling as made.
	ReservedRequests int64
	// UnitCode is the unit the counters count in: the subject's, recorded
	// by the first Bump, Charge, Reserve or Lease of a subject that names one, so
	// a capability that has only been bumped reads its unit too. Empty
	// while none has.
	UnitCode string
	_        noCompare
}

// CopyUsage is the counters of one Biscuit copy with limits of its own (see
// Meter, "Copies of a Biscuit"): the copy and every copy attenuated from it.
type CopyUsage struct {
	RevocationID   []byte
	CapabilityID   uuid.UUID
	RequestCount   int64
	SpentAmount    limes.Nanos
	ReservedAmount limes.Nanos
}

// CopyUsageReader reads the counters of Biscuit copies. It is separate from
// Meter so that a Meter which does not count copies implements nothing more.
type CopyUsageReader interface {
	// CopyUsage returns the counters of each copy named that has been used,
	// in no particular order; a copy never used has no counters and is
	// absent from the result. It refuses what CopyUsageRequest.Validate
	// refuses.
	CopyUsage(ctx context.Context, req CopyUsageRequest) (CopyUsageResult, error)
}

// DefaultMaxCopiesPerCapability is the quota of Biscuit copies a store
// counts per capability (Meter, "Copies of a Biscuit") when its configuration
// names none: room for every copy of a deep delegation tree of attenuated
// Biscuits, far short of what an unlimited request ceiling would let a holder
// pile up.
const DefaultMaxCopiesPerCapability = 1024

// MaxCopyUsageIDs is the most revocation ids one CopyUsage reads, as a page
// of any listing holds.
const MaxCopyUsageIDs = limes.MaxListLimit

// CopyUsageRequest names the copies CopyUsage reads, all of one capability:
// a copy is counted under the capability whose chain carried it, since a
// block's revocation id alone can turn up on another capability's chain.
type CopyUsageRequest struct {
	// CapabilityID is the capability the copies belong to.
	CapabilityID uuid.UUID
	// RevocationIDs are the copies' revocation ids: at least one, at most
	// MaxCopyUsageIDs, none empty.
	RevocationIDs [][]byte
}

// Validate refuses a request naming no capability, no copy, more than
// MaxCopyUsageIDs, or an empty revocation id, as limes.ErrInvalidRequest.
func (r CopyUsageRequest) Validate() error {
	if r.CapabilityID == uuid.Nil() {
		return refuseRequest("copy usage: no capability")
	}
	switch n := len(r.RevocationIDs); {
	case n == 0:
		return refuseRequest("copy usage: no revocation id")
	case n > MaxCopyUsageIDs:
		return refuseRequestf("copy usage: too many revocation ids", "copy usage: %d revocation ids, past MaxCopyUsageIDs (%d)", n, MaxCopyUsageIDs)
	}
	for i, id := range r.RevocationIDs {
		if len(id) == 0 {
			return refuseRequestf("copy usage: a revocation id is empty", "copy usage: revocation id %d is empty", i)
		}
	}
	return nil
}

// CopyUsageResult is what CopyUsage read.
type CopyUsageResult struct {
	// Copies are the counters of the copies that have been used.
	Copies []CopyUsage
	_      noCompare
}

// Validate reports whether p is an OverrunPolicy this package defines.
// Implementations call it before touching state, so an unknown policy is never
// read as either one.
func (p OverrunPolicy) Validate() error {
	if p > OverrunPolicyRecord {
		return fmt.Errorf("%w: unknown overrun policy %s", limes.ErrInvalidRequest, p)
	}
	return nil
}

// String names the policy for logs and errors.
func (p OverrunPolicy) String() string {
	switch p {
	case OverrunPolicyUnspecified:
		return "unspecified"
	case OverrunPolicyReject:
		return "reject"
	case OverrunPolicyRecord:
		return "record"
	default:
		return fmt.Sprintf("OverrunPolicy(%d)", uint8(p))
	}
}

// ValidateExternalRef reports whether ref is usable as
// ChargeRequest.ExternalRef or BumpRequest.ExternalRef: empty, or printable
// text within MaxExternalRefBytes.
func ValidateExternalRef(ref string) error {
	if len(ref) > MaxExternalRefBytes {
		return fmt.Errorf("%w: external ref is %d bytes, at most %d", limes.ErrInvalidRequest, len(ref), MaxExternalRefBytes)
	}
	if !storable.Text(ref) {
		return fmt.Errorf("%w: external ref is not valid UTF-8 or holds a NUL", limes.ErrInvalidRequest)
	}
	for _, r := range ref {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("%w: external ref %q contains a non-printable character", limes.ErrInvalidRequest, ref)
		}
	}
	return nil
}

// BumpReceipt is what a Bump counted.
type BumpReceipt struct {
	// RequestCount is the capability's request count after this one; on a
	// Bump refused past a ceiling, the count before it, unchanged. On a
	// replay, the count the first bump of its ExternalRef returned.
	RequestCount int64
	// Replayed reports that a bump under the same ExternalRef was already
	// counted, so this call counted nothing and RequestCount is that
	// bump's.
	Replayed bool
	_        noCompare
}

// Bumped is what Meter.Bump hands onBumped: the bump it runs inside,
// before the call commits it. The transaction it commits on travels in
// onBumped's context, read through the store's own accessor.
type Bumped struct {
	// Receipt is the receipt the call returns once the bump commits.
	// Replayed is never set, as a replay runs no onBumped.
	Receipt BumpReceipt
	_       noCompare
}

// ReleaseRequest names the reservation to release, and who releases it.
type ReleaseRequest struct {
	// Subject is the capability releasing, as it reserved
	// (VerifiedCapability.MeterSubject). A reservation of another
	// capability, or of other copies, is left held.
	Subject       limes.MeterSubject
	ReservationID uuid.UUID
}

// Validate refuses a request whose subject names no capability, no tenant or
// an unknown unit.
func (r ReleaseRequest) Validate() error { return r.Subject.Validate() }

// ListReservationsRequest asks for one page of a capability's reservations.
type ListReservationsRequest struct {
	CapabilityID uuid.UUID
	// Limit is the page size; see PageLimit. Negative is refused.
	Limit int
	// Cursor is the one the previous page returned; empty for the first.
	Cursor string
}

// Validate refuses a request with no capability or a negative page size.
func (r ListReservationsRequest) Validate() error {
	switch {
	case r.CapabilityID == uuid.Nil():
		return refuseRequest("list reservations: capability id required")
	case r.Limit < 0:
		return refuseRequestf("list reservations: limit is negative", "list reservations: limit %d is negative", r.Limit)
	}
	return nil
}

// PurgeOrphansRequest is one batch of UsageHousekeeping.PurgeOrphans.
type PurgeOrphansRequest struct {
	// Limit bounds the rows deleted. Zero: DefaultHousekeepingLimit;
	// negative is refused.
	Limit int
}

// Validate refuses a negative Limit, as limes.ErrInvalidRequest.
func (r PurgeOrphansRequest) Validate() error {
	return validateHousekeepingLimit("purge orphans", r.Limit)
}

// PurgeOrphansResult is what one PurgeOrphans deleted.
type PurgeOrphansResult struct {
	Purged int64
	_      noCompare
}

// ReleaseExpiredRequest is one batch of UsageHousekeeping.ReleaseExpired.
type ReleaseExpiredRequest struct {
	// Limit bounds the reservations released, and apart from them the
	// leases settled. Zero: DefaultHousekeepingLimit; negative is refused.
	Limit int
}

// Validate refuses a negative Limit, as limes.ErrInvalidRequest.
func (r ReleaseExpiredRequest) Validate() error {
	return validateHousekeepingLimit("release expired", r.Limit)
}

// validateHousekeepingLimit refuses a negative batch limit for call.
func validateHousekeepingLimit(call string, limit int) error {
	if limit < 0 {
		return refuseRequestf("limit is negative", "%s: limit %d is negative", call, limit)
	}
	return nil
}

// HousekeepingLimit is the batch a housekeeping request's Limit asks for:
// DefaultHousekeepingLimit for zero. Validate refuses a negative one first.
func HousekeepingLimit(limit int) int {
	if limit == 0 {
		return limes.DefaultHousekeepingLimit
	}
	return limit
}

// ReleaseExpiredResult is what one ReleaseExpired released.
type ReleaseExpiredResult struct {
	Released int64
	// SettledLeases counts the expired leases the call settled (Leaser).
	SettledLeases int64
	_             noCompare
}

// ChargeByRefRequest names one charge by the reference it was taken under.
type ChargeByRefRequest struct {
	// CapabilityID is the capability the charge was taken against.
	CapabilityID uuid.UUID
	// ExternalRef is the ChargeRequest.ExternalRef it was taken under.
	ExternalRef string
}

// Validate refuses, as limes.ErrInvalidRequest, a request that names no charge: no
// capability, no reference — a charge taken without one has no reference to
// find it by — or a reference ValidateExternalRef refuses.
func (r ChargeByRefRequest) Validate() error {
	switch {
	case r.CapabilityID == uuid.Nil():
		return refuseRequest("charge by ref: capability id required")
	case r.ExternalRef == "":
		return refuseRequest("charge by ref: external ref required")
	}
	return ValidateExternalRef(r.ExternalRef)
}

// DeleteUsageRequest names the capability whose usage row DeleteUsage drops.
type DeleteUsageRequest struct {
	CapabilityID uuid.UUID
}

// Validate refuses a request naming no capability, as limes.ErrInvalidRequest.
func (r DeleteUsageRequest) Validate() error {
	if r.CapabilityID == uuid.Nil() {
		return refuseRequest("delete usage: capability id required")
	}
	return nil
}
