// Package memstore is an in-memory reference implementation of the limes
// storage contracts.
//
// It exists for three reasons, in order of importance:
//
//  1. It proves the contracts are satisfiable without a relational database
//     — the module's own suite runs against it with no database, no network
//     and no container.
//  2. It is the worked example a third party reads before writing their own
//     store. Everything here is deliberately obvious rather than fast.
//  3. Its Charge carries a staging-commit semantic, which is what makes the
//     atomicity guarantee demonstrable at all. Without one,
//     no implementation in the module could show that a failed side effect
//     leaves counters unmutated.
//
// The record store is also a limes.BiscuitRevocationStore, a
// limes.BulkRevoker and a limes.ExchangeStore. NewLedger reads a usage
// store's ledger as a meter.LedgerReader and purges
// it as a meter.LedgerHousekeeping, NewCensus
// counts a record store's records as a limes.RecordCensus and lists them
// as a limes.RecordLister, and the
// stores erase a tenant as limes.TenantRecordEraser and
// meter.TenantUsageEraser; EraseTenantUsage leaves a mark on the usage
// store's Records store, whose Insert then refuses the tenant with
// limes.ErrTenantErased until PurgeOrphans forgets it.
//
// It is NOT a production store: each store keeps its maps behind one mutex,
// which the usage store holds while onCharged runs, nothing survives a
// restart, and the charges ledger grows until Ledger.PurgeCharges removes
// charges past their retention, or EraseTenantUsage a tenant's.
package memstore

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/internal/link"
	"github.com/oleg-tkachuk/limes/meter"
)

// Store implements limes.Store — capability records and revocations.
//
// It is a separate type from UsageStore so that each reads as the contract it
// implements: records and revocations here, counters and the ledger there.
type Store struct {
	mu sync.Mutex

	caps     map[uuid.UUID]limes.Capability
	issuedBy map[uuid.UUID]limes.Principal
	revoked  map[uuid.UUID]limes.Revocation
	// revokedCopies holds each revoked Biscuit copy under the capability it
	// was revoked under, and revokedIDs counts those entries per revocation
	// id: a copy's id is a block signature, which a chain of another
	// capability can carry too, so one capability's purge must not take
	// another's revocation with it, while a lookup refuses the id under any.
	revokedCopies map[copyKey]limes.BiscuitRevocation
	revokedIDs    map[string]int
	nowFn         func() time.Time

	// erased marks the tenants a UsageStore over this store erased
	// (EraseTenantUsage): nothing of them is recorded or counted again
	// until PurgeOrphans finds none of their records left.
	erased map[uuid.UUID]struct{}

	// exchanges is the capability each subject token's exchange issued
	// (limes.ExchangeStore), keyed by its ExchangeKey, until Purge or an erase
	// finds the token expired past its retention.
	exchanges map[limes.ExchangeKey]exchange

	// sessions is the identity provider's session each capability was
	// issued under, when it names one (limes.InsertRequest.Session).
	sessions map[uuid.UUID]string
	// subjectIssuers is the issuer of the subject token each capability was
	// issued for, when it names one (limes.InsertRequest.SubjectIssuer).
	subjectIssuers map[uuid.UUID]string
}

// UsageStore implements meter.UsageStore — request and spend counters. It
// has no transactions, so onCharged and onRefunded run on the caller's
// context.
type UsageStore struct {
	mu sync.Mutex

	usage map[uuid.UUID]meter.Usage
	// tenantOf is the tenant of each capability with a usage row, so a
	// row outliving its record still names its tenant (EraseTenantUsage).
	tenantOf map[uuid.UUID]uuid.UUID
	budgets  map[uuid.UUID]meter.TenantBudget
	ledger   []ledgerEntry
	// The ledger's indexes, each to a position in ledger: by charge id, by
	// (capability, external ref) and by the reservation a charge settled.
	byCharge      map[uuid.UUID]int
	byRef         map[refKey]int
	byReservation map[uuid.UUID]int
	// byRefund indexes each keyed refund (RefundRequest.RefundID) to the
	// position of its charge, which holds it: it goes with the charge.
	byRefund map[uuid.UUID]int
	// bumps is each keyed bump (BumpRequest.ExternalRef) by its capability
	// and reference, until PurgeCharges, DeleteUsage or an erase removes it.
	bumps   map[refKey]keyedBump
	records *Store // lineage and ceilings of ancestors
	holds   map[uuid.UUID]hold
	// leases are the budget each leaseholder holds of its chain, by its
	// capability (meter.Leaser).
	leases map[uuid.UUID]lease
	nowFn  func() time.Time

	// copies counts each Biscuit copy that set limits of its own, by its
	// capability and its block's revocation id; at most maxCopies of one
	// capability.
	copies    map[copyKey]copyCounter
	maxCopies int64
	// copyCount is how many copies s.copies counts for each capability, so
	// that admitting one reads one entry rather than every copy.
	copyCount map[uuid.UUID]int64
	// copiesUnder is how many copies each capability and those delegated
	// from it have counted, as its request count counts their requests: a
	// copy dropped with its capability stays counted under the ancestors.
	copiesUnder map[uuid.UUID]int64

	// periods counts each tenant's accounting periods: SetTenantBudget with
	// ResetSpend starts the next one. A ledger entry records the period it
	// was counted in, so a refund leaves a later period's spend alone.
	periods map[uuid.UUID]uint64

	// seq numbers counter rows and charges in the order they come to be:
	// born is the number each usage row began at, copyCounter.born each
	// copy's, ledgerEntry.seq each charge's. A row born after a charge —
	// restarted by DeleteUsage since — never counted it, so a refund of it
	// leaves that row alone.
	seq  uint64
	born map[uuid.UUID]uint64
}

// nextSeqLocked is the next number of s.seq. s.mu must be held.
func (s *UsageStore) nextSeqLocked() uint64 {
	s.seq++
	return s.seq
}

// countedLocked reports whether capID's usage row counted e: it began
// before e was charged. s.mu must be held.
func (s *UsageStore) countedLocked(capID uuid.UUID, e *ledgerEntry) bool {
	return s.born[capID] < e.seq
}

// refKey is what ChargeRequest.ExternalRef makes a charge idempotent on, and
// BumpRequest.ExternalRef a bump.
type refKey struct {
	capID uuid.UUID
	ref   string
}

// copyKey names one Biscuit copy under one capability. The revocation id
// alone does not: biscuit-go signs a block without the signature before it,
// so a block can be grafted onto a chain of another capability.
type copyKey struct {
	capID uuid.UUID
	id    string
}

func copyKeyOf(capID uuid.UUID, revocationID []byte) copyKey {
	return copyKey{capID: capID, id: string(revocationID)}
}

// hasKey reports whether m holds k.
func hasKey[K comparable, V any](m map[K]V, k K) bool {
	_, ok := m[k]
	return ok
}

// admitCopiesLocked refuses copies that would take the subject's capability
// past its quota of counted copies — its own, bounded by the store's — the
// ones it already counts aside. s.mu must be held.
//
// Every capability on the chain — the subject's, under the quota its token
// carries, and each ancestor, under the quota its record carries — counts
// the copies of its whole subtree against its quota, as it counts their
// requests and spend: a delegated child does not multiply the copies its
// root allows. A copy stays counted under the ancestors once its
// capability's counters are dropped, as its requests do.
func (s *UsageStore) admitCopiesLocked(subject limes.MeterSubject, ancestors []limes.Capability) error {
	capID, copies := subject.CapabilityID(), subject.Copies()
	quota := subject.CopyQuota().Bounded(s.maxCopies)
	added := map[copyKey]bool{}
	for _, c := range copies {
		if key := copyKeyOf(capID, c.RevocationID); !hasKey(s.copies, key) {
			added[key] = true
		}
	}
	if len(added) == 0 {
		return nil
	}
	counted := s.copyCount[capID]
	if counted+int64(len(added)) > quota {
		return fmt.Errorf("%w: capability %s counts %d, quota %d", meter.ErrCopyLimitExceeded, capID, counted, quota)
	}
	chain := []struct {
		id    uuid.UUID
		quota limes.CopyQuota
	}{{capID, subject.CopyQuota()}}
	for _, a := range ancestors {
		chain = append(chain, struct {
			id    uuid.UUID
			quota limes.CopyQuota
		}{a.ID, a.Caveats.Copies})
	}
	for _, c := range chain {
		if c.quota.Unlimited {
			continue
		}
		if under := s.copiesUnder[c.id]; !c.quota.Admits(under + int64(len(added))) {
			return fmt.Errorf("%w: capability %s and those delegated from it count %d, quota %s", meter.ErrCopyLimitExceeded, c.id, under, c.quota)
		}
	}
	return nil
}

// putCopyLocked stores a copy's counters. A new copy is counted for its
// capability and for ancestors, those admitCopiesLocked checked it against:
// the records are locked apart, so a lineage read again here could be
// shorter than the one admitted. s.mu must be held.
func (s *UsageStore) putCopyLocked(key copyKey, cc copyCounter, ancestors []uuid.UUID) {
	if !hasKey(s.copies, key) {
		cc.born = s.nextSeqLocked()
		s.copyCount[key.capID]++
		s.copiesUnder[key.capID]++
		for _, id := range ancestors {
			s.copiesUnder[id]++
		}
	}
	s.copies[key] = cc
}

// dropCopiesLocked removes every copy of each capability gone says, with
// its counts; an ancestor's count of them stands. s.mu must be held.
func (s *UsageStore) dropCopiesLocked(gone func(uuid.UUID) bool) {
	maps.DeleteFunc(s.copies, func(k copyKey, _ copyCounter) bool { return gone(k.capID) })
	maps.DeleteFunc(s.copyCount, func(id uuid.UUID, _ int64) bool { return gone(id) })
	maps.DeleteFunc(s.copiesUnder, func(id uuid.UUID, _ int64) bool { return gone(id) })
}

// copyCounter is one Biscuit copy's own counters.
type copyCounter struct {
	requests int64
	spent    limes.Nanos
	reserved limes.Nanos
	// born is the UsageStore.seq number the counter began at.
	born uint64
}

// ledgerEntry records one committed charge.
type ledgerEntry struct {
	ID           uuid.UUID
	CapabilityID uuid.UUID
	// Ancestors are the capabilities the charge also debited, nearest
	// first, so a refund returns spend to exactly the same counters.
	Ancestors []uuid.UUID
	TenantID  uuid.UUID
	Amount    limes.Nanos
	UnitCode  string
	Op        limes.Op
	Actor     string
	At        time.Time
	// RefundedAmount is the total refunded from this charge so far.
	RefundedAmount limes.Nanos
	// Copies are the revocation ids of the Biscuit copies the charge also
	// debited, innermost first.
	Copies [][]byte
	// ExternalRef is the charge's ChargeRequest.ExternalRef; empty for none.
	ExternalRef string
	// ReservationID is the reservation the charge settled; uuid.Nil() for a
	// charge made directly.
	ReservationID uuid.UUID
	// Overrun reports that the charge crossed a ceiling (OverrunPolicyRecord).
	Overrun bool

	// tenantPeriod is the tenant's accounting period the charge was counted
	// in (UsageStore.periods).
	tenantPeriod uint64
	// seq is the UsageStore.seq number the charge was taken at.
	seq uint64
	// leaseID is the lease the charge was taken under, and leaseHolder its
	// capability; uuid.Nil() for a charge of the whole chain.
	leaseID, leaseHolder uuid.UUID
	// refunds are the keyed refunds of the charge, by RefundID: kept on
	// the charge, they leave the ledger with it.
	refunds map[uuid.UUID]keyedRefund
}

// keyedRefund is one refund made under a RefundID: what it asked for and
// what it returned.
type keyedRefund struct {
	amount    limes.Nanos
	remaining bool
	refunded  limes.Nanos
}

// StoreConfig configures a Store.
type StoreConfig struct {
	// Now is the clock, read as a wall clock (wallClock). Nil: time.Now.
	Now func() time.Time
}

// wallClock is now with its monotonic reading dropped. time.Time compares two
// times by their monotonic readings when both carry one, and by the wall
// clock otherwise; a time parsed from a cursor carries none. A store keeping
// one would order its rows by one clock and seek its cursors by the other,
// and after a step of the wall clock the two disagree: a page skips or
// repeats a row. A store over a database keeps wall times alone; so does
// this one.
func wallClock(now func() time.Time) func() time.Time {
	return func() time.Time { return now().Round(0) }
}

