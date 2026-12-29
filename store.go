package limes

import (
	"context"
	"errors"
	"time"
	"uuid"
)

// IssuanceStore is what an Issuer needs of storage: to record what it mints,
// and to know whether a parent it delegates from has been revoked.
type IssuanceStore interface {
	// Insert records a capability at issuance. The persisted row holds
	// the full claim set so admin tooling can show a capability without
	// parsing the JWT, and so audit can correlate without
	// keeping every issued token.
	//
	// req.IssuedBy is the principal that ASKED for the capability, which
	// is not its Subject (the principal it authorises) and not its Issuer
	// (the service that minted it). A delegated capability is requested by
	// its parent's holder; a root one by an operator. It is issuance
	// metadata, not a claim, so it travels beside the Capability rather
	// than in it, which would change the token's frozen wire format.
	//
	// An id already on record returns ErrAlreadyExists and changes nothing.
	// It refuses what InsertRequest.Validate refuses, a parent not on
	// record as ErrInvalidRequest, a child expiring after its parent or in
	// another tenant as ErrDelegationTooWide, a child whose budget names
	// another unit than its parent's as ErrUnitCodeMismatch — metering a
	// child spends from every ancestor, so a lineage counts in one unit —
	// and a child that would have more than MaxDelegationDepth ancestors
	// still on record — counted as IsRevoked counts them — as
	// ErrDelegationTooDeep: Purge and the IsRevoked walk rely on a lineage
	// that is whole, no deeper than the walk reaches, expires from the
	// leaves up and stays in one tenant, so a store that scopes rows by
	// tenant sees all of it. A refused record is not written. A store that
	// knows tenants returns ErrUnknownTenant or ErrTenantDeleted for a
	// tenant it cannot mint for. A store beside a meter.TenantUsageEraser
	// refuses a tenant whose usage it erased as ErrTenantErased, until
	// PurgeOrphans forgets the mark. The Issuer answers ErrDelegationTooDeep
	// and ErrTenantErased as ErrDelegationDepthExceeded and ErrTenantGone:
	// no presented capability was revoked.
	Insert(ctx context.Context, req InsertRequest) error

	// IsRevoked reports whether the capability, or any ancestor of it
	// that is still on record, is in the revocation list. Answering for
	// the chain is what makes revoking an orchestrator stop the workers it
	// spawned. Verifiers gate every request on it, so implementations
	// should make the walk a single round trip (a recursive query),
	// bounded at MaxDelegationDepth ancestors: a capability with more
	// still on record returns ErrDelegationTooDeep, never false. An id not
	// on record is not revoked.
	IsRevoked(ctx context.Context, id uuid.UUID) (bool, error)
}

// RecordReader reads one capability's record. Store implements it; a caller
// that only reads records — StoredMeterSubject — asks for no more.
type RecordReader interface {
	// GetRecord reads back everything Insert and Revoke wrote about a
	// capability: the capability, who issued it, and its own revocation
	// entry if it has one. ErrNotFound when there is no record. For audit
	// and admin reads, and for a reporter that needs a capability's
	// ceilings; Verifier never calls it.
	GetRecord(ctx context.Context, id uuid.UUID) (Record, error)
}

// TenantChecker is an IssuanceStore that says, without recording anything,
// whether a tenant may be minted for. Insert asks that of every new record;
// an Issuer signing one already on record again — Reissue, and a repeat
// naming an ID — inserts nothing, and asks it here. It is optional: over a
// store without it, those sign for a tenant Insert would refuse, for as long
// as the capability is live. storetest checks a Store that implements it.
type TenantChecker interface {
	// CheckTenant returns what Insert would for a record of tenant:
	// ErrUnknownTenant or ErrTenantDeleted from a store that knows its
	// tenants, ErrTenantErased for one whose usage was erased, and nil for
	// one it mints for. It writes nothing.
	CheckTenant(ctx context.Context, tenant uuid.UUID) error
}

// MaxDelegationDepth is the most ancestors a capability may have: how far
// IsRevoked walks, and how deep Delegate mints.
const MaxDelegationDepth = 64

// InsertRequest is a capability to record, and who asked for it.
type InsertRequest struct {
	Capability Capability
	IssuedBy   Principal
	// Session is the identity provider's session the capability was issued
	// under, such as an OIDC sid: issuance metadata, beside IssuedBy, never
	// a claim, which BulkRevoker revokes by. Empty for none. A child has
	// none of its own: the store records its parent's.
	Session string
	// SubjectIssuer is the issuer of the token the subject was authenticated
	// by (IssueRequest.SubjectIssuer): issuance metadata, as Session is,
	// which BulkRevoker revokes by. Empty for none. A child has none of its
	// own: the store records its parent's.
	SubjectIssuer string
}

// Validate refuses, as ErrInvalidRequest, a capability with no id — nothing
// could read it back, and the zero id is what a root's ParentID holds — one
// with no expiry: no verifier accepts it, Purge never removes it, and a
// child under it would outlive nothing — and a child naming a Session or a
// SubjectIssuer, which takes its parent's. Every text it carries, the
// capability's included, is valid UTF-8 without NUL (docs/compatibility.md):
// what a store cannot keep as it is is refused, not kept altered.
func (r InsertRequest) Validate() error {
	switch {
	case r.Capability.ID == uuid.Nil():
		return refuseRequest("insert: the capability has no id")
	case r.Capability.ExpiresAt.IsZero():
		return refuseRequestf("insert: the capability never expires", "insert: capability %s never expires", r.Capability.ID)
	case r.Capability.ParentID != uuid.Nil() && r.Session != "":
		return refuseRequestf("insert: a child names a session; it takes its parent's", "insert: child %s names a session; it takes its parent's", r.Capability.ID)
	case r.Capability.ParentID != uuid.Nil() && r.SubjectIssuer != "":
		return refuseRequestf("insert: a child names a subject issuer; it takes its parent's", "insert: child %s names a subject issuer; it takes its parent's", r.Capability.ID)
	}
	texts := append(r.Capability.texts(), r.IssuedBy.texts()...)
	return checkText("insert", append(texts, r.Session, r.SubjectIssuer)...)
}

// RevocationStore revokes one capability. Store implements it; a Revoker,
// which an admin plane revokes through, asks for no more.
type RevocationStore interface {
	// Revoke adds an entry to the revocation list, and says whether the
	// capability had one already. Idempotent: a duplicate revoke writes
	// nothing for the capability, keeps the first entry, and reports it
	// with RevokeResult.AlreadyRevoked. An id not on record — or not
	// visible to the caller — returns ErrNotFound and writes nothing, so a
	// caller is never told "revoked" about a capability nothing stopped.
	// It refuses what RevokeRequest.Validate refuses.
	//
	// Every descendant stops verifying either way, because IsRevoked
	// walks the chain. CascadeChildren=true additionally writes a
	// revocation entry for each descendant, so the audit trail names
	// every capability that was stopped, not only the one an operator
	// picked. A repeated cascading revoke writes the entries a descendant
	// lacks, whatever the capability's own entry says. A capability already
	// stopped through an ancestor, or expired, still gets its entry: the
	// audit names who revoked it and why, and the entry stands if the
	// ancestor's goes with a purge. RevokeResult.PriorDisposition says it
	// stopped nothing new. A store may keep work per descendant beside the
	// entry — pgstore marks each one revoked, holding its row until the
	// revoke commits — so a revoke's cost can grow with the subtree below
	// the capability, flag or not.
	Revoke(ctx context.Context, req RevokeRequest) (RevokeResult, error)
}

// Store persists capability records and revocation entries. Consumers supply
// the implementation: memstore ships an in-memory one, and the module
// github.com/oleg-tkachuk/limes/pgstore one over PostgreSQL.
//
// Records are append-mostly: capabilities aren't mutated after issuance
// except via Revoke. Revocations are checked by the verifier on every
// request; put a RevocationCache in front to keep the per-call
// cost flat.
type Store interface {
	IssuanceStore
	RecordReader
	RevocationStore

	// Purge removes the capabilities expired for longer than the request's
	// retention (PurgeRequest.Retention) — their records, their revocation
	// entries and those of their Biscuit copies — at most req.Limit of
	// them, and reports how many records it removed. A housekeeping worker
	// calls it until a batch comes back short of the limit. The retention
	// is how long an expired capability stays on record for audit, and
	// never less than MinPurgeRetention: a verifier still accepts a token
	// for up to its Leeway past expiry, and a revocation purged before
	// that would let a revoked token through again.
	//
	// Purge never removes a capability while a child of it stays on record:
	// a child expires no later than its parent (Insert refuses one that
	// would not), and among records expiring together Purge takes the
	// deepest first. The IsRevoked walk and the meter.Meter's lineage, which
	// stop at the first ancestor no longer on record, therefore miss no
	// revocation and no ceiling. Once records go,
	// meter.UsageHousekeeping.PurgeOrphans releases what the meter still
	// holds for them.
	Purge(ctx context.Context, req PurgeRequest) (PurgeResult, error)

	// ListByPrincipal lists the capabilities issued to one principal, in
	// ascending id order, a page at a time: at most Limit of them, and the
	// cursor of the next page, empty on the last. The cursor is the store's
	// own and opaque.
	ListByPrincipal(ctx context.Context, req ListByPrincipalRequest) (Page[Capability], error)
}