// NewStore returns an empty record store.
func NewStore(cfg StoreConfig) (*Store, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Store{
		caps:     map[uuid.UUID]limes.Capability{},
		issuedBy: map[uuid.UUID]limes.Principal{},
		revoked:  map[uuid.UUID]limes.Revocation{},
		nowFn:    wallClock(cfg.Now),

		revokedCopies:  map[copyKey]limes.BiscuitRevocation{},
		revokedIDs:     map[string]int{},
		erased:         map[uuid.UUID]struct{}{},
		exchanges:      map[limes.ExchangeKey]exchange{},
		sessions:       map[uuid.UUID]string{},
		subjectIssuers: map[uuid.UUID]string{},
	}, nil
}

// UsageStoreConfig configures a UsageStore.
type UsageStoreConfig struct {
	// Records is how the usage store finds each capability's ancestors and
	// their ceilings, and which capabilities still exist for PurgeOrphans.
	// Required: without it no ancestor's ceiling would bind, which a store
	// over a database never does. It is the Store that serves Insert: the
	// mark EraseTenantUsage leaves, which makes Insert refuse the tenant, is
	// kept there.
	Records *Store
	// Now is the clock, read as a wall clock (wallClock). Nil: time.Now.
	Now func() time.Time
	// MaxCopiesPerCapability is how many Biscuit copies the store counts
	// for one capability (meter.Meter, "Copies of a Biscuit"). Zero:
	// meter.DefaultMaxCopiesPerCapability; negative is refused.
	MaxCopiesPerCapability int
}

// NewUsageStore returns an empty usage store.
//
//	memstore.NewUsageStore(memstore.UsageStoreConfig{Records: records})
func NewUsageStore(cfg UsageStoreConfig) (*UsageStore, error) {
	if cfg.Records == nil {
		return nil, fmt.Errorf("%w: memstore: UsageStoreConfig.Records required", limes.ErrInvalidConfig)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	switch {
	case cfg.MaxCopiesPerCapability < 0:
		return nil, fmt.Errorf("%w: memstore: UsageStoreConfig.MaxCopiesPerCapability %d is negative", limes.ErrInvalidConfig, cfg.MaxCopiesPerCapability)
	case cfg.MaxCopiesPerCapability == 0:
		cfg.MaxCopiesPerCapability = meter.DefaultMaxCopiesPerCapability
	}
	return &UsageStore{
		maxCopies: int64(cfg.MaxCopiesPerCapability),
		usage:     map[uuid.UUID]meter.Usage{},
		tenantOf:  map[uuid.UUID]uuid.UUID{},
		budgets:   map[uuid.UUID]meter.TenantBudget{},
		holds:     map[uuid.UUID]hold{},
		leases:    map[uuid.UUID]lease{},
		copies:    map[copyKey]copyCounter{},
		copyCount: map[uuid.UUID]int64{},

		copiesUnder: map[uuid.UUID]int64{},
		periods:     map[uuid.UUID]uint64{},
		born:        map[uuid.UUID]uint64{},

		byCharge:      map[uuid.UUID]int{},
		byRef:         map[refKey]int{},
		byReservation: map[uuid.UUID]int{},
		byRefund:      map[uuid.UUID]int{},
		bumps:         map[refKey]keyedBump{},
		records:       cfg.Records,
		nowFn:         wallClock(cfg.Now),
	}, nil
}

// ─── limes.Store ──────────────────────────────────────────────────────

// Insert records req.Capability with req.IssuedBy beside it, so the in-memory
// store answers the same attribution questions a relational one does — a test
// double that silently dropped the initiator would let an unattributed
// issuance pass. A tenant whose usage EraseTenantUsage removed is refused
// with limes.ErrTenantErased.
func (s *Store) Insert(_ context.Context, req limes.InsertRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	c, issuedBy := req.Capability, req.IssuedBy
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.caps[c.ID]; ok {
		return fmt.Errorf("%w: %s", limes.ErrAlreadyExists, c.ID)
	}
	if err := s.notErasedLocked(c.Subject.TenantID); err != nil {
		return err
	}
	if c.ParentID != uuid.Nil() {
		if err := s.checkChildLocked(c); err != nil {
			return err
		}
	}
	// Copies in and out: the caller keeps its slices, and a record never
	// changes after it is written.
	s.caps[c.ID] = c.Clone()
	s.issuedBy[c.ID] = issuedBy.Clone()
	// A child takes its parent's session and subject issuer.
	if session := cmp.Or(req.Session, s.sessions[c.ParentID]); session != "" {
		s.sessions[c.ID] = session
	}
	if issuer := cmp.Or(req.SubjectIssuer, s.subjectIssuers[c.ParentID]); issuer != "" {
		s.subjectIssuers[c.ID] = issuer
	}
	return nil
}

// checkChildLocked refuses a child its parent on record does not allow:
// none on record, a later expiry, another tenant or budget unit, or a depth
// past MaxDelegationDepth. s.mu must be held.
func (s *Store) checkChildLocked(c limes.Capability) error {
	parent, ok := s.caps[c.ParentID]
	if !ok {
		return fmt.Errorf("%w: memstore: parent %s is not on record", limes.ErrInvalidRequest, c.ParentID)
	}
	switch {
	case c.ExpiresAt.After(parent.ExpiresAt):
		return fmt.Errorf("%w: expires %s, after its parent %s", limes.ErrDelegationTooWide, c.ExpiresAt, parent.ExpiresAt)
	case c.Subject.TenantID != parent.Subject.TenantID:
		return fmt.Errorf("%w: tenant %s, not its parent's %s", limes.ErrDelegationTooWide, c.Subject.TenantID, parent.Subject.TenantID)
	case c.Caveats.Budget.UnitCode != parent.Caveats.Budget.UnitCode:
		return fmt.Errorf("%w: budget in %q, under a parent in %q", limes.ErrUnitCodeMismatch, c.Caveats.Budget.UnitCode, parent.Caveats.Budget.UnitCode)
	}
	// The child's ancestors are its parent and the parent's own.
	ancestors, err := s.ancestorsLocked(c.ParentID)
	if err != nil {
		return err
	}
	if len(ancestors) >= limes.MaxDelegationDepth {
		return fmt.Errorf("%w: %s would have more than %d ancestors", limes.ErrDelegationTooDeep, c.ID, limes.MaxDelegationDepth)
	}
	return nil
}

// GetRecord returns the capability, who issued it and its own revocation.
func (s *Store) GetRecord(_ context.Context, id uuid.UUID) (limes.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.caps[id]
	if !ok {
		return limes.Record{}, limes.ErrNotFound
	}
	rec := limes.Record{Capability: c.Clone(), IssuedBy: s.issuedBy[id].Clone(), Session: s.sessions[id], SubjectIssuer: s.subjectIssuers[id]}
	if r, ok := s.revoked[id]; ok {
		rec.Revocation = &r
	}
	return rec, nil
}

// revokeLocked writes id's revocation entry unless it has one: the first
// entry stands, as a repeated revoke is a no-op. It returns the entry that
// stands, and whether it was there before. s.mu must be held.
func (s *Store) revokeLocked(id uuid.UUID, r limes.Revocation) (limes.Revocation, bool) {
	if first, ok := s.revoked[id]; ok {
		return first, true
	}
	s.revoked[id] = r
	return r, false
}

// isRevokedItselfLocked reports whether id has a revocation entry of its own.
// s.mu must be held.
func (s *Store) isRevokedItselfLocked(id uuid.UUID) bool {
	_, ok := s.revoked[id]
	return ok
}

// IsRevoked answers for the whole delegation chain: a capability is revoked
// when it, or any ancestor still on record, is.
func (s *Store) IsRevoked(_ context.Context, id uuid.UUID) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revokedLocked(id)
}

// lineageOf returns the records of id's ancestors, nearest first, stopping
// at the first one no longer on record, and ErrNotFound when id itself is not
// on record. A chain with more than limes.MaxDelegationDepth of them still on
// record — or a corrupt cycle — is limes.ErrDelegationTooDeep, so a walk that
// stops short never answers for an ancestor it did not reach.
func (s *Store) lineageOf(id uuid.UUID) ([]limes.Capability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.caps[id]; !ok {
		return nil, fmt.Errorf("%w: memstore: capability %s is not on record", limes.ErrNotFound, id)
	}
	return s.ancestorsLocked(id)
}

// expiryOf is when id's record expires: the zero time for one that never
// does or is not on record.
func (s *Store) expiryOf(id uuid.UUID) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps[id].ExpiresAt
}