// ErrNotFound is the family of every not-found error: Store.GetRecord
// returns it, and the meter's not-found sentinels (meter.ErrUsageNotFound and
// the others) match it under errors.Is. It lives in the core package so that
// any store can satisfy the Store contract using only what this package
// publishes.
//
// The verifier never returns it: an id not on record is refused as
// ErrUnrecorded, or taken as not revoked under VerifierConfig.AllowUnrecorded.
var ErrNotFound = errors.New("limes: not found")

// Record is a capability as the Store holds it.
type Record struct {
	Capability Capability
	// IssuedBy is the principal Insert was given.
	IssuedBy Principal
	// Session is the identity provider's session on record: the one Insert
	// was given, or for a child its parent's. Empty for none, and for a
	// store that records none.
	Session string
	// SubjectIssuer is the subject token's issuer on record, as Session is:
	// the one Insert was given, or for a child its parent's. Empty for none,
	// and for a store that records none.
	SubjectIssuer string
	// Revocation is the capability's own revocation entry; nil when it has
	// none. A capability stopped only through an ancestor has none — ask
	// IsRevoked whether it verifies.
	Revocation *Revocation
}

// Revocation is one entry of the revocation list, as Revoke wrote it.
type Revocation struct {
	RevokedAt time.Time
	Note      string
	Actor     string
	// Cascaded reports that the entry was written by a cascading revoke —
	// of this capability or of an ancestor.
	Cascaded bool
	_        noCompare
}

// ErrConflict is the family of a request that is well formed but disagrees
// with what is already on record: an id taken, a name already given to
// another cost, a version someone else moved. Nothing was done; the caller
// reads again and decides. It matches no ErrInvalidRequest — the request
// would have succeeded against other state — and a caller maps the whole
// family to its "conflict" (HTTP 409) without listing it.
var ErrConflict = errors.New("limes: conflict")

// ErrAlreadyExists is Store.Insert given an id already on record. It
// matches ErrConflict.
var ErrAlreadyExists error = &familyError{"limes: already exists", ErrConflict}

// Page sizes of a list: Limit 0 means DefaultListLimit, anything above
// MaxListLimit is clamped to it, and a negative Limit is the request's
// error (Validate).
const (
	DefaultListLimit = 50
	MaxListLimit     = 500
)

// PageLimit is the page size a store serves for a requested limit.
func PageLimit(requested int) int {
	switch {
	case requested <= 0: // a negative limit was refused by Validate
		return DefaultListLimit
	case requested > MaxListLimit:
		return MaxListLimit
	default:
		return requested
	}
}

// RevokeRequest is the input shape for Store.Revoke.
type RevokeRequest struct {
	CapabilityID uuid.UUID
	// Note is an operator-supplied label ("compromise", "rotation",
	// "policy-change"). Stored on the revocation row for audit.
	Note string
	// Actor identifies who triggered the revocation (a user UUID or
	// an automation principal). Stored on the row.
	Actor string
	// CascadeChildren records a revocation entry for every descendant as
	// well. Descendants stop verifying regardless; see Store.Revoke.
	CascadeChildren bool
	_               noCompare
}

// RevokeResult is what Store.Revoke did to the capability it names.
type RevokeResult struct {
	// AlreadyRevoked reports that the capability had a revocation entry of
	// its own before the call, so the call wrote none for it. A capability
	// stopped only through an ancestor has none: its first revoke writes
	// one.
	AlreadyRevoked bool
	// Revocation is the capability's entry as it stands after the call:
	// the one the call wrote, or the earlier one it kept, as GetRecord
	// reads it back — at the store's precision.
	Revocation Revocation
	// PriorDisposition is the capability's disposition just before the
	// call, by the rules and the clock RecordCensus and RecordListingReader
	// use: revoked — by its own entry or through an ancestor — then
	// expired, then active. Only a revoke of an active capability stopped
	// something new. AlreadyRevoked implies RecordDispositionRevoked. Unspecified when the
	// store could not tell — a chain past MaxDelegationDepth — though it
	// wrote the entry all the same.
	PriorDisposition RecordDisposition
}

// Validate refuses, as ErrInvalidRequest, a request naming no capability —
// nothing could be revoked under the zero id, and answering ErrNotFound
// would hide the caller's bug — and a Note or Actor that is not valid UTF-8
// or holds a NUL.
func (r RevokeRequest) Validate() error {
	if r.CapabilityID == uuid.Nil() {
		return refuseRequest("revoke: capability id required")
	}
	return checkText("revoke", r.Note, r.Actor)
}

// DefaultHousekeepingLimit is how many rows one housekeeping batch —
// Store.Purge, meter.UsageHousekeeping.ReleaseExpired or PurgeOrphans,
// meter.LedgerHousekeeping.PurgeCharges — handles when the request names no
// limit.
const DefaultHousekeepingLimit = 1_000

// PurgeClockSkew is how far the clock of the store that purges may run ahead
// of a verifier's: the store measures expiry by its own clock, the verifier
// by its own, and a revocation must outlive the token on both.
const PurgeClockSkew = time.Minute

// MinPurgeRetention is the shortest retention Purge takes: no verifier
// accepts a token longer than MaxLeeway past its expiry, by a clock no more
// than PurgeClockSkew behind the store's, so a capability expired for longer
// can lose its revocation entry unseen.
const MinPurgeRetention = MaxLeeway + PurgeClockSkew

// PurgeRequest is one batch of Store.Purge.
type PurgeRequest struct {
	// ExpiredFor is how long a capability must have been expired to go.
	// Zero: MinPurgeRetention; anything shorter, negative included, is
	// refused.
	ExpiredFor time.Duration
	// Limit bounds the records removed. Zero: DefaultHousekeepingLimit;
	// negative is refused.
	Limit int
	_     noCompare
}

// Validate refuses, as ErrInvalidRequest, a retention shorter than
// MinPurgeRetention, other than zero, and a negative limit.
func (r PurgeRequest) Validate() error {
	switch {
	case r.ExpiredFor != 0 && r.ExpiredFor < MinPurgeRetention:
		return refuseRequestf("purge: the retention is shorter than the least one", "purge: retention %s is shorter than %s", r.ExpiredFor, MinPurgeRetention)
	case r.Limit < 0:
		return refuseRequestf("purge: limit is negative", "purge: limit %d is negative", r.Limit)
	}
	return nil
}

// Retention is how long a capability must have been expired to go: ExpiredFor,
// or MinPurgeRetention when it is zero.
func (r PurgeRequest) Retention() time.Duration {
	if r.ExpiredFor == 0 {
		return MinPurgeRetention
	}
	return r.ExpiredFor
}

// PurgeResult is what one Purge removed.
type PurgeResult struct {
	// Purged is the number of capability records removed.
	Purged int64
	_      noCompare
}

// ListByPrincipalRequest is the input shape for Store.ListByPrincipal.
type ListByPrincipalRequest struct {
	// TenantID, PrincipalType and Subject name the principal; all three are
	// required (Validate).
	TenantID      uuid.UUID
	PrincipalType PrincipalType
	Subject       string
	// IncludeExpired and IncludeRevoked also list capabilities that have
	// expired — at their ExpiresAt, by the store's clock — or that are
	// revoked themselves (not through an ancestor).
	IncludeExpired bool
	IncludeRevoked bool
	// Cursor is the one the previous page returned; empty for the first.
	Cursor string
	// Limit is the page size; see PageLimit. Negative is refused.
	Limit int
	_     noCompare
}

// Validate reports whether the request names a principal, refusing as well
// a negative limit and a subject that is not valid UTF-8 or holds a NUL.
// Every error matches ErrInvalidRequest.
func (r ListByPrincipalRequest) Validate() error {
	switch {
	case r.TenantID == uuid.Nil():
		return refuseRequest("list: tenant id required")
	case r.PrincipalType.Validate() != nil:
		return refuseRequestf("list: the principal type is not a principal kind", "list: principal type %q is not a principal kind", r.PrincipalType)
	case r.Subject == "":
		return refuseRequest("list: subject required")
	case r.Limit < 0:
		return refuseRequestf("list: limit is negative", "list: limit %d is negative", r.Limit)
	}
	return checkText("list", r.Subject)
}