func (s *Store) ancestorsLocked(id uuid.UUID) ([]limes.Capability, error) {
	var out []limes.Capability
	c, ok := s.caps[id]
	for ok && c.ParentID != uuid.Nil() {
		if len(out) == limes.MaxDelegationDepth {
			if _, more := s.caps[c.ParentID]; more {
				return nil, fmt.Errorf("%w: %s has more than %d ancestors", limes.ErrDelegationTooDeep, id, limes.MaxDelegationDepth)
			}
			break
		}
		c, ok = s.caps[c.ParentID]
		if ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// CheckTenant implements limes.TenantChecker: a tenant whose usage
// EraseTenantUsage removed is limes.ErrTenantErased, as Insert answers it.
func (s *Store) CheckTenant(_ context.Context, tenant uuid.UUID) error { return s.notErased(tenant) }

// markErased marks tenant erased.
func (s *Store) markErased(tenant uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.erased[tenant] = struct{}{}
}

// notErased refuses a tenant marked erased.
func (s *Store) notErased(tenant uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notErasedLocked(tenant)
}

// notErasedLocked refuses a tenant marked erased. s.mu must be held.
func (s *Store) notErasedLocked(tenant uuid.UUID) error {
	if _, ok := s.erased[tenant]; ok {
		return fmt.Errorf("%w: %s", limes.ErrTenantErased, tenant)
	}
	return nil
}

// forgetErased drops the mark of each erased tenant none of whose records
// is left: no capability of it can be metered any more.
func (s *Store) forgetErased() {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := map[uuid.UUID]bool{}
	for _, c := range s.caps {
		held[c.Subject.TenantID] = true
	}
	maps.DeleteFunc(s.erased, func(tenant uuid.UUID, _ struct{}) bool { return !held[tenant] })
}

// RevocationLineage implements limes.RevocationLineageLookup: IsRevoked's
// answer, and the ancestors still on record it read, nearest first; an id
// not on record is limes.ErrNotFound.
func (s *Store) RevocationLineage(_ context.Context, id uuid.UUID) (limes.RevocationAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.caps[id]; !ok {
		return limes.RevocationAnswer{}, limes.ErrNotFound
	}
	// Revoked by its own entry: IsRevoked's answer whatever lies above, and
	// a revoked answer needs no ancestors (RevocationLineageLookup).
	if _, ok := s.revoked[id]; ok {
		return limes.RevocationAnswer{Revoked: true}, nil
	}
	revoked, err := s.revokedLocked(id)
	if err != nil {
		return limes.RevocationAnswer{}, err
	}
	ancestors, err := s.ancestorsLocked(id)
	if err != nil {
		return limes.RevocationAnswer{}, err
	}
	ids := make([]uuid.UUID, len(ancestors))
	for i, a := range ancestors {
		ids[i] = a.ID
	}
	return limes.RevocationAnswer{Revoked: revoked, Ancestors: ids}, nil
}

func (s *Store) exists(id uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.caps[id]
	return ok
}

// Revoke is idempotent. CascadeChildren walks the delegation tree by ParentID
// so revoking an orchestrator takes the sub-agents it spawned with it.
func (s *Store) Revoke(_ context.Context, args limes.RevokeRequest) (limes.RevokeResult, error) {
	if err := args.Validate(); err != nil {
		return limes.RevokeResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.caps[args.CapabilityID]; !ok {
		return limes.RevokeResult{}, limes.ErrNotFound
	}
	now := s.nowFn()
	// A revoke is the way to stop a capability: it is written whatever its
	// disposition, which a chain past MaxDelegationDepth leaves untold.
	before, _, err := s.dispositionLocked(args.CapabilityID, now)
	if err != nil {
		before = limes.RecordDispositionUnspecified
	}
	entry := limes.Revocation{
		RevokedAt: now, Note: args.Note, Actor: args.Actor, Cascaded: args.CascadeChildren,
	}
	result := limes.RevokeResult{PriorDisposition: before}
	result.Revocation, result.AlreadyRevoked = s.revokeLocked(args.CapabilityID, entry)
	if !args.CascadeChildren {
		return result, nil
	}
	// Breadth-first down the delegation tree from args.ID alone, to the
	// depth IsRevoked walks: a capability revoked earlier without
	// cascade elsewhere in the store is not a root of this walk.
	level := []uuid.UUID{args.CapabilityID}
	for depth := 0; len(level) > 0 && depth < limes.MaxDelegationDepth; depth++ {
		var next []uuid.UUID
		for id, c := range s.caps {
			if slices.Contains(level, c.ParentID) {
				s.revokeLocked(id, entry)
				next = append(next, id)
			}
		}
		level = next
	}
	return result, nil
}

// IsBiscuitRevoked implements limes.BiscuitRevocationLookup.
func (s *Store) IsBiscuitRevoked(_ context.Context, revocationIDs [][]byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range revocationIDs {
		if s.revokedIDs[string(id)] > 0 {
			return true, nil
		}
	}
	return false, nil
}

// RevokeBiscuit implements limes.BiscuitRevocationStore.
func (s *Store) RevokeBiscuit(_ context.Context, args limes.RevokeBiscuitRequest) (limes.RevokeBiscuitResult, error) {
	if err := args.Validate(); err != nil {
		return limes.RevokeBiscuitResult{}, err
	}
	capID, revocationID := args.Copy.CapabilityID(), args.Copy.RevocationID()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.caps[capID]; !ok {
		return limes.RevokeBiscuitResult{}, limes.ErrNotFound
	}
	key := copyKeyOf(capID, revocationID)
	r, already := s.revokedCopies[key]
	if !already { // the first entry stands
		r = limes.BiscuitRevocation{
			CapabilityID: capID, RevocationID: revocationID,
			RevokedAt: s.nowFn(), Note: args.Note, Actor: args.Actor,
		}
		s.revokedCopies[key] = r
		s.revokedIDs[key.id]++
	}
	r.RevocationID = slices.Clone(r.RevocationID)
	return limes.RevokeBiscuitResult{AlreadyRevoked: already, Revocation: r}, nil
}

// GetBiscuitRevocation returns what RevokeBiscuit wrote for the copy.
func (s *Store) GetBiscuitRevocation(_ context.Context, bc limes.BiscuitCopy) (limes.BiscuitRevocation, error) {
	if err := bc.Validate(); err != nil {
		return limes.BiscuitRevocation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.revokedCopies[copyKeyOf(bc.CapabilityID(), bc.RevocationID())]
	if !ok {
		return limes.BiscuitRevocation{}, limes.ErrNotFound
	}
	r.RevocationID = slices.Clone(r.RevocationID)
	return r, nil
}

// Purge implements limes.Store, oldest expiry first and, among records
// expiring together, the deepest first, so a batch cut at its limit takes a
// child before its parent: Insert refuses a child that outlives its parent,
// so a child is due no later than its parent.
func (s *Store) Purge(_ context.Context, req limes.PurgeRequest) (limes.PurgeResult, error) {
	if err := req.Validate(); err != nil {
		return limes.PurgeResult{}, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = limes.DefaultHousekeepingLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := s.nowFn().Add(-req.Retention())
	var due []limes.Capability
	for _, c := range s.caps {
		if c.ExpiresAt.Before(cutoff) {
			due = append(due, c)
		}
	}
	depth := make(map[uuid.UUID]int, len(due))
	for _, c := range due {
		depth[c.ID] = s.depthLocked(c)
	}
	slices.SortFunc(due, func(a, b limes.Capability) int {
		return cmp.Or(a.ExpiresAt.Compare(b.ExpiresAt), cmp.Compare(depth[b.ID], depth[a.ID]), bytes.Compare(a.ID[:], b.ID[:]))
	})
	if len(due) > limit {
		due = due[:limit]
	}
	for _, c := range due {
		delete(s.caps, c.ID)
		delete(s.revoked, c.ID)
		delete(s.issuedBy, c.ID)
		s.forgetCopyRevocationsLocked(c.ID)
		delete(s.sessions, c.ID)
		delete(s.subjectIssuers, c.ID)
	}
	s.forgetExchangesLocked(func(limes.ExchangeKey) bool { return true }, cutoff)
	return limes.PurgeResult{Purged: int64(len(due))}, nil
}

// EraseTenantRecords implements limes.TenantRecordEraser: it revokes each
// of the tenant's capabilities not revoked yet and removes those Purge would
// remove at limes.MinPurgeRetention, leaving the rest to Purge.
func (s *Store) EraseTenantRecords(_ context.Context, req limes.EraseTenantRequest) (limes.EraseTenantResult, error) {
	if err := req.Validate(); err != nil {
		return limes.EraseTenantResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	cutoff := now.Add(-limes.MinPurgeRetention)
	var out limes.EraseTenantResult
	for id, c := range s.caps {
		if c.Subject.TenantID != req.TenantID {
			continue
		}
		if _, ok := s.revoked[id]; !ok {
			s.revokeLocked(id, limes.Revocation{RevokedAt: now, Note: req.Note, Actor: req.Actor})
			out.Revoked++
		}
		// A child expires no later than its parent, so the records due
		// hold each one's descendants: none is left without its parent.
		if !c.ExpiresAt.Before(cutoff) {
			out.Kept++
			continue
		}
		delete(s.caps, id)
		delete(s.revoked, id)
		delete(s.issuedBy, id)
		s.forgetCopyRevocationsLocked(id)
		delete(s.sessions, id)
		delete(s.subjectIssuers, id)
		out.Removed++
	}
	s.forgetExchangesLocked(func(k limes.ExchangeKey) bool { return k.TenantID == req.TenantID }, cutoff)
	return out, nil
}

// forgetCopyRevocationsLocked drops the copy revocations listed under capID,
// and with them only that capability's share of each id. s.mu must be held.
func (s *Store) forgetCopyRevocationsLocked(capID uuid.UUID) {
	maps.DeleteFunc(s.revokedCopies, func(k copyKey, _ limes.BiscuitRevocation) bool {
		if k.capID != capID {
			return false
		}
		if s.revokedIDs[k.id]--; s.revokedIDs[k.id] == 0 {
			delete(s.revokedIDs, k.id)
		}
		return true
	})
}

// depthLocked is how many of c's ancestors are on record, counted no
// further than one past MaxDelegationDepth: enough to order a purge, and
// bounded on a chain too deep or a corrupt cycle. s.mu must be held.
func (s *Store) depthLocked(c limes.Capability) int {
	n := 0
	for ok := true; ok && c.ParentID != uuid.Nil() && n <= limes.MaxDelegationDepth; n++ {
		c, ok = s.caps[c.ParentID]
		if !ok {
			break
		}
	}
	return n
}

// ListByPrincipal pages one principal's capabilities, as the Store contract
// orders them.
func (s *Store) ListByPrincipal(_ context.Context, req limes.ListByPrincipalRequest) (limes.Page[limes.Capability], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[limes.Capability]{}, err
	}
	after, err := parseIDCursor(req.Cursor)
	if err != nil {
		return limes.Page[limes.Capability]{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn()
	out := make([]limes.Capability, 0, len(s.caps))
	for id, c := range s.caps {
		if s.listsLocked(req, c, now) && (req.Cursor == "" || uuidLess(after, id)) {
			out = append(out, c.Clone())
		}
	}
	// Ascending id, the order the cursor seeks in.
	sort.Slice(out, func(i, j int) bool { return uuidLess(out[i].ID, out[j].ID) })
	limit := int(limes.PageLimit(req.Limit))
	if len(out) <= limit {
		return limes.Page[limes.Capability]{Items: out}, nil
	}
	out = out[:limit]
	return limes.Page[limes.Capability]{Items: out, Next: out[len(out)-1].ID.String()}, nil
}

// parseIDCursor reads a listing cursor, the id the last page ended on; the
// zero id for none.
func parseIDCursor(cursor string) (uuid.UUID, error) {
	if cursor == "" {
		return uuid.Nil(), nil
	}
	after, err := uuid.Parse(cursor)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("%w: memstore: cursor %q", limes.ErrInvalidRequest, cursor)
	}
	return after, nil
}

// listsLocked reports whether req lists c at now: its principal's, and
// neither expired nor revoked unless req includes those. s.mu must be held.
func (s *Store) listsLocked(req limes.ListByPrincipalRequest, c limes.Capability, now time.Time) bool {
	switch {
	case c.Subject.TenantID != req.TenantID, c.Subject.Type != req.PrincipalType, c.Subject.Subject != req.Subject:
		return false
	case !req.IncludeExpired && !c.ExpiresAt.After(now):
		return false
	}
	return req.IncludeRevoked || !s.isRevokedItselfLocked(c.ID)
}

// percent turns a fraction into a percentage.
const percent = 100

// uuidLess is the ascending id order Store.ListByPrincipal pages in:
// bytewise, as UUIDs compare.
func uuidLess(a, b uuid.UUID) bool { return bytes.Compare(a[:], b[:]) < 0 }

// ─── meter.UsageStore ─────────────────────────────────────────────

// sameCopies reports whether two lists of copy limits name the same copies,
// in the same order: a hold is settled under the copies it was made under.
func sameCopies(a, b []limes.CopyCeiling) bool {
	return slices.EqualFunc(a, b, func(x, y limes.CopyCeiling) bool { return bytes.Equal(x.RevocationID, y.RevocationID) })
}

// sameCopyIDs reports whether a ledger entry's copy ids are those of the
// copy limits a subject carries, in order.
func sameCopyIDs(ids [][]byte, copies []limes.CopyCeiling) bool {
	return slices.EqualFunc(ids, copies, func(id []byte, c limes.CopyCeiling) bool { return bytes.Equal(id, c.RevocationID) })
}

// lineage returns the ancestors whose counters move with capID's, and
// ErrNotFound when capID itself is not on record: with no record its
// ancestors cannot be read, and metering it alone would let it spend past
// every live ancestor's ceiling.
func (s *UsageStore) lineage(capID uuid.UUID) ([]limes.Capability, error) {
	return s.records.lineageOf(capID)
}

// Bump returns limes.ErrRequestLimitExceeded WITHOUT mutating when the
// increment would cross a copy's ceiling, the capability's or any
// ancestor's. A rejected call must be safe to retry. onBumped runs on the
// caller's context, once every ceiling has passed and before anything is
// counted, as Charge runs onCharged.
func (s *UsageStore) Bump(ctx context.Context, req meter.BumpRequest, onBumped func(ctx context.Context, b meter.Bumped) error) (meter.BumpReceipt, error) {
	if err := req.Validate(); err != nil {
		return meter.BumpReceipt{}, err
	}
	// The lineage is read under the usage lock, as DeleteUsage and PurgeOrphans
	// take it: read before, an ancestor they dropped meanwhile would have
	// its row written back.
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.notErasedLocked(req.Subject.TenantID()); err != nil {
		return meter.BumpReceipt{}, err
	}
	// A replay is answered before the lineage is read, as Charge answers
	// one: it counts nothing, so it needs no record.
	if receipt, replayed, err := s.replayBumpLocked(req); replayed {
		return receipt, err
	}
	ancestors, err := s.lineage(req.Subject.CapabilityID())
	if err != nil {
		return meter.BumpReceipt{}, err
	}
	if err := s.admitCopiesLocked(req.Subject, ancestors); err != nil {
		return meter.BumpReceipt{}, err
	}
	// Under a lease of its own or an ancestor's that holds requests, a bump
	// stops at the leaseholder; one that counts a Biscuit copy goes through
	// the whole chain, as a charge of one does.
	if len(req.Subject.Copies()) == 0 {
		if l, below, ok := s.leaseFor(req.Subject.CapabilityID(), ancestors, lease.coversBumps); ok {
			return s.bumpLeasedLocked(ctx, req, ancestors[:below], l, onBumped)
		}
	}
	count := s.usage[req.Subject.CapabilityID()].RequestCount
	if err := s.admitRequestLocked(req.Subject, ancestors); err != nil {
		return meter.BumpReceipt{RequestCount: count}, err
	}
	receipt := meter.BumpReceipt{RequestCount: count + 1}
	if err := runBumped(ctx, onBumped, receipt); err != nil {
		// Nothing has been counted — nothing to compensate.
		return meter.BumpReceipt{RequestCount: count}, err
	}
	s.countRequestLocked(req.Subject, ancestors)
	s.keepBumpLocked(req, receipt)
	return receipt, nil
}

// keyedBump is one bump counted under a BumpRequest.ExternalRef: who made
// it, what it returned, and when, by the store's clock.
type keyedBump struct {
	tenantID uuid.UUID
	copies   [][]byte
	count    int64
	at       time.Time
}

// replayBumpLocked is the receipt of the bump req's ExternalRef already
// names, replayed reporting whether there is one. Another tenant or copy
// conflicts, as for a charge; the error names the ref, never the other
// bump. s.mu must be held.
func (s *UsageStore) replayBumpLocked(req meter.BumpRequest) (receipt meter.BumpReceipt, replayed bool, err error) {
	if req.ExternalRef == "" {
		return meter.BumpReceipt{}, false, nil
	}
	b, ok := s.bumps[refKey{req.Subject.CapabilityID(), req.ExternalRef}]
	if !ok {
		return meter.BumpReceipt{}, false, nil
	}
	if b.tenantID != req.Subject.TenantID() || !sameCopyIDs(b.copies, req.Subject.Copies()) {
		return meter.BumpReceipt{}, true, fmt.Errorf("%w: %q", meter.ErrExternalRefConflict, req.ExternalRef)
	}
	return meter.BumpReceipt{RequestCount: b.count, Replayed: true}, true, nil
}

// keepBumpLocked records req, counted with receipt, under its ExternalRef,
// if it names one. s.mu must be held.
func (s *UsageStore) keepBumpLocked(req meter.BumpRequest, receipt meter.BumpReceipt) {
	if req.ExternalRef == "" {
		return
	}
	s.bumps[refKey{req.Subject.CapabilityID(), req.ExternalRef}] = keyedBump{
		tenantID: req.Subject.TenantID(), copies: copyIDsOf(req.Subject.Copies()), count: receipt.RequestCount, at: s.nowFn(),
	}
}

// runBumped runs onBumped, if any, on the bump receipt describes: on the
// caller's context, as this store has no transaction to put in it.
func runBumped(ctx context.Context, onBumped func(context.Context, meter.Bumped) error, receipt meter.BumpReceipt) error {
	if onBumped == nil {
		return nil
	}
	return onBumped(ctx, meter.Bumped{Receipt: receipt})
}

// admitRequestLocked refuses one more request of subject past a copy's,
// its own or an ancestor's request ceiling. s.mu must be held.
func (s *UsageStore) admitRequestLocked(subject limes.MeterSubject, ancestors []limes.Capability) error {
	for _, c := range subject.Copies() {
		if !c.AdmitsRequests(s.copies[copyKeyOf(subject.CapabilityID(), c.RevocationID)].requests + 1) {
			return fmt.Errorf("%w: copy %x", limes.ErrRequestLimitExceeded, c.RevocationID)
		}
	}
	return s.admitRequestsLocked(subject, ancestors, 1)
}

// admitRequestsLocked refuses n more requests of subject past its own or
// an ancestor's request ceiling, the requests leases hold of each counted
// as made. s.mu must be held.
func (s *UsageStore) admitRequestsLocked(subject limes.MeterSubject, ancestors []limes.Capability, n int64) error {
	used := func(id uuid.UUID) int64 { u := s.usage[id]; return u.RequestCount + u.ReservedRequests }
	if !subject.Requests().AdmitsMore(used(subject.CapabilityID()), n) {
		return limes.ErrRequestLimitExceeded
	}
	for _, a := range ancestors {
		if !a.Caveats.Requests.AdmitsMore(used(a.ID), n) {
			return fmt.Errorf("%w: ancestor %s", limes.ErrRequestLimitExceeded, a.ID)
		}
	}
	return nil
}

// countRequestLocked counts one more request of subject on it, each
// ancestor and each copy, and gives a counter that names no unit subject's.
// s.mu must be held.
func (s *UsageStore) countRequestLocked(subject limes.MeterSubject, ancestors []limes.Capability) {
	unit := subject.UnitCode()
	for _, a := range ancestors {
		au := s.usage[a.ID]
		au.CapabilityID = a.ID
		au.RequestCount++
		au.UnitCode = cmp.Or(au.UnitCode, unit)
		s.putUsageLocked(a.ID, subject.TenantID(), au)
	}
	for _, c := range subject.Copies() {
		key := copyKeyOf(subject.CapabilityID(), c.RevocationID)
		cc := s.copies[key]
		cc.requests++
		s.putCopyLocked(key, cc, ancestorIDs(ancestors))
	}
	u := s.usage[subject.CapabilityID()]
	u.CapabilityID = subject.CapabilityID()
	u.RequestCount++
	u.UnitCode = cmp.Or(u.UnitCode, unit)
	s.putUsageLocked(subject.CapabilityID(), subject.TenantID(), u)
}

// hold is one open reservation and every counter it holds against.
type hold struct {
	id        uuid.UUID
	capID     uuid.UUID
	ancestors []uuid.UUID
	tenantID  uuid.UUID
	amount    limes.Nanos
	unit      string
	op        limes.Op
	actor     string
	expires   time.Time
	copies    []limes.CopyCeiling
}

// Charge applies the ceiling chain and commits atomically.
//
// The staging semantic is the point of this method: every mutation is computed
// into locals, onCharged runs, and only if it succeeds are the counters and the
// ledger published. A rejection by any ceiling, or an error from onCharged,
// therefore leaves EVERY counter and the ledger exactly as they were — which
// is the atomicity guarantee.
func (s *UsageStore) Charge(
	ctx context.Context,
	req meter.ChargeRequest,
	onCharged func(ctx context.Context, c meter.Charged) error,
) (meter.ChargeReceipt, error) {
	if err := req.Validate(); err != nil {
		return meter.ChargeReceipt{}, err
	}
	unit := req.Subject.UnitCode()
	// The lineage is read under the usage lock, as DeleteUsage and PurgeOrphans
	// take it: read before, an ancestor they dropped meanwhile would have
	// its row written back.
	s.mu.Lock()
	defer s.mu.Unlock()
	// An erased tenant is refused before anything, a replay included, as
	// pgstore refuses it: nothing of the tenant is counted or answered again.
	if err := s.notErasedLocked(req.Subject.TenantID()); err != nil {
		return meter.ChargeReceipt{}, err
	}
	// A replay is answered before the lineage is read: it moves nothing, so
	// it needs no record, and a capability purged since still gets its
	// receipt, as a settled hold does.
	if receipt, replayed, err := s.replayChargeLocked(req, unit); replayed {
		return receipt, err
	}
	ancestors, err := s.lineage(req.Subject.CapabilityID())
	if err != nil {
		return meter.ChargeReceipt{}, err
	}
	if err := s.admitCopiesLocked(req.Subject, ancestors); err != nil {
		return meter.ChargeReceipt{}, err
	}
	// Under a lease of its own or an ancestor's, a charge that refuses past
	// a ceiling stops at the leaseholder; one that records an overrun, or
	// that counts a Biscuit copy — whose quota counts on every ancestor —
	// goes through the whole chain, which the lease holds budget of too.
	if req.Overrun != meter.OverrunPolicyRecord && len(req.Subject.Copies()) == 0 {
		if l, below, ok := s.leaseFor(req.Subject.CapabilityID(), ancestors, lease.coversCharges); ok {
			return s.chargeLeasedLocked(ctx, req, unit, ancestors, ancestors[:below], l, onCharged)
		}
	}
	return s.chargeLocked(ctx, req, unit, ancestors, nil, onCharged)
}

// replayChargeLocked is the receipt of the charge req's ExternalRef already
// names, replayed reporting whether there is one. Another copy charges its
// own counters, and the receipt is the first copy's, so it conflicts as
// another cost does; the error names the ref, never the other charge. s.mu
// must be held.
func (s *UsageStore) replayChargeLocked(req meter.ChargeRequest, unit string) (receipt meter.ChargeReceipt, replayed bool, err error) {
	if req.ExternalRef == "" {
		return meter.ChargeReceipt{}, false, nil
	}
	e, ok := entryLocked(s, s.byRef, refKey{req.Subject.CapabilityID(), req.ExternalRef})
	if !ok {
		return meter.ChargeReceipt{}, false, nil
	}
	if e.Amount != req.Amount || e.UnitCode != unit || e.TenantID != req.Subject.TenantID() || !sameCopyIDs(e.Copies, req.Subject.Copies()) {
		return meter.ChargeReceipt{}, true, fmt.Errorf("%w: %q", meter.ErrExternalRefConflict, req.ExternalRef)
	}
	return s.replayLocked(e), true, nil
}

// ChargeByRef returns the charge a capability took under req.ExternalRef.
func (s *UsageStore) ChargeByRef(_ context.Context, req meter.ChargeByRefRequest) (meter.ChargeRecord, error) {
	if err := req.Validate(); err != nil {
		return meter.ChargeRecord{}, err
	}
	capID, externalRef := req.CapabilityID, req.ExternalRef
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := entryLocked(s, s.byRef, refKey{capID, externalRef})
	if !ok {
		return meter.ChargeRecord{}, meter.ErrChargeNotFound
	}
	return e.record(), nil
}

// GetCharge returns one charge of the ledger by its id.
func (s *UsageStore) GetCharge(_ context.Context, chargeID uuid.UUID) (meter.ChargeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := entryLocked(s, s.byCharge, chargeID)
	if !ok {
		return meter.ChargeRecord{}, meter.ErrChargeNotFound
	}
	return e.record(), nil
}

// record is the entry as the Meter contract reads a charge back.
func (e ledgerEntry) record() meter.ChargeRecord {
	return meter.ChargeRecord{
		ID: e.ID, CapabilityID: e.CapabilityID, TenantID: e.TenantID, Amount: e.Amount, RefundedAmount: e.RefundedAmount,
		UnitCode: e.UnitCode, ExternalRef: e.ExternalRef, Overrun: e.Overrun, Op: e.Op, Actor: e.Actor, At: e.At,
	}
}

// entryLocked returns the ledger entry index files under key. s.mu must be
// held.
func entryLocked[K comparable](s *UsageStore, index map[K]int, key K) (ledgerEntry, bool) {
	i, ok := index[key]
	if !ok {
		return ledgerEntry{}, false
	}
	return s.ledger[i], true
}

// putUsageLocked writes capID's usage row, of tenant. s.mu must be held.
func (s *UsageStore) putUsageLocked(capID, tenant uuid.UUID, u meter.Usage) {
	if !hasKey(s.usage, capID) {
		s.born[capID] = s.nextSeqLocked()
	}
	s.usage[capID] = u
	s.tenantOf[capID] = tenant
}

// dropUsageLocked removes capID's usage row. s.mu must be held.
func (s *UsageStore) dropUsageLocked(capID uuid.UUID) {
	delete(s.usage, capID)
	delete(s.tenantOf, capID)
	delete(s.born, capID)
}

// appendLocked numbers a new charge and adds it to the ledger and its
// indexes. s.mu must be held.
func (s *UsageStore) appendLocked(entry ledgerEntry) {
	entry.seq = s.nextSeqLocked()
	s.indexLocked(entry)
}

// rebuildLedgerLocked makes kept the ledger, each charge keeping the number
// it was taken at: a refund reads it to tell the counters that counted the
// charge from those restarted since. s.mu must be held.
func (s *UsageStore) rebuildLedgerLocked(kept []ledgerEntry) {
	s.ledger = nil
	clear(s.byCharge)
	clear(s.byRef)
	clear(s.byReservation)
	clear(s.byRefund)
	for _, e := range kept {
		s.indexLocked(e)
	}
}

// indexLocked adds entry, as numbered, to the ledger and its indexes. s.mu
// must be held.
func (s *UsageStore) indexLocked(entry ledgerEntry) {
	i := len(s.ledger)
	s.ledger = append(s.ledger, entry)
	s.byCharge[entry.ID] = i
	if entry.ExternalRef != "" {
		s.byRef[refKey{entry.CapabilityID, entry.ExternalRef}] = i
	}
	if entry.ReservationID != uuid.Nil() {
		s.byReservation[entry.ReservationID] = i
	}
	for id := range entry.refunds {
		s.byRefund[id] = i
	}
}

// replayLocked is the receipt for a charge already in the ledger, returned
// when the same charge arrives again. s.mu must be held.
func (s *UsageStore) replayLocked(e ledgerEntry) meter.ChargeReceipt {
	return meter.ChargeReceipt{
		ChargeID: e.ID, SpentAmount: s.usage[e.CapabilityID].SpentAmount,
		Replayed: true, Overrun: e.Overrun, TenantID: e.TenantID, UnitCode: e.UnitCode,
	}
}

func ancestorIDs(ancestors []limes.Capability) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(ancestors))
	for _, a := range ancestors {
		ids = append(ids, a.ID)
	}
	return ids
}

// chargeLocked checks every ceiling and, if all admit the charge, publishes
// it together with the release of settling (when non-nil). The charge is
// spent on ancestors, the lineage as it stands; the hold is released from the
// ancestors that hold it, which a row dropped since may have left. Held
// amounts count against each ceiling, except the one being settled where it
// is held. s.mu must be held.
func (s *UsageStore) chargeLocked(
	ctx context.Context,
	req meter.ChargeRequest,
	unit string,
	ancestors []limes.Capability,
	settling *hold,
	onCharged func(ctx context.Context, c meter.Charged) error,
) (meter.ChargeReceipt, error) {
	var released limes.Nanos
	var holders []uuid.UUID
	reservationID := uuid.Nil()
	if settling != nil {
		released = settling.amount
		holders = settling.ancestors
		reservationID = settling.id
	}
	// crossed decides a ceiling the charge would cross: under OverrunPolicyRecord
	// the charge goes on and the receipt says so; otherwise it is refused
	// with err, and nothing has been published.
	overrun := false
	crossed := func(err error) error {
		if req.Overrun == meter.OverrunPolicyRecord {
			overrun = true
			return nil
		}
		return err
	}

	u := s.usage[req.Subject.CapabilityID()]
	refused := meter.ChargeReceipt{SpentAmount: u.SpentAmount, TenantID: req.Subject.TenantID(), UnitCode: unit}
	if err := s.checkCeilingsLocked(ceilingCheck{
		amount: req.Amount, released: released, holders: holders, maxBudget: req.Subject.Budget(), unit: unit,
		capID: req.Subject.CapabilityID(), tenantID: req.Subject.TenantID(), ancestors: ancestors, copies: req.Subject.Copies(),
	}, crossed); err != nil {
		return refused, err
	}
	receipt := meter.ChargeReceipt{
		ChargeID: uuid.New(), SpentAmount: u.SpentAmount + req.Amount, Overrun: overrun, TenantID: req.Subject.TenantID(), UnitCode: unit,
	}

	// the caller's side effect, on the caller's context — this store has no
	// transaction to put in it — before anything is published
	if onCharged != nil {
		if err := onCharged(ctx, meter.Charged{Receipt: receipt}); err != nil {
			// Nothing has been published — nothing to compensate.
			return refused, err
		}
	}

	// ── commit: publish every staged mutation together ──
	s.spendLocked(req, unit, ancestors, holders, released)
	s.appendLocked(ledgerEntry{
		ID: receipt.ChargeID, CapabilityID: req.Subject.CapabilityID(), Ancestors: ancestorIDs(ancestors),
		TenantID: req.Subject.TenantID(), Amount: req.Amount, UnitCode: unit,
		Op: req.Op, Actor: req.Actor, At: s.nowFn(), Copies: copyIDsOf(req.Subject.Copies()),
		ExternalRef: req.ExternalRef, ReservationID: reservationID, Overrun: overrun,
		tenantPeriod: s.periods[req.Subject.TenantID()],
	})
	return receipt, nil
}

// spendLocked adds req's amount to every counter it is spent on — the
// capability, its ancestors, its tenant and its copies — releasing what the
// holders held of it. s.mu must be held.
func (s *UsageStore) spendLocked(req meter.ChargeRequest, unit string, ancestors []limes.Capability, holders []uuid.UUID, released limes.Nanos) {
	capID, tenantID := req.Subject.CapabilityID(), req.Subject.TenantID()
	u := s.usage[capID]
	u.CapabilityID = capID
	u.SpentAmount += req.Amount
	u.ReservedAmount = max0(u.ReservedAmount - released)
	u.UnitCode = unit
	s.putUsageLocked(capID, tenantID, u)
	for _, a := range ancestors {
		au := s.usage[a.ID]
		au.CapabilityID = a.ID
		au.SpentAmount += req.Amount
		au.UnitCode = cmp.Or(au.UnitCode, unit)
		s.putUsageLocked(a.ID, tenantID, au)
	}
	for _, id := range holders {
		if au, ok := s.usage[id]; ok {
			au.ReservedAmount = max0(au.ReservedAmount - released)
			s.putUsageLocked(id, tenantID, au)
		}
	}
	b := s.tenantLocked(tenantID, unit)
	b.SpentAmount += req.Amount
	b.ReservedAmount = max0(b.ReservedAmount - released)
	b.UpdatedAt = s.nowFn()
	s.budgets[tenantID] = b
	for _, c := range req.Subject.Copies() {
		key := copyKeyOf(capID, c.RevocationID)
		cc := s.copies[key]
		cc.spent += req.Amount
		cc.reserved = max0(cc.reserved - released)
		s.putCopyLocked(key, cc, ancestorIDs(ancestors))
	}
}

// copyIDsOf is the revocation ids of copies, in order.
func copyIDsOf(copies []limes.CopyCeiling) [][]byte {
	ids := make([][]byte, 0, len(copies))
	for _, c := range copies {
		ids = append(ids, c.RevocationID)
	}
	return ids
}

// tenantLocked returns the tenant's aggregate row, or a new one without a
// ceiling, in unit when the row counts in none yet: the unit of what it
// counts, not one a ceiling set. The aggregate counts from
// the first charge or hold, not from the first SetTenantBudget, so a ceiling
// set later is measured against what the tenant has already spent and
// holds. s.mu must be held.
func (s *UsageStore) tenantLocked(tenantID uuid.UUID, unit string) meter.TenantBudget {
	if b, ok := s.budgets[tenantID]; ok {
		if b.Ceiling.UnitCode == "" {
			b.Ceiling.UnitCode = unit
		}
		return b
	}
	// A ceiling never set lifts nothing and limits nothing: the row only
	// counts, until SetTenantBudget gives it a ceiling.
	return meter.TenantBudget{
		TenantID: tenantID, Ceiling: limes.BudgetCeiling{Unlimited: true, UnitCode: unit}, PeriodStart: s.nowFn(),
	}
}

// ceilingCheck is an amount measured against every ceiling. released is
// the amount of a hold being settled by it, which no longer counts.
type ceilingCheck struct {
	amount, released limes.Nanos
	// holders are the ancestors that hold released; the capability, its
	// copies and its tenant always do.
	holders         []uuid.UUID
	maxBudget       limes.BudgetCeiling // the capability's own, from its token
	unit            string              // normalised
	capID, tenantID uuid.UUID
	ancestors       []limes.Capability
	copies          []limes.CopyCeiling
}

// checkCeilingsLocked measures c against the copy's ceilings innermost
// first, then the capability's, each ancestor's and the tenant aggregate's,
// with whatever is already spent and held, when c adds to it. Each ceiling c would cross goes
// to crossed, which returns the error to stop on or nil to carry on.
// s.mu must be held.
func (s *UsageStore) checkCeilingsLocked(c ceilingCheck, crossed func(error) error) error {
	if err := s.checkUnitsLocked(c); err != nil {
		return err
	}
	if err := s.checkRangeLocked(c); err != nil {
		return err
	}
	if err := s.checkCopyCeilingsLocked(c, crossed); err != nil {
		return err
	}
	if err := s.checkCapabilityCeilingLocked(c, crossed); err != nil {
		return err
	}
	if err := s.checkAncestorCeilingsLocked(c, crossed); err != nil {
		return err
	}
	return s.checkTenantCeilingLocked(c, crossed)
}

// withinHold reports whether c settles at or below its hold, which adds
// nothing to a counter that holds it, so no ceiling there can refuse it —
// not even one crossed since the hold was made. Only the excess must fit.
// An ancestor that does not hold it takes the whole amount.
func (c ceilingCheck) withinHold() bool { return c.amount <= c.released }

// checkCopyCeilingsLocked measures c against each copy's budget, innermost
// first. s.mu must be held.
func (s *UsageStore) checkCopyCeilingsLocked(c ceilingCheck, crossed func(error) error) error {
	if c.withinHold() {
		return nil
	}
	for _, cp := range c.copies {
		cc := s.copies[copyKeyOf(c.capID, cp.RevocationID)]
		if !cp.AdmitsBudget(cc.spent + cc.reserved - c.released + c.amount) {
			if err := crossed(fmt.Errorf("%w: copy %x", limes.ErrBudgetExceeded, cp.RevocationID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkCapabilityCeilingLocked measures c against the capability's own
// budget. s.mu must be held.
func (s *UsageStore) checkCapabilityCeilingLocked(c ceilingCheck, crossed func(error) error) error {
	u := s.usage[c.capID]
	if c.withinHold() || c.maxBudget.Admits(u.SpentAmount+u.ReservedAmount-c.released+c.amount) {
		return nil
	}
	return crossed(limes.ErrBudgetExceeded)
}

// checkAncestorCeilingsLocked measures c against each ancestor's budget,
// less what that ancestor holds of it. s.mu must be held.
func (s *UsageStore) checkAncestorCeilingsLocked(c ceilingCheck, crossed func(error) error) error {
	for _, a := range c.ancestors {
		au := s.usage[a.ID]
		held := limes.Nanos(0)
		if slices.Contains(c.holders, a.ID) {
			held = c.released
		}
		if c.amount <= held {
			continue
		}
		if !a.Caveats.Budget.Admits(au.SpentAmount + au.ReservedAmount - held + c.amount) {
			if err := crossed(fmt.Errorf("%w: ancestor %s", limes.ErrBudgetExceeded, a.ID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkTenantCeilingLocked measures c against its tenant's aggregate
// budget, when it has one. s.mu must be held.
func (s *UsageStore) checkTenantCeilingLocked(c ceilingCheck, crossed func(error) error) error {
	b, ok := s.budgets[c.tenantID]
	if !ok || c.withinHold() || b.Ceiling.Admits(b.SpentAmount+c.amount+max0(b.ReservedAmount-c.released)) {
		return nil
	}
	return crossed(limes.ErrTenantBudgetExceeded)
}

// checkUnitsLocked refuses an amount in a unit other than one a counter it
// would move already counts in. Like the range, it is not a ceiling an
// overrun may cross: the sum would mean nothing. s.mu must be held.
func (s *UsageStore) checkUnitsLocked(c ceilingCheck) error {
	differs := func(have string) bool { return have != "" && have != c.unit }
	if differs(s.usage[c.capID].UnitCode) {
		return fmt.Errorf("%w: capability %s counts in %s, not %s",
			limes.ErrUnitCodeMismatch, c.capID, s.usage[c.capID].UnitCode, c.unit)
	}
	for _, a := range c.ancestors {
		if have := s.usage[a.ID].UnitCode; differs(have) {
			return fmt.Errorf("%w: ancestor %s counts in %s, not %s", limes.ErrUnitCodeMismatch, a.ID, have, c.unit)
		}
	}
	if b, ok := s.budgets[c.tenantID]; ok && differs(b.Ceiling.UnitCode) {
		return fmt.Errorf("%w: tenant %s counts in %s, not %s", limes.ErrUnitCodeMismatch, c.tenantID, b.Ceiling.UnitCode, c.unit)
	}
	return nil
}

// checkRangeLocked keeps every counter c would move within MaxNanos, the
// range a store holds. Unlike a ceiling it is not an overrun to record: past
// it the amount could not be counted at all. s.mu must be held.
func (s *UsageStore) checkRangeLocked(c ceilingCheck) error {
	fits := func(spent, reserved limes.Nanos) bool {
		return spent+max0(reserved-c.released) <= limes.MaxNanos-c.amount
	}
	ok := true
	for _, cp := range c.copies {
		cc := s.copies[copyKeyOf(c.capID, cp.RevocationID)]
		ok = ok && fits(cc.spent, cc.reserved)
	}
	u := s.usage[c.capID]
	ok = ok && fits(u.SpentAmount, u.ReservedAmount)
	for _, a := range c.ancestors {
		au := s.usage[a.ID]
		ok = ok && fits(au.SpentAmount, au.ReservedAmount)
	}
	if b, found := s.budgets[c.tenantID]; found {
		ok = ok && fits(b.SpentAmount, b.ReservedAmount)
	}
	if !ok {
		return fmt.Errorf("%w: %s more", meter.ErrCounterOverflow, c.amount)
	}
	return nil
}

// Reserve holds an amount against every ceiling Charge checks.
func (s *UsageStore) Reserve(_ context.Context, req meter.ReserveRequest) (meter.Reservation, error) {
	if err := req.Validate(); err != nil {
		return meter.Reservation{}, err
	}
	unit := req.Subject.UnitCode()
	// The lineage is read under the usage lock, as DeleteUsage and PurgeOrphans
	// take it: read before, an ancestor they dropped meanwhile would have
	// its row written back.
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, keyed, err := s.reservedLocked(req, unit); keyed {
		return r, err
	}
	if err := s.notErasedLocked(req.Subject.TenantID()); err != nil {
		return meter.Reservation{}, err
	}
	ancestors, err := s.lineage(req.Subject.CapabilityID())
	if err != nil {
		return meter.Reservation{}, err
	}
	if err := s.admitCopiesLocked(req.Subject, ancestors); err != nil {
		return meter.Reservation{}, err
	}

	refuse := func(err error) error { return err }
	if err := s.checkCeilingsLocked(ceilingCheck{
		amount: req.Amount, maxBudget: req.Subject.Budget(), unit: unit,
		capID: req.Subject.CapabilityID(), tenantID: req.Subject.TenantID(), ancestors: ancestors, copies: req.Subject.Copies(),
	}, refuse); err != nil {
		return meter.Reservation{}, err
	}
	expires, err := s.holdExpiry(req.Subject.CapabilityID(), cmp.Or(req.TTL, meter.DefaultReservationTTL))
	if err != nil {
		return meter.Reservation{}, err
	}
	h := hold{
		id:    cmp.Or(req.ReservationID, uuid.New()),
		capID: req.Subject.CapabilityID(), ancestors: ancestorIDs(ancestors), tenantID: req.Subject.TenantID(),
		amount: req.Amount, unit: unit, op: req.Op, actor: req.Actor,
		expires: expires, copies: req.Subject.Copies(),
	}
	s.applyHoldLocked(h, +1)
	s.holds[h.id] = h
	return h.reservation(), nil
}

// reservedLocked answers a Reserve whose ReservationID is on record
// already: keyed reports that it is, with the hold again when it was made
// for req, and ErrReserveConflict when it was made for another request or
// has been settled. A hold expired and not yet released is still on record,
// and replays as it is. s.mu must be held.
func (s *UsageStore) reservedLocked(req meter.ReserveRequest, unit string) (r meter.Reservation, keyed bool, err error) {
	id := req.ReservationID
	if id == uuid.Nil() {
		return meter.Reservation{}, false, nil
	}
	if hasKey(s.byReservation, id) {
		return meter.Reservation{}, true, fmt.Errorf("%w: %s is settled", meter.ErrReserveConflict, id)
	}
	h, ok := s.holds[id]
	if !ok {
		return meter.Reservation{}, false, nil
	}
	if !h.madeFor(req, unit) {
		return meter.Reservation{}, true, fmt.Errorf("%w: %s", meter.ErrReserveConflict, id)
	}
	r = h.reservation()
	r.Replayed = true
	return r, true, nil
}

// madeFor reports whether h is the hold req, in unit, makes: the same
// subject, copies, amount, unit and attribution.
func (h hold) madeFor(req meter.ReserveRequest, unit string) bool {
	subject := req.Subject
	return h.capID == subject.CapabilityID() && h.tenantID == subject.TenantID() &&
		sameCopyIDs(copyIDsOf(h.copies), subject.Copies()) &&
		h.amount == req.Amount && h.unit == unit && h.op == req.Op && h.actor == req.Actor
}

// holdExpiry is when a hold of capID made now for ttl ends: with its
// capability at the latest, since past it no one can settle the hold, and
// it would keep the ancestors' budget held. A capability already expired
// could hold nothing anyone may settle.
func (s *UsageStore) holdExpiry(capID uuid.UUID, ttl time.Duration) (time.Time, error) {
	now := s.nowFn()
	expires := now.Add(ttl)
	capExpires := s.records.expiryOf(capID)
	if capExpires.IsZero() {
		return expires, nil
	}
	if !capExpires.After(now) {
		return time.Time{}, limes.ErrExpired
	}
	if capExpires.Before(expires) {
		return capExpires, nil
	}
	return expires, nil
}

// applyHoldLocked adds (sign +1) or removes (sign -1) a hold on every counter.
func (s *UsageStore) applyHoldLocked(h hold, sign limes.Nanos) {
	for _, id := range append([]uuid.UUID{h.capID}, h.ancestors...) {
		u := s.usage[id]
		u.CapabilityID = id
		u.ReservedAmount = max0(u.ReservedAmount + sign*h.amount)
		if u.UnitCode == "" {
			u.UnitCode = h.unit
		}
		s.putUsageLocked(id, h.tenantID, u)
	}
	b := s.tenantLocked(h.tenantID, h.unit)
	b.ReservedAmount = max0(b.ReservedAmount + sign*h.amount)
	b.UpdatedAt = s.nowFn()
	s.budgets[h.tenantID] = b
	// Placing a hold counts a new copy under the ancestors it was admitted
	// against; removing one only lowers what a copy still on record holds,
	// so it never brings back, and counts again, a copy since dropped.
	for _, c := range h.copies {
		key := copyKeyOf(h.capID, c.RevocationID)
		cc, ok := s.copies[key]
		if !ok && sign < 0 {
			continue
		}
		cc.reserved = max0(cc.reserved + sign*h.amount)
		s.putCopyLocked(key, cc, h.ancestors)
	}
}

// Settle charges the actual cost in place of a reservation.
func (s *UsageStore) Settle(
	ctx context.Context,
	req meter.SettleRequest,
	onCharged func(ctx context.Context, c meter.Charged) error,
) (meter.ChargeReceipt, error) {
	if err := req.Validate(); err != nil {
		return meter.ChargeReceipt{}, err
	}
	// A direct charge is filed under the zero reservation id, so the zero id
	// must not reach the replay lookup below.
	if req.ReservationID == uuid.Nil() {
		return meter.ChargeReceipt{}, meter.ErrReservationNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	h, ok := s.holds[req.ReservationID]
	if !ok {
		if receipt, settled, err := s.settledLocked(req); settled {
			return receipt, err
		}
		return meter.ChargeReceipt{}, meter.ErrReservationNotFound
	}
	if !s.holdServesLocked(h, req.Subject) {
		return meter.ChargeReceipt{}, meter.ErrReservationNotFound
	}
	return s.settleHoldLocked(ctx, req, h, onCharged)
}

// settledLocked is the receipt of req's reservation, settled already by the
// same subject: settled reports whether it was, and a settle of another
// amount conflicts. A reservation of another capability or tenant, or
// settled under other copies, is none of this one's: its receipt is not this
// subject's to read back either. s.mu must be held.
func (s *UsageStore) settledLocked(req meter.SettleRequest) (receipt meter.ChargeReceipt, settled bool, err error) {
	e, found := entryLocked(s, s.byReservation, req.ReservationID)
	if !found || e.CapabilityID != req.Subject.CapabilityID() || e.TenantID != req.Subject.TenantID() || !sameCopyIDs(e.Copies, req.Subject.Copies()) {
		return meter.ChargeReceipt{}, false, nil
	}
	if e.Amount != req.Amount {
		return meter.ChargeReceipt{}, true, fmt.Errorf("%w: %s", meter.ErrSettleConflict, req.ReservationID)
	}
	return s.replayLocked(e), true, nil
}

// holdServesLocked reports whether h is a live hold of subject's, under
// the copies subject presents. s.mu must be held.
func (s *UsageStore) holdServesLocked(h hold, subject limes.MeterSubject) bool {
	return h.capID == subject.CapabilityID() && h.tenantID == subject.TenantID() &&
		h.expires.After(s.nowFn()) && sameCopies(h.copies, subject.Copies())
}

// settleHoldLocked charges req against the hold h it settles, and releases
// the hold. The charge is the reservation's: its tenant, unit and the copy
// limits it was made under, against the subject's own ceiling. s.mu must be
// held.
func (s *UsageStore) settleHoldLocked(
	ctx context.Context,
	req meter.SettleRequest,
	h hold,
	onCharged func(ctx context.Context, c meter.Charged) error,
) (meter.ChargeReceipt, error) {
	ancestors, err := s.lineage(h.capID)
	if err != nil {
		return meter.ChargeReceipt{}, err
	}
	budget := req.Subject.Budget()
	budget.UnitCode = h.unit
	held := link.NewMeterSubject(link.MeterSubjectFields{
		CapabilityID: h.capID, TenantID: h.tenantID, Requests: req.Subject.Requests(),
		Budget: budget, Copies: h.copies,
	}).(limes.MeterSubject)
	receipt, err := s.chargeLocked(ctx, meter.ChargeRequest{
		Subject: held, Amount: req.Amount, Op: h.op, Actor: h.actor, Overrun: req.Overrun,
	}, h.unit, ancestors, &h, onCharged)
	if err != nil {
		return receipt, err
	}
	delete(s.holds, req.ReservationID)
	return receipt, nil
}

// reservation is the hold as the Meter contract reads it back.
func (h hold) reservation() meter.Reservation {
	return meter.Reservation{
		ID: h.id, CapabilityID: h.capID, TenantID: h.tenantID, Amount: h.amount, UnitCode: h.unit,
		Op: h.op, Actor: h.actor, Copies: heldCopies(h.copies), ExpiresAt: h.expires,
	}
}

// heldCopies is the copies a hold is on, with their budgets alone.
func heldCopies(copies []limes.CopyCeiling) []meter.HeldCopy {
	if len(copies) == 0 {
		return nil
	}
	out := make([]meter.HeldCopy, len(copies))
	for i, c := range copies {
		h := meter.HeldCopy{RevocationID: slices.Clone(c.RevocationID)}
		if c.Budget != nil {
			b := *c.Budget
			h.Budget = &b
		}
		out[i] = h
	}
	return out
}

// GetReservation returns a hold that still counts, expired or not.
func (s *UsageStore) GetReservation(_ context.Context, reservationID uuid.UUID) (meter.Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.holds[reservationID]
	if !ok {
		return meter.Reservation{}, meter.ErrReservationNotFound
	}
	return h.reservation(), nil
}

// ListReservations returns the capability's own holds, soonest to expire first.
func (s *UsageStore) ListReservations(_ context.Context, req meter.ListReservationsRequest) (limes.Page[meter.Reservation], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[meter.Reservation]{}, err
	}
	return s.listHolds(req.Cursor, req.Limit, func(h hold) bool { return h.capID == req.CapabilityID })
}

// ListTenantReservations implements meter.TenantReservationLister: the
// tenant's holds, soonest to expire first.
func (s *UsageStore) ListTenantReservations(_ context.Context, req meter.ListTenantReservationsRequest) (limes.Page[meter.Reservation], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[meter.Reservation]{}, err
	}
	return s.listHolds(req.Cursor, req.Limit, func(h hold) bool { return h.tenantID == req.TenantID })
}

// listHolds is a page, past cursor, of the holds of which admits, soonest
// to expire first, ties by id.
func (s *UsageStore) listHolds(cursor string, pageLimit int, admits func(hold) bool) (limes.Page[meter.Reservation], error) {
	var after *reservationPlace
	if cursor != "" {
		p, err := parseReservationPlace(cursor)
		if err != nil {
			return limes.Page[meter.Reservation]{}, err
		}
		after = &p
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []meter.Reservation{}
	for _, h := range s.holds {
		if admits(h) && (after == nil || after.before(placeOf(h.reservation()))) {
			out = append(out, h.reservation())
		}
	}
	// Soonest to expire first, ties by id.
	sort.Slice(out, func(i, j int) bool { return placeOf(out[i]).before(placeOf(out[j])) })
	limit := int(limes.PageLimit(pageLimit))
	if len(out) <= limit {
		return limes.Page[meter.Reservation]{Items: out}, nil
	}
	out = out[:limit]
	return limes.Page[meter.Reservation]{Items: out, Next: placeOf(out[len(out)-1]).String()}, nil
}

// reservationPlace is a reservation's place in ListReservations' order, and
// memstore's cursor: its expiry and id.
type reservationPlace struct {
	expires time.Time
	id      uuid.UUID
}

func placeOf(r meter.Reservation) reservationPlace { return reservationPlace{r.ExpiresAt, r.ID} }

func (p reservationPlace) before(q reservationPlace) bool {
	if !p.expires.Equal(q.expires) {
		return p.expires.Before(q.expires)
	}
	return uuidLess(p.id, q.id)
}

// reservationCursorSep separates a cursor's fields: the expiry's Unix
// seconds, its nanoseconds within the second, and the id. Seconds and
// nanoseconds apart, because a single count of Unix nanoseconds overflows
// past year 2262, and a hold's TTL reaches further.
const reservationCursorSep = "_"

// reservationCursorFields is how many fields a cursor has.
const reservationCursorFields = 3

func (p reservationPlace) String() string {
	return strings.Join([]string{
		strconv.FormatInt(p.expires.Unix(), 10),
		strconv.Itoa(p.expires.Nanosecond()),
		p.id.String(),
	}, reservationCursorSep)
}

func parseReservationPlace(cursor string) (reservationPlace, error) {
	invalid := fmt.Errorf("%w: memstore: cursor %q", limes.ErrInvalidRequest, cursor)
	fields := strings.Split(cursor, reservationCursorSep)
	if len(fields) != reservationCursorFields {
		return reservationPlace{}, invalid
	}
	sec, err1 := strconv.ParseInt(fields[0], 10, 64)
	nsec, err2 := strconv.ParseInt(fields[1], 10, 64)
	id, err3 := uuid.Parse(fields[2])
	if err1 != nil || err2 != nil || err3 != nil || nsec < 0 || nsec >= int64(time.Second) {
		return reservationPlace{}, invalid
	}
	return reservationPlace{time.Unix(sec, nsec), id}, nil
}

// Release ends a reservation without charging. Idempotent; a hold of
// another capability or tenant, or of other copies, is left held.
func (s *UsageStore) Release(_ context.Context, req meter.ReleaseRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.holds[req.ReservationID]
	if !ok || h.capID != req.Subject.CapabilityID() || h.tenantID != req.Subject.TenantID() || !sameCopies(h.copies, req.Subject.Copies()) {
		return nil
	}
	s.applyHoldLocked(h, -1)
	delete(s.holds, req.ReservationID)
	return nil
}

// ReleaseExpired releases the holds past their expiry, soonest expired
// first, at most a batch (meter.HousekeepingLimit), then settles every
// lease past its expiry.
func (s *UsageStore) ReleaseExpired(_ context.Context, req meter.ReleaseExpiredRequest) (meter.ReleaseExpiredResult, error) {
	if err := req.Validate(); err != nil {
		return meter.ReleaseExpiredResult{}, err
	}
	limit := meter.HousekeepingLimit(req.Limit)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	var due []hold
	for _, h := range s.holds {
		if !h.expires.After(now) {
			due = append(due, h)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].expires.Before(due[j].expires) })
	if len(due) > limit {
		due = due[:limit]
	}
	for _, h := range due {
		s.applyHoldLocked(h, -1)
		delete(s.holds, h.id)
	}
	return meter.ReleaseExpiredResult{Released: int64(len(due)), SettledLeases: s.settleDueLeasesLocked(now, limit)}, nil
}

// Refund returns spend from one ledger entry to the counters it debited,
// running onRefunded on the caller's context before anything is changed.
func (s *UsageStore) Refund(ctx context.Context, req meter.RefundRequest, onRefunded func(ctx context.Context, r meter.Refunded) error) (meter.RefundReceipt, error) {
	if err := req.Validate(); err != nil {
		return meter.RefundReceipt{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	i, ok := s.byCharge[req.ChargeID]
	if !ok {
		return meter.RefundReceipt{}, meter.ErrChargeNotFound
	}
	e := &s.ledger[i]
	receipt := meter.RefundReceipt{ChargeID: e.ID, TenantID: e.TenantID, UnitCode: e.UnitCode, RefundID: req.RefundID}
	if r, keyed, err := s.refundedLocked(req, receipt); keyed {
		return r, err
	}
	amount, err := refundAmount(*e, req)
	if err != nil {
		return meter.RefundReceipt{}, err
	}
	receipt.Amount = amount
	if amount > 0 {
		// the caller's side effect, before anything is changed: its error
		// leaves nothing to undo
		if onRefunded != nil {
			if err := onRefunded(ctx, meter.Refunded{Receipt: receipt}); err != nil {
				return meter.RefundReceipt{}, err
			}
		}
		s.refundLocked(e, amount)
	}
	if req.RefundID != uuid.Nil() {
		if e.refunds == nil {
			e.refunds = map[uuid.UUID]keyedRefund{}
		}
		e.refunds[req.RefundID] = keyedRefund{amount: req.Amount, remaining: req.Remaining, refunded: amount}
		s.byRefund[req.RefundID] = i
	}
	return receipt, nil
}

// refundedLocked answers a Refund whose RefundID is on record already:
// keyed reports that it is, with the first refund's receipt again when it
// was of the same charge for the same request, and ErrRefundConflict when
// not. receipt is the charge's, as this refund would return it. s.mu must
// be held.
func (s *UsageStore) refundedLocked(req meter.RefundRequest, receipt meter.RefundReceipt) (meter.RefundReceipt, bool, error) {
	if req.RefundID == uuid.Nil() {
		return meter.RefundReceipt{}, false, nil
	}
	i, ok := s.byRefund[req.RefundID]
	if !ok {
		return meter.RefundReceipt{}, false, nil
	}
	e := s.ledger[i]
	k := e.refunds[req.RefundID]
	if e.ID != req.ChargeID || k.amount != req.Amount || k.remaining != req.Remaining {
		return meter.RefundReceipt{}, true, fmt.Errorf("%w: %s", meter.ErrRefundConflict, req.RefundID)
	}
	receipt.Amount, receipt.Replayed = k.refunded, true
	return receipt, true, nil
}

// refundAmount is what req gives back of the charge e: all that is left of
// it, or the amount asked for, which may not exceed that.
func refundAmount(e ledgerEntry, req meter.RefundRequest) (limes.Nanos, error) {
	remaining := e.Amount - e.RefundedAmount
	if req.Remaining {
		return remaining, nil
	}
	if req.Amount > remaining {
		return 0, fmt.Errorf("%w: %v requested, %v of %v left",
			meter.ErrRefundExceedsCharge, req.Amount, remaining, e.Amount)
	}
	return req.Amount, nil
}

// refundLocked gives amount of the charge e back to every counter that
// spent it: the capability, its ancestors, its copies, and its tenant's
// budget while the charge's period is still the current one. s.mu must be
// held.
func (s *UsageStore) refundLocked(e *ledgerEntry, amount limes.Nanos) {
	if s.refundLeasedLocked(e, amount) {
		return
	}
	for _, id := range append([]uuid.UUID{e.CapabilityID}, e.Ancestors...) {
		if u, ok := s.usage[id]; ok && s.countedLocked(id, e) {
			u.SpentAmount = max0(u.SpentAmount - amount)
			s.putUsageLocked(id, e.TenantID, u)
		}
	}
	// A charge of a period since closed is history: the current period's
	// spend never counted it, so it has nothing to give back.
	if b, ok := s.budgets[e.TenantID]; ok && e.tenantPeriod == s.periods[e.TenantID] {
		b.SpentAmount = max0(b.SpentAmount - amount)
		b.UpdatedAt = s.nowFn()
		s.budgets[e.TenantID] = b
	}
	for _, id := range e.Copies {
		key := copyKeyOf(e.CapabilityID, id)
		if cc, ok := s.copies[key]; ok && cc.born < e.seq {
			cc.spent = max0(cc.spent - amount)
			s.putCopyLocked(key, cc, nil)
		}
	}
	e.RefundedAmount += amount
}

// GetUsage reads one capability's counters.
func (s *UsageStore) GetUsage(_ context.Context, capID uuid.UUID) (meter.Usage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.usage[capID]
	if !ok {
		return meter.Usage{}, meter.ErrUsageNotFound
	}
	return u, nil
}

// CopyUsage implements meter.CopyUsageReader.
func (s *UsageStore) CopyUsage(_ context.Context, req meter.CopyUsageRequest) (meter.CopyUsageResult, error) {
	if err := req.Validate(); err != nil {
		return meter.CopyUsageResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []meter.CopyUsage
	for _, id := range req.RevocationIDs {
		if c, ok := s.copies[copyKeyOf(req.CapabilityID, id)]; ok {
			out = append(out, meter.CopyUsage{
				RevocationID: slices.Clone(id), CapabilityID: req.CapabilityID,
				RequestCount: c.requests, SpentAmount: c.spent, ReservedAmount: c.reserved,
			})
		}
	}
	return meter.CopyUsageResult{Copies: out}, nil
}

// GetTenantBudget reads one tenant's aggregate and ceiling.
func (s *UsageStore) GetTenantBudget(_ context.Context, tenantID uuid.UUID) (meter.TenantBudget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.budgets[tenantID]
	if !ok {
		return meter.TenantBudget{}, meter.ErrTenantBudgetNotFound
	}
	return b, nil
}

// SetTenantBudget sets a tenant's ceiling under the request's version guard.
func (s *UsageStore) SetTenantBudget(_ context.Context, args meter.SetTenantBudgetRequest) (meter.TenantBudget, error) {
	if err := args.Validate(); err != nil {
		return meter.TenantBudget{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.notErasedLocked(args.TenantID); err != nil {
		return meter.TenantBudget{}, err
	}
	b, exists := s.budgets[args.TenantID]
	// SetTenantBudgetRequest.ExpectedVersion's contract, held as every store
	// must hold it, or tests pass against a memstore that permits writes a
	// real store refuses. A missing budget expects version 0; an existing one
	// expects its current version.
	if args.ExpectedVersion != b.ResourceVersion {
		return meter.TenantBudget{}, meter.ErrTenantBudgetVersionMismatch
	}
	// A ceiling that names no unit — the zero one — keeps the tenant's.
	unit := cmp.Or(args.Ceiling.UnitCode, b.Ceiling.UnitCode)
	// The unit is checked against the tenant as the reset leaves it, its
	// leases settled, before anything moves: a refused call mutates nothing.
	checked := b
	if args.ResetSpend {
		checked.ReservedAmount = max0(checked.ReservedAmount - s.leasedLocked(args.TenantID))
	}
	if err := checkBudgetUnit(checked, exists, args, unit); err != nil {
		return meter.TenantBudget{}, err
	}
	// A reset closes the period: what the tenant's leases spent is the
	// closing period's, so they are settled into it first.
	if args.ResetSpend {
		s.settleLeasesLocked(func(l lease) bool { return l.tenantID == args.TenantID })
		b = s.budgets[args.TenantID]
	}
	b = s.setBudgetLocked(b, args, unit)
	s.budgets[args.TenantID] = b
	return b, nil
}

// checkBudgetUnit refuses moving tenant budget b to unit while it counts
// anything in another. A reset closes the spend, never the holds still open
// in the old unit.
func checkBudgetUnit(b meter.TenantBudget, exists bool, args meter.SetTenantBudgetRequest, unit string) error {
	have := b.Ceiling.UnitCode
	if !exists || have == "" || unit == have {
		return nil
	}
	if b.ReservedAmount > 0 || (b.SpentAmount > 0 && !args.ResetSpend) {
		return fmt.Errorf("%w: tenant %s has %s counted in %s",
			limes.ErrUnitCodeMismatch, args.TenantID, b.SpentAmount+b.ReservedAmount, have)
	}
	return nil
}

// setBudgetLocked is b set as args asks, in unit, at a new version: a
// reset closes the spend and opens a period. s.mu must be held.
func (s *UsageStore) setBudgetLocked(b meter.TenantBudget, args meter.SetTenantBudgetRequest, unit string) meter.TenantBudget {
	b.TenantID = args.TenantID
	b.Ceiling = args.Ceiling
	b.Ceiling.UnitCode = unit
	b.PeriodEnd = args.PeriodEnd
	if args.ResetSpend {
		b.SpentAmount = 0
		b.PeriodStart = s.nowFn()
		s.periods[args.TenantID]++
	}
	if b.PeriodStart.IsZero() {
		b.PeriodStart = s.nowFn()
	}
	b.UpdatedAt = s.nowFn()
	b.ResourceVersion++
	return b
}

// ListTenantBudgets pages the tenants' aggregates, most at risk first.
func (s *UsageStore) ListTenantBudgets(_ context.Context, args meter.ListTenantBudgetsRequest) (limes.Page[meter.TenantBudget], error) {
	if err := args.Validate(); err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	after, err := budgetRowAfter(args.Cursor)
	if err != nil {
		return limes.Page[meter.TenantBudget]{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.budgetRowsLocked(args, after)
	sort.Slice(rows, func(i, j int) bool { return rows[i].before(rows[j]) })
	return budgetPage(rows, int(limes.PageLimit(args.Limit))), nil
}

// budgetRowAfter is the row a tenant budget cursor names, nil for none.
func budgetRowAfter(cursor string) (*budgetRow, error) {
	if cursor == "" {
		return nil, nil
	}
	c, err := decodeTenantBudgetCursor(cursor)
	if err != nil {
		return nil, err
	}
	return &budgetRow{class: c.class, spent: c.spent, max: c.max, tenant: c.tenantID}, nil
}

// budgetRowsLocked is every budget args lists, past after when it is set.
// s.mu must be held.
func (s *UsageStore) budgetRowsLocked(args meter.ListTenantBudgetsRequest, after *budgetRow) []budgetRow {
	rows := make([]budgetRow, 0, len(s.budgets))
	for _, b := range s.budgets {
		row := budgetRow{class: classOf(b.Ceiling), tenant: b.TenantID, budget: b}
		if row.class == classBounded {
			row.spent, row.max = b.SpentAmount, b.Ceiling.Max
		}
		if listed(args, row) && (after == nil || after.before(row)) {
			rows = append(rows, row)
		}
	}
	return rows
}

// budgetPage is the first limit of rows, sorted, and the cursor past the
// last when more follow.
func budgetPage(rows []budgetRow, limit int) limes.Page[meter.TenantBudget] {
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = tenantBudgetCursor{class: last.class, spent: last.spent, max: last.max, tenantID: last.tenant}.encode()
	}
	out := make([]meter.TenantBudget, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.budget)
	}
	return limes.Page[meter.TenantBudget]{Items: out, Next: next}
}

// budgetRow is a tenant budget in ListTenantBudgets' order.
//
// A bounded row ranks by spent / max, compared exactly as a fraction — the
// unclamped utilization — rather than as a float, which could tie two
// different spends or order them backwards.
type budgetRow struct {
	class ceilingClass
	// spent and max are the utilization's numerator and denominator; zero
	// outside classBounded.
	spent, max limes.Nanos
	tenant     uuid.UUID
	budget     meter.TenantBudget
}

// compareUtilization compares a's spent / max with b's exactly, by cross
// multiplication in big integers: -1, 0 or +1.
func compareUtilization(a, b budgetRow) int {
	left := new(big.Int).Mul(big.NewInt(int64(a.spent)), big.NewInt(int64(b.max)))
	right := new(big.Int).Mul(big.NewInt(int64(b.spent)), big.NewInt(int64(a.max)))
	return left.Cmp(right)
}

// listed reports whether args' filter keeps row. A ceiling of 0 is spent
// through, at every threshold; an unlimited one is at none.
func listed(args meter.ListTenantBudgetsRequest, row budgetRow) bool {
	switch args.Filter {
	case meter.TenantBudgetFilterUnspecified, meter.TenantBudgetFilterAll:
		return true
	case meter.TenantBudgetFilterUnlimited:
		return row.class == classUnlimited
	case meter.TenantBudgetFilterAtOrPast:
		switch row.class {
		case classZero:
			return true
		case classBounded:
			return atOrPast(row.spent, row.max, args.ThresholdBasisPoints)
		case classUnlimited:
			return false
		}
	}
	return false // Validate refused any other filter
}

// atOrPast reports whether spent is at least basisPoints of ceiling, exactly:
// spent × BasisPointsPerWhole ≥ basisPoints × ceiling in integers, where a
// float quotient would put 29 of 100 just under 29%. The products pass
// int64, hence big.Int.
func atOrPast(spent, ceiling limes.Nanos, basisPoints int) bool {
	used := new(big.Int).Mul(big.NewInt(int64(spent)), big.NewInt(meter.BasisPointsPerWhole))
	threshold := new(big.Int).Mul(big.NewInt(int64(ceiling)), big.NewInt(int64(basisPoints)))
	return used.Cmp(threshold) >= 0
}

// ceilingClass is where a tenant's kind of ceiling ranks in
// ListTenantBudgets: a ceiling of 0 allows nothing and leads, a bounded one
// ranks by its utilization, and an unlimited one has none and trails.
type ceilingClass int

const (
	classZero ceilingClass = iota
	classBounded
	classUnlimited
)

func classOf(c limes.BudgetCeiling) ceilingClass {
	switch {
	case c.Unlimited:
		return classUnlimited
	case c.Max == 0:
		return classZero
	}
	return classBounded
}

// before reports whether r comes before o: by class, then higher utilization
// first, then the lower tenant id.
func (r budgetRow) before(o budgetRow) bool {
	if r.class != o.class {
		return r.class < o.class
	}
	if r.class == classBounded {
		if c := compareUtilization(r, o); c != 0 {
			return c > 0
		}
	}
	return uuidLess(r.tenant, o.tenant)
}

// releaseHoldsLocked releases every hold of a capability gone reports as
// gone. s.mu must be held.
func (s *UsageStore) releaseHoldsLocked(gone func(capID uuid.UUID) bool) {
	for id, h := range s.holds {
		if gone(h.capID) {
			s.applyHoldLocked(h, -1)
			delete(s.holds, id)
		}
	}
}

// DeleteUsage drops the capability's counters, its copies' counters and its
// keyed bumps, first releasing its holds and settling the leases of it and of those
// below it: nothing could settle or release them once it is gone, and they
// would keep counting against its ancestors and its tenant.
func (s *UsageStore) DeleteUsage(_ context.Context, req meter.DeleteUsageRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	capID := req.CapabilityID
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseHoldsLocked(func(id uuid.UUID) bool { return id == capID })
	// The leases below it too: each holds against its chain, and one left
	// open would charge under a hold the restarted counters no longer keep.
	s.settleLeasesLocked(func(l lease) bool { return l.capID == capID || slices.Contains(l.ancestors, capID) })
	s.dropUsageLocked(capID)
	s.dropCopiesLocked(func(id uuid.UUID) bool { return id == capID })
	s.forgetAncestorLocked(func(id uuid.UUID) bool { return id == capID })
	// Its counters restart, and its keys with them.
	maps.DeleteFunc(s.bumps, func(k refKey, _ keyedBump) bool { return k.capID == capID })
	return nil
}

// forgetAncestorLocked drops every id gone reports from the ancestors of the
// holds that remain: a descendant's hold still names a dropped row's
// capability, and releasing or settling it later must not write that row
// back. s.mu must be held.
func (s *UsageStore) forgetAncestorLocked(gone func(uuid.UUID) bool) {
	for id, h := range s.holds {
		if slices.ContainsFunc(h.ancestors, gone) {
			h.ancestors = slices.DeleteFunc(slices.Clone(h.ancestors), gone)
			s.holds[id] = h
		}
	}
	for id, l := range s.leases {
		if slices.ContainsFunc(l.ancestors, gone) {
			l.ancestors = slices.DeleteFunc(slices.Clone(l.ancestors), gone)
			s.leases[id] = l
		}
	}
}

// EraseTenantUsage implements meter.TenantUsageEraser: it drops the
// tenant's holds, leases, counters, copies' counters, ledger entries, keyed
// bumps and aggregate, counts what it dropped, and marks the tenant erased on the
// Records store.
func (s *UsageStore) EraseTenantUsage(_ context.Context, req meter.EraseTenantUsageRequest) (meter.EraseTenantUsageResult, error) {
	if err := req.Validate(); err != nil {
		return meter.EraseTenantUsageResult{}, err
	}
	tenant := req.TenantID
	s.mu.Lock()
	defer s.mu.Unlock()
	var out meter.EraseTenantUsageResult
	mine := func(capID uuid.UUID) bool { return s.tenantOf[capID] == tenant }
	maps.DeleteFunc(s.holds, func(_ uuid.UUID, h hold) bool {
		if h.tenantID != tenant {
			return false
		}
		out.Holds++
		return true
	})
	maps.DeleteFunc(s.leases, func(_ uuid.UUID, l lease) bool { return l.tenantID == tenant })
	for k := range s.copies {
		if mine(k.capID) {
			out.Copies++
		}
	}
	s.dropCopiesLocked(mine)
	for id := range s.usage {
		if mine(id) {
			s.dropUsageLocked(id)
			out.Counters++
		}
	}
	before := len(s.ledger)
	kept := slices.DeleteFunc(s.ledger, func(e ledgerEntry) bool { return e.TenantID == tenant })
	out.Charges = int64(before - len(kept))
	s.rebuildLedgerLocked(kept)
	maps.DeleteFunc(s.bumps, func(_ refKey, b keyedBump) bool { return b.tenantID == tenant })
	delete(s.budgets, tenant)
	delete(s.periods, tenant)
	s.records.markErased(tenant)
	return out, nil
}

// notErasedLocked refuses a tenant EraseTenantUsage removed. s.mu must be
// held.
func (s *UsageStore) notErasedLocked(tenant uuid.UUID) error {
	return s.records.notErased(tenant)
}

// PurgeOrphans drops the counters of capabilities no longer on record, a
// batch at a time, releasing their holds and settling their leases first,
// then forgets the erased mark of each tenant with no record left.
func (s *UsageStore) PurgeOrphans(_ context.Context, req meter.PurgeOrphansRequest) (meter.PurgeOrphansResult, error) {
	if err := req.Validate(); err != nil {
		return meter.PurgeOrphansResult{}, err
	}
	limit := meter.HousekeepingLimit(req.Limit)
	s.mu.Lock()
	defer s.mu.Unlock()
	gone := func(id uuid.UUID) bool { return !s.records.exists(id) }
	// Every capability with a row or a hold that is no longer on record, in
	// a fixed order so batches are repeatable.
	orphans := map[uuid.UUID]bool{}
	for id := range s.usage {
		if gone(id) {
			orphans[id] = true
		}
	}
	for _, h := range s.holds {
		if gone(h.capID) {
			orphans[h.capID] = true
		}
	}
	for _, l := range s.leases {
		if gone(l.capID) {
			orphans[l.capID] = true
		}
	}
	ids := slices.SortedFunc(maps.Keys(orphans), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	batch := map[uuid.UUID]bool{}
	for _, id := range ids {
		batch[id] = true
	}
	// Holds first: releasing one writes its ancestors' rows, which a later
	// batch purges if they are orphans too.
	s.releaseHoldsLocked(func(id uuid.UUID) bool { return batch[id] })
	s.settleLeasesLocked(func(l lease) bool { return batch[l.capID] })
	for id := range batch {
		s.dropUsageLocked(id)
	}
	s.forgetAncestorLocked(func(id uuid.UUID) bool { return batch[id] })
	s.dropCopiesLocked(func(id uuid.UUID) bool { return batch[id] })
	// An erased tenant with no record left has no capability to meter.
	s.records.forgetErased()
	return meter.PurgeOrphansResult{Purged: int64(len(ids))}, nil
}

func max0(n limes.Nanos) limes.Nanos {
	if n < 0 {
		return 0
	}
	return n
}

// Compile-time proof that both contracts are satisfied by a consumer holding
// nothing but this module. If either assertion breaks, a third party cannot
// implement the contract either.
var (
	_ limes.TenantRecordEraser      = (*Store)(nil)
	_ limes.TenantChecker           = (*Store)(nil)
	_ limes.Store                   = (*Store)(nil)
	_ limes.RevocationLineageLookup = (*Store)(nil)
	_ limes.IssuanceStore           = (*Store)(nil)
	_ meter.UsageStore              = (*UsageStore)(nil)
	_ meter.TenantUsageEraser       = (*UsageStore)(nil)
)

var (
	_ meter.CopyUsageReader         = (*UsageStore)(nil)
	_ meter.TenantReservationLister = (*UsageStore)(nil)
)
