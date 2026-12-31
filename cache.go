package limes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
	"github.com/oleg-tkachuk/limes/internal/ttlcache"
)

// RevocationLookup is the seam the cache wraps. A persistent store
// implements it; tests substitute a stub. Like Store.IsRevoked, it answers
// for the capability's whole delegation chain.
type RevocationLookup interface {
	// IsRevoked reports whether id, or any ancestor of it, is revoked. An
	// error is no answer: the verifier refuses rather than assume not.
	IsRevoked(ctx context.Context, id uuid.UUID) (bool, error)
}

// RevocationLineageLookup is a RevocationLookup that also names the
// ancestors an answer covers. A RevocationCache is one, and over one keeps
// them beside each "not revoked" answer, so ClearRevoked drops only the
// answers a revocation outdates rather than every one. memstore's Store and
// pgstore's are each one.
type RevocationLineageLookup interface {
	RevocationLookup
	// RevocationLineage answers as IsRevoked does, and names the ancestors
	// of id still on record that the answer read: every one, when id is
	// not revoked. An id not on record is ErrNotFound: the cache answers
	// it not revoked, as IsRevoked does — or, to a verifier without
	// VerifierConfig.AllowUnrecorded, not on record — and keeps that answer
	// for TTL apart from the others. One that answers such an id not
	// revoked instead is cached as any other, and defeats the record check
	// without a word: NewVerifier cannot tell it from one that keeps this
	// contract, which storetest checks.
	RevocationLineage(ctx context.Context, id uuid.UUID) (RevocationAnswer, error)
}

// RevocationAnswer is RevocationLineageLookup's answer about a capability.
type RevocationAnswer struct {
	// Revoked is IsRevoked's answer: the capability, or an ancestor still
	// on record, is revoked.
	Revoked bool
	// Ancestors are the ancestors still on record the answer read, nearest
	// first: every one, when the capability is not revoked. A revoked
	// answer needs none, as no revocation is undone.
	Ancestors []uuid.UUID
	_         noCompare
}

// Below reports whether the answer names ancestor among the capability's
// ancestors still on record. A revoked answer names none, so it is false
// there, as it is for an ancestor no longer on record.
func (a RevocationAnswer) Below(ancestor uuid.UUID) bool {
	return slices.Contains(a.Ancestors, ancestor)
}

// ErrNoRevocationLineage is NewRevocationCache refusing, under
// RevocationCacheConfig.RequireLineage, a Capabilities upstream that is no
// RevocationLineageLookup, and RevocationCache.RevocationLineage answering
// over such an upstream: a verifier that requires a record, given a lookup
// of yours that wraps such a cache, fails the verification with it.
var ErrNoRevocationLineage = errors.New("limes: the revocation upstream names no lineage")

// DefaultRevocationCacheTTL bounds how long a cached answer is served. A
// revocation therefore takes effect within this window on every verifier
// that did not perform it and hears no signal of it. It suits the requests
// of one exchange; a token verified less often — once per step of an agent
// — wants a longer bound while a revocation signal vouches for the cache:
// RevocationCacheConfig.SyncedTTL.
const DefaultRevocationCacheTTL = 2 * time.Second

// MaxRevocationCacheSyncedTTL bounds RevocationCacheConfig.SyncedTTL. A
// signal that listens and still carries nothing — a notification its
// source never sends — leaves a revocation unseen for as long as the bound
// in force, so even a synced cache asks again within a day.
const MaxRevocationCacheSyncedTTL = 24 * time.Hour

// MaxRevocationCacheStale bounds RevocationCacheConfig.MaxStale. A stale
// answer leaves a revocation unseen while the upstream is down, so an
// outage longer than this is one the cache fails closed through.
const MaxRevocationCacheStale = time.Hour

// Kinds of answer a stale-answer warning names (RevocationCacheConfig.Logger).
const (
	staleKindCapability = "capability"
	staleKindBiscuit    = "biscuit"
)

// DefaultRevocationCacheEntries bounds the cache. Past it, the oldest entry
// makes room for the new one: a flood of distinct ids costs extra lookups and
// never unbounded memory. It does evict other callers' answers of the same
// kind, each costing one lookup more; the other kinds' are kept
// (RevocationCacheConfig.MaxEntries).
const DefaultRevocationCacheEntries = 100_000

// RevocationCache is a small in-memory cache for revocation answers: of a
// capability, IsRevoked, and of a Biscuit copy, IsBiscuitRevoked. One cache
// serves both, so one Clear, wired to a revocation notification, reaches
// every answer a verifier holds.
//
// A cached answer about a capability is also an answer about its ancestors,
// so revoking a parent reaches a child's cached "live" entry only when that
// entry expires — within the TTL, like any other revocation seen from
// another process — or when Clear drops it. ClearRevoked drops only the
// answers a revocation of some ids outdates, when the capabilities' upstream
// is a RevocationLineageLookup and the cache knows each answer's ancestors;
// over any other upstream it is Clear.
//
// Concurrent misses for the same question share one upstream call.
type RevocationCache struct {
	capabilities RevocationLookup
	// lineage is capabilities as a RevocationLineageLookup; nil when it is
	// not one.
	lineage RevocationLineageLookup
	// biscuits is nil for a cache that answers no Biscuit question.
	biscuits BiscuitRevocationLookup
	caps     *ttlcache.Cache[uuid.UUID]
	copies   *ttlcache.Cache[string]
	// unrecorded holds, as live answers, the ids the lineage upstream has
	// no record of, for TTL whatever bound caps serves: a revocation
	// signal says nothing of a record appearing, so SyncedTTL would keep a
	// record a replica or a restore brings back unseen for as long. Never
	// served stale: not found is an answer, not a failure.
	unrecorded *ttlcache.Cache[uuid.UUID]
	clears     atomic.Uint64
	// syncedTTL is how long an answer is served while a revocation signal
	// vouches for the cache (synced); caps and copies hold the TTL.
	syncedTTL time.Duration
	// lookupTimeout bounds each upstream lookup; 0 for none.
	lookupTimeout time.Duration
	// signalSet is the RevocationSignals open, and listening how many of
	// them listen, under syncMu, which orders the changes of ext. since is
	// when the latest of them began to listen: only an answer read since
	// may be served for syncedTTL.
	syncMu    sync.Mutex
	signalSet map[*RevocationSignal]struct{}
	listening int
	since     time.Time
	// ext is the Extension caps and copies are under, nil while the
	// signals do not vouch for the cache.
	ext atomic.Pointer[ttlcache.Extension]
	// syncs counts the signals' Listening, syncsLost their NotListening,
	// and lastSyncLoss is the time of the last: nil, none yet.
	syncs, syncsLost atomic.Uint64
	lastSyncLoss     atomic.Pointer[time.Time]
	// signals counts the signals' Revoked and RevokedAll, and signalsWhole
	// the RevokedAll.
	signals, signalsWhole atomic.Uint64
	// narrowClears counts the calls to ClearRevoked that did not Clear, and
	// clearsWithoutLineage those that did.
	narrowClears, clearsWithoutLineage atomic.Uint64
}

// RevocationCacheConfig configures a RevocationCache.
type RevocationCacheConfig struct {
	// Capabilities answers IsRevoked for what the cache does not hold.
	// Required. When it is a RevocationLineageLookup the cache asks
	// RevocationLineage in place of IsRevoked, and ClearRevoked drops only
	// what a revocation outdates. A decorator of a store keeps that only by
	// having the method itself: a struct embedding limes.Store has no
	// RevocationLineage to promote, so it forwards one —
	//
	//	func (c counting) RevocationLineage(ctx context.Context, id uuid.UUID) (limes.RevocationAnswer, error) {
	//		return c.lineage.RevocationLineage(ctx, id)
	//	}
	//
	// — and counts there what it counts in IsRevoked.
	Capabilities RevocationLookup
	// RequireLineage refuses a Capabilities that is no
	// RevocationLineageLookup, with ErrNoRevocationLineage, where the cache
	// would otherwise clear whole on every ClearRevoked.
	RequireLineage bool
	// Biscuits answers IsBiscuitRevoked for what the cache does not hold.
	// Optional: without it the cache refuses every Biscuit question, and
	// NewVerifier refuses it as BiscuitConfig.Revocations. A store that
	// implements both, as pgstore's does, is passed as both. A nil pointer
	// held here is refused.
	Biscuits BiscuitRevocationLookup
	// TTL is how long an answer is served. Zero: DefaultRevocationCacheTTL.
	// It bounds how long a revocation may go unseen where no revocation
	// signal reaches the cache.
	TTL time.Duration
	// SyncedTTL is how long an answer is served while revocation signals
	// vouch for the cache: while at least one RevocationSignal is open and
	// every open one listens, as pgstore.RevocationWatcher's does while
	// its connection listens. A revocation then reaches the cache at once,
	// so the TTL can be long. It covers only the answers read since the
	// last signal began to listen; TTL bounds every other, and every
	// answer while the signals do not vouch, those cached under SyncedTTL
	// among them. Zero: TTL; shorter than TTL, or longer than
	// MaxRevocationCacheSyncedTTL, is refused.
	SyncedTTL time.Duration
	// MaxEntries bounds each kind of answer on its own — about a
	// capability, about one not on record, about a Biscuit — so a flood of
	// one never evicts another. Zero: DefaultRevocationCacheEntries. A Biscuit
	// answer is one entry per revocation id, keyed by the id, a block
	// signature, and one per set of ids asked about together, keyed by a
	// SHA-256 digest of the set, whatever its size. Over a
	// RevocationLineageLookup a capability's "not revoked" answer keeps its ancestors' ids beside it,
	// up to MaxDelegationDepth of them, and again in an index ClearRevoked
	// reads them by: about 32 bytes per generation, so a full cache of
	// chains 64 deep holds some 200 MB of them at the default bound, against
	// 64 to 160 bytes for chains two to five deep. Each kind is spread over
	// shards with a lock each, and past the bound a shard drops its oldest
	// answer: the oldest of all only in a cache small enough to be one
	// shard.
	MaxEntries int
	// MaxStale is how long past the TTL in force an answer stands in for
	// an upstream that fails: the question is answered as it was then, in
	// place of the failure, counted (RevocationCacheCounts.Stale) and
	// logged. Zero: never, the cache failing closed — every failure
	// returned, as a verifier refuses on it. A revocation the upstream
	// holds goes unseen for as long, so it trades revocation latency for
	// availability through a short outage of the store. ErrNotFound and
	// ErrInvalidRequest, answers, are never covered, nor a caller whose
	// context ended; nor, while a revoked answer dropped to make room
	// (MaxEntries) would still be kept, a live answer about a delegated
	// capability or about a Biscuit's revocation ids asked together. A
	// Biscuit is covered when its revocation ids are asked about together
	// as before. Negative, or longer than MaxRevocationCacheStale, is
	// refused.
	MaxStale time.Duration
	// LookupTimeout bounds each lookup the cache asks an upstream. One past
	// it is ended through its context and is the upstream's failure,
	// ErrStoreTimeout: every caller waiting on it is answered at once, by a
	// stale answer under MaxStale, rather than each asking again for as long
	// as its own request lasts. Set it well below a request's deadline, or a
	// store that hangs, rather than fails, is never covered by MaxStale.
	// Zero: no bound but the caller's context. Negative is refused.
	LookupTimeout time.Duration
	// Logger logs every stale answer served, at WARN. Nil: slog.Default().
	Logger *slog.Logger
	// Now is the clock. Nil: time.Now.
	Now func() time.Time
}

// NewRevocationCache wires a cache over cfg's upstreams. It refuses, as
// ErrInvalidConfig, a nil Capabilities, a Biscuits holding a nil value, a
// negative TTL, MaxEntries or LookupTimeout, and a SyncedTTL or MaxStale out of its range;
// under RequireLineage, a Capabilities that is no RevocationLineageLookup is
// ErrNoRevocationLineage. A deployment that wants no cache passes its store
// to the verifier directly.
func NewRevocationCache(cfg RevocationCacheConfig) (*RevocationCache, error) {
	if isNilValue(cfg.Capabilities) {
		return nil, invalidConfig("limes: RevocationCacheConfig.Capabilities required")
	}
	// An interface holding a nil pointer is not nil: unchecked, it would read
	// as an upstream here and panic at the first Biscuit presented.
	if cfg.Biscuits != nil && isNilValue(cfg.Biscuits) {
		return nil, invalidConfig("limes: RevocationCacheConfig.Biscuits holds a nil value")
	}
	c, err := newCacheConfig(cfg.TTL, cfg.MaxEntries, cfg.Now)
	if err != nil {
		return nil, err
	}
	synced, err := syncedTTL(cfg.SyncedTTL, c.TTL)
	if err != nil {
		return nil, err
	}
	lineage, _ := cfg.Capabilities.(RevocationLineageLookup)
	if cfg.RequireLineage && lineage == nil {
		return nil, fmt.Errorf("%w: %T", ErrNoRevocationLineage, cfg.Capabilities)
	}
	if err := setMaxStale(&c, cfg.MaxStale); err != nil {
		return nil, err
	}
	if cfg.LookupTimeout < 0 {
		return nil, invalidConfig("limes: cache LookupTimeout %s is negative", cfg.LookupTimeout)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &RevocationCache{
		capabilities: cfg.Capabilities,
		lineage:      lineage,
		biscuits:     cfg.Biscuits,
		caps:         ttlcache.New[uuid.UUID](withStaleLog(c, logger, staleKindCapability)),
		copies:       ttlcache.New[string](withStaleLog(c, logger, staleKindBiscuit)),
		unrecorded:   ttlcache.New[uuid.UUID](ttlcache.Config{TTL: c.TTL, MaxEntries: c.MaxEntries, Now: c.Now}),
		syncedTTL:    synced,
		signalSet:    make(map[*RevocationSignal]struct{}),

		lookupTimeout: cfg.LookupTimeout,
	}, nil
}

// boundLookup is ctx for one upstream lookup, ended LookupTimeout from now,
// and end, which releases it and returns the lookup's error. An error of a
// lookup the bound ended, the caller's own context still live, is
// ErrStoreTimeout, its cause kept as text only: wrapped, the context's error
// would read as the caller's own, and each waiter would ask again. An
// answer that comes late (isUpstreamAnswer) is still the upstream's.
func (c *RevocationCache) boundLookup(ctx context.Context) (bounded context.Context, end func(error) error) {
	if c.lookupTimeout == 0 {
		return ctx, func(err error) error { return err }
	}
	bounded, cancel := context.WithTimeout(ctx, c.lookupTimeout)
	return bounded, func(err error) error {
		defer cancel()
		if err == nil || isUpstreamAnswer(err) || ctx.Err() != nil || bounded.Err() == nil {
			return err
		}
		return errs.Errorf("%w: revocation lookup past %s: %v", ErrStoreTimeout, c.lookupTimeout, err)
	}
}

// syncedTTL is how long a synced cache holds an answer: synced, refused
// below ttl or above MaxRevocationCacheSyncedTTL, or ttl when unset.
func syncedTTL(synced, ttl time.Duration) (time.Duration, error) {
	switch {
	case synced == 0:
		return ttl, nil
	case synced < ttl:
		return 0, invalidConfig("limes: cache SyncedTTL %s is shorter than its TTL %s", synced, ttl)
	case synced > MaxRevocationCacheSyncedTTL:
		return 0, invalidConfig("limes: cache SyncedTTL %s is longer than %s", synced, MaxRevocationCacheSyncedTTL)
	}
	return synced, nil
}

// setMaxStale sets c to serve a stale answer up to maxStale past its TTL
// over an upstream's failure, an ErrNotFound or ErrInvalidRequest being
// the upstream's answer rather than one; it refuses a negative maxStale
// or one past MaxRevocationCacheStale.
func setMaxStale(c *ttlcache.Config, maxStale time.Duration) error {
	switch {
	case maxStale < 0:
		return invalidConfig("limes: cache MaxStale %s is negative", maxStale)
	case maxStale > MaxRevocationCacheStale:
		return invalidConfig("limes: cache MaxStale %s is longer than %s", maxStale, MaxRevocationCacheStale)
	}
	c.MaxStale = maxStale
	c.Answers = isUpstreamAnswer
	return nil
}

// isUpstreamAnswer reports whether err is what an upstream answered about
// the question rather than its failure to answer, so no stale answer stands
// in for it.
func isUpstreamAnswer(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRequest)
}

// withStaleLog is c logging every stale answer it serves, of kind, to
// logger.
func withStaleLog(c ttlcache.Config, logger *slog.Logger, kind string) ttlcache.Config {
	now := c.Now
	c.OnStale = func(at time.Time, cause error) {
		logger.Warn("limes: revocation upstream failed; serving a stale cached answer",
			slog.String(logKeyKind, kind), slog.Duration(logKeyAge, now().Sub(at)), logsafe.Error(logKeyError, cause))
	}
	return c
}

// isNilValue reports whether v is nil, or an interface holding a nil
// pointer, map, slice, function or channel — a typed nil, which compares
// unequal to nil and panics at its first call.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return r.IsNil()
	default:
		return false
	}
}

// newCacheConfig resolves a configuration's zero values to the defaults and
// refuses the negative ones.
func newCacheConfig(ttl time.Duration, maxEntries int, now func() time.Time) (ttlcache.Config, error) {
	if ttl < 0 {
		return ttlcache.Config{}, invalidConfig("limes: cache TTL %s is negative", ttl)
	}
	if maxEntries < 0 {
		return ttlcache.Config{}, invalidConfig("limes: cache bound %d is negative", maxEntries)
	}
	if ttl == 0 {
		ttl = DefaultRevocationCacheTTL
	}
	if maxEntries == 0 {
		maxEntries = DefaultRevocationCacheEntries
	}
	if now == nil {
		now = time.Now
	}
	return ttlcache.Config{TTL: ttl, MaxEntries: maxEntries, Now: now}, nil
}

// IsRevoked serves a fresh cached answer, or asks upstream once on behalf of
// every concurrent caller asking about the same id. An upstream error is
// returned to all of them and is never cached, unless MaxStale serves a
// stale answer in its place. Over a RevocationLineageLookup, an id it has
// no record of is not revoked.
func (c *RevocationCache) IsRevoked(ctx context.Context, id uuid.UUID) (bool, error) {
	if c.lineage == nil {
		revoked, _, err := c.caps.Get(ctx, id, func(ctx context.Context) (bool, error) {
			ctx, end := c.boundLookup(ctx)
			revoked, err := c.capabilities.IsRevoked(ctx, id)
			return revoked, end(err)
		})
		return revoked, err
	}
	a, err := c.RevocationLineage(ctx, id)
	// Not on record: not revoked, as IsRevoked answers it.
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return a.Revoked, err
}

// tellsUnrecorded reports whether the cache tells a capability not on record
// from one not revoked: whether its upstream is a RevocationLineageLookup.
func (c *RevocationCache) tellsUnrecorded() bool { return c.lineage != nil }

// RevocationLineage answers as its upstream's RevocationLineage does, from
// the cache: a "not revoked" answer with the ancestors it was read with, and
// an id the upstream has no record of as ErrNotFound, which it then answers
// from unrecorded for TTL rather than ask the upstream again on every
// request. A cache whose Capabilities is no RevocationLineageLookup names
// no lineage, and returns ErrNoRevocationLineage rather than an answer that
// could not tell an id not on record from one not revoked. So a cache, or a
// decorator forwarding to one, is a RevocationLineageLookup to a verifier
// that requires a record.
func (c *RevocationCache) RevocationLineage(ctx context.Context, id uuid.UUID) (RevocationAnswer, error) {
	if c.lineage == nil {
		return RevocationAnswer{}, fmt.Errorf("%w: revocation cache over %T", ErrNoRevocationLineage, c.capabilities)
	}
	key := []uuid.UUID{id}
	// The epoch is read before the lookup: a Clear or ClearRevoked while it
	// runs may be the record's revocation, and keeps the answer out.
	_, missing, epoch := c.unrecorded.Cached(key)
	if len(missing) == 0 {
		return RevocationAnswer{}, fmt.Errorf("%w: capability %s (cached)", ErrNotFound, id)
	}
	revoked, ancestors, at, err := c.caps.GetWithTags(ctx, id, func(ctx context.Context) (bool, []uuid.UUID, error) {
		ctx, end := c.boundLookup(ctx)
		a, err := c.lineage.RevocationLineage(ctx, id)
		return a.Revoked, a.Ancestors, end(err)
	})
	if errors.Is(err, ErrNotFound) {
		c.unrecorded.SeedLive(key, epoch, at)
	}
	if err != nil {
		return RevocationAnswer{}, err
	}
	if revoked {
		// A revoked answer names no ancestors (RevocationAnswer).
		return RevocationAnswer{Revoked: true}, nil
	}
	return RevocationAnswer{Ancestors: ancestors}, nil
}

// Clear drops every entry. A consumer that learns of a revocation from
// elsewhere — a database notification, a message bus — calls it so the next
// check goes upstream at once instead of waiting out the TTL. It drops
// everything, not only the revoked id, because an answer cached for a
// descendant is also an answer about the revoked ancestor.
func (c *RevocationCache) Clear() {
	c.clears.Add(1)
	c.caps.Clear()
	c.copies.Clear()
	c.unrecorded.Clear()
}

// ClearRevoked drops what a revocation of ids outdates: each one's cached
// "not revoked" answer and that of every descendant the cache holds one
// for, which it knows by the ancestors its upstream named. Every other
// answer stays, Biscuit copies' among them — revoking a capability revokes
// no copy's own id — so a consumer that revokes often keeps the answers it
// did not touch. A lookup in flight when it runs caches nothing, as with
// Clear. Over an upstream that is no RevocationLineageLookup it is Clear:
// the cache cannot tell a descendant from any other id. A Biscuit copy's
// revocation still takes Clear. Named no id, it drops nothing.
func (c *RevocationCache) ClearRevoked(ids ...uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	if c.lineage == nil {
		// Counted after the Clear it is a part of: Stats reads the parts
		// before Clears, so no part ever reads more than the whole.
		c.Clear()
		c.clearsWithoutLineage.Add(1)
		return
	}
	c.narrowClears.Add(1)
	c.caps.Forget(ids)
	// A revoked id is on record, whatever was read of it before.
	c.unrecorded.Forget(ids)
}

// RevocationSignalTarget is a cache a revocation signal keeps in step
// through a RevocationSignal of its own: pgstore.RevocationWatcher takes
// one from each such cache it serves. RevocationCache is one.
type RevocationSignalTarget interface {
	NewSignal() *RevocationSignal
}

var _ RevocationSignalTarget = (*RevocationCache)(nil)

// RevocationSignal is one revocation signal's hold on a RevocationCache —
// a watcher's: it says through it when it listens and what it hears, and
// closes it when it stops for good. The cache serves SyncedTTL while at
// least one signal is open and every open one listens, since a revocation
// the one not listening would have carried goes unheard. A signal opened
// later is not waited for: start the watchers that feed one cache
// together. After Close, every call does nothing.
//
// A signal vouches for the cache for a lease at a time: Listening grants
// the first, and the signal Renews it each time it knows itself still
// listening — a notification heard, a connection checked. One that stops
// without a word, its goroutine stuck or gone, lets its lease lapse, and
// the cache falls back to TTL then, as at NotListening, rather than serve
// SyncedTTL on the word of a signal no longer there.
type RevocationSignal struct {
	c *RevocationCache
	// Every field is under c.syncMu. lease is how long each Listening or
	// Renew vouches for, until when the latest does, and lapseCounted
	// reports that SyncsLost counted its lapse.
	listening, closed bool
	lease             time.Duration
	until             time.Time
	lapseCounted      bool
}

// NewSignal opens a revocation signal on the cache. Not listening yet, it
// keeps the cache on TTL until it listens or closes.
func (c *RevocationCache) NewSignal() *RevocationSignal {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	s := &RevocationSignal{c: c}
	c.signalSet[s] = struct{}{}
	c.setSyncedLocked()
	return s
}

// Listening says the signal reaches the cache from now on, at each
// connection a watcher opens, and counts toward synced for lease: the
// signal Renews it before it lapses, or the cache falls back to TTL. A
// lease that is not positive vouches for nothing. Again while listening,
// it is a reconnect, and counts once.
//
// A revocation made while nothing listened sent a signal nobody heard, so
// an answer read before now may have missed one: SyncedTTL covers only the
// answers read from now on, and every older one stays on TTL, from when it
// was read, as while no signal vouched. That is as long as such an answer
// may be served wherever no signal reaches the cache at all, so no answer
// outlives the bound the cache keeps without one; nothing is dropped, and
// a connection that flaps leaves every verifier's answers in place rather
// than send them all to the store at once as it recovers. A revocation
// made in the gap shows within TTL of the answer it outdates, not at the
// reconnect.
func (s *RevocationSignal) Listening(lease time.Duration) {
	c := s.c
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if s.closed {
		return
	}
	now := c.caps.Now()
	c.noteLapsesLocked(now)
	c.since = now
	c.syncs.Add(1)
	if !s.listening {
		s.listening = true
		c.listening++
	}
	s.lease, s.until, s.lapseCounted = lease, now.Add(lease), false
	c.setSyncedLocked()
}

// Renew says the signal still listens, as it found just now: it vouches
// for the cache for its lease again from now. Renewed after its lease
// lapsed, it is a Listening: the cache was on TTL meanwhile, and SyncedTTL
// covers only the answers read from now on. Not listening, or listening
// with no lease, it does nothing: a signal that lost its connection says
// Listening on the next.
func (s *RevocationSignal) Renew() {
	c := s.c
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if s.closed || !s.listening || s.lease <= 0 {
		return
	}
	now := c.caps.Now()
	c.noteLapsesLocked(now)
	if !now.Before(s.until) {
		c.since = now
		c.syncs.Add(1)
	}
	s.until, s.lapseCounted = now.Add(s.lease), false
	c.setSyncedLocked()
}

// NotListening says the signal stopped: a revocation may now go unheard, so
// every answer, those cached already among them, is served for TTL alone
// until it listens again. Not listening, it does nothing; its lease lapsed
// and counted already, it counts no second loss.
func (s *RevocationSignal) NotListening() {
	c := s.c
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if s.closed || !s.listening {
		return
	}
	now := c.caps.Now()
	c.noteLapsesLocked(now)
	if !s.lapseCounted {
		c.syncsLost.Add(1)
		c.lastSyncLoss.Store(&now)
	}
	s.listening = false
	c.listening--
	c.setSyncedLocked()
}

// Revoked is the signal's word that ids were revoked: ClearRevoked of
// them. Named no id, it does nothing; a revocation it cannot name is
// RevokedAll.
func (s *RevocationSignal) Revoked(ids ...uuid.UUID) {
	if len(ids) == 0 || s.isClosed() {
		return
	}
	// Counted after the clear it caused: Stats never counts a signal whose
	// clear has not happened yet.
	s.c.ClearRevoked(ids...)
	s.c.signals.Add(1)
}

// RevokedAll is the signal's word of a revocation it cannot name — a
// Biscuit copy's, or too many ids to name: Clear.
func (s *RevocationSignal) RevokedAll() {
	if s.isClosed() {
		return
	}
	c := s.c
	// Counted after the Clear it caused and is a part of, as in
	// ClearRevoked: the signal, then the part, which Stats reads first.
	c.Clear()
	c.signals.Add(1)
	c.signalsWhole.Add(1)
}

// Close ends the signal: it no longer counts toward synced, and the cache
// is synced again only while another open signal listens. Closing the one
// signal that kept the cache on TTL — lost, never listening, or its lease
// lapsed — counts as a Listening of the others: what was cached while it
// was down may miss a revocation it would have carried, so SyncedTTL
// covers only the answers read from then on. Once is enough; again, it
// does nothing.
func (s *RevocationSignal) Close() {
	c := s.c
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if s.closed {
		return
	}
	now := c.caps.Now()
	c.noteLapsesLocked(now)
	vouched := c.vouches(now)
	s.closed = true
	if s.listening {
		s.listening = false
		c.listening--
	}
	delete(c.signalSet, s)
	ext := c.extensionLocked()
	if !vouched && ext != nil && now.Before(ext.Until) {
		c.since = now
		ext.Since = now
		c.syncs.Add(1)
	}
	c.extendLocked(ext)
}

// isClosed reports whether Close ran.
func (s *RevocationSignal) isClosed() bool {
	s.c.syncMu.Lock()
	defer s.c.syncMu.Unlock()
	return s.closed
}

// noteLapsesLocked counts, among SyncsLost, each open signal still
// listening whose lease lapsed by now and is not counted yet, as lost when
// it lapsed; syncMu is held. A lapse is found when the cache next looks —
// at Stats, or at any signal's word — and never twice.
func (c *RevocationCache) noteLapsesLocked(now time.Time) {
	for s := range c.signalSet {
		if !s.listening || s.lapseCounted || now.Before(s.until) {
			continue
		}
		s.lapseCounted = true
		c.syncsLost.Add(1)
		at := s.until
		if last := c.lastSyncLoss.Load(); last == nil || at.After(*last) {
			c.lastSyncLoss.Store(&at)
		}
	}
}

// vouches reports whether revocation signals vouch for the cache at now:
// it is synced, and every lease holds.
func (c *RevocationCache) vouches(now time.Time) bool {
	ext := c.ext.Load()
	return ext != nil && now.Before(ext.Until)
}

// setSyncedLocked makes the cache synced, and SyncedTTL the bound of the
// answers read since the last signal began to listen until the first lease
// lapses, while a signal is open and every open one listens, and TTL the
// bound of every answer otherwise; syncMu is held.
func (c *RevocationCache) setSyncedLocked() { c.extendLocked(c.extensionLocked()) }

// extensionLocked is the Extension the signals' state calls for: nil
// unless every open signal listens, and then until the first lease
// lapses; syncMu is held.
func (c *RevocationCache) extensionLocked() *ttlcache.Extension {
	if c.listening == 0 || c.listening != len(c.signalSet) {
		return nil
	}
	ext := &ttlcache.Extension{TTL: c.syncedTTL, Since: c.since}
	first := true
	for s := range c.signalSet {
		if first || s.until.Before(ext.Until) {
			ext.Until, first = s.until, false
		}
	}
	return ext
}

// extendLocked puts ext in force over every answer SyncedTTL may cover;
// syncMu is held.
func (c *RevocationCache) extendLocked(ext *ttlcache.Extension) {
	c.ext.Store(ext)
	c.caps.Extend(ext)
	c.copies.Extend(ext)
}

// Sweep drops every expired entry, of every kind, and returns how many it
// dropped. Optional housekeeping — lookups skip stale entries, and every new
// answer drops the expired ones before it.
func (c *RevocationCache) Sweep() int {
	return c.caps.Sweep() + c.copies.Sweep() + c.unrecorded.Sweep()
}

// RevocationCacheStats is what a RevocationCache has counted since it was
// made, and what it holds now: of each kind of answer, and its clears. The
// counts only grow, so a metrics exporter reads them as counters
// (otelmetric.InstrumentRevocationCache).
type RevocationCacheStats struct {
	// Capabilities counts the IsRevoked questions.
	Capabilities RevocationCacheCounts
	// Biscuits counts the IsBiscuitRevoked questions.
	Biscuits RevocationCacheCounts
	// Unrecorded counts the answers about a capability the upstream has no
	// record of, which the cache keeps for TTL apart from Capabilities':
	// Hits the questions answered from them, which Capabilities does not
	// count, Entries how many it holds, Evictions those dropped to stay
	// within MaxEntries. Its Misses, Lookups and Stale stay zero: the
	// question that found no record is a miss of Capabilities. Zero over
	// an upstream that names no lineage (Lineage), which tells no record
	// apart.
	Unrecorded RevocationCacheCounts
	// Clears counts the calls to Clear, and NarrowClears those to
	// ClearRevoked that dropped only what a revocation outdates; one over
	// an upstream that names no ancestors is a Clear.
	Clears, NarrowClears uint64
	// ClearsWithoutLineage counts the calls to ClearRevoked that cleared
	// whole, as the upstream names no lineage: a part of Clears, apart from
	// a Clear asked for. Growing, narrow invalidation is off (Lineage).
	ClearsWithoutLineage uint64
	// Synced reports that revocation signals vouch for the cache now —
	// every open one listens, and its lease holds — and SyncedTTL bounds
	// the answers read since they began to listen; false, TTL bounds every
	// one. Syncs counts the signals' Listening, a Renew after the lease
	// lapsed, and the Close that left every open signal listening: the
	// watchers' connections, their first and every reconnect. None clears.
	Synced bool
	Syncs  uint64
	// SyncsLost counts the signals' NotListening and the leases that
	// lapsed unrenewed, each once, and LastSyncLoss is the time of the
	// last: zero, none yet. A lapse is counted when the cache next looks,
	// Stats among the times it does, at the time the lease lapsed. A count
	// growing as fast as Syncs says the watcher keeps losing its
	// connection; one growing with no NotListening, that a signal stopped
	// renewing.
	SyncsLost    uint64
	LastSyncLoss time.Time
	// Signals counts the notifications revocation signals passed on
	// (Revoked, RevokedAll), and SignalsWhole those that named no id and
	// cleared whole (RevokedAll), a part of Clears. Clears less
	// SignalsWhole and ClearsWithoutLineage is the Clears the consumer
	// asked for itself.
	Signals, SignalsWhole uint64
	// Lineage reports that the cache's upstream names each answer's
	// ancestors, so ClearRevoked drops only what a revocation outdates;
	// false, every ClearRevoked is a Clear.
	Lineage bool
	_       noCompare
}

// RevocationCacheCounts is one kind of answer's share of
// RevocationCacheStats.
type RevocationCacheCounts struct {
	// Hits counts the questions answered from the cache, Misses the ones
	// that waited on an upstream lookup: each question is one or the
	// other, but for a capability question answered from Unrecorded, which
	// counts there alone. A Biscuit question is a hit only when every id of the token
	// has a fresh answer.
	Hits, Misses uint64
	// Lookups counts the upstream lookups run for the misses: fewer than
	// Misses when concurrent misses share one.
	Lookups uint64
	// Evictions counts the live answers dropped to stay within
	// RevocationCacheConfig.MaxEntries: a count that keeps growing says
	// the bound is too small for the ids in use.
	Evictions uint64
	// Stale counts the stale answers served in place of an upstream's
	// failure (RevocationCacheConfig.MaxStale): growing, the upstream is
	// failing and revocations may go unseen.
	Stale uint64
	// Entries is how many answers the cache holds, fresh or not yet
	// swept.
	Entries int
	_       noCompare
}

// Stats reads the cache's counts. Each kind is read shard by shard, without
// stopping the cache, so the counts of a cache in use are each a moment
// apart.
func (c *RevocationCache) Stats() RevocationCacheStats {
	// The parts of Clears first, then Clears: each part is counted after
	// its Clear, so none reads more than the whole read after it; Signals
	// after SignalsWhole, which RevokedAll counts after it, for the same
	// reason.
	st := RevocationCacheStats{
		ClearsWithoutLineage: c.clearsWithoutLineage.Load(),
		SignalsWhole:         c.signalsWhole.Load(),
	}
	st.Clears = c.clears.Load()
	st.Capabilities = countsOf(c.caps.Stats())
	st.Biscuits = countsOf(c.copies.Stats())
	unrecorded := c.unrecorded.Stats()
	st.Unrecorded = RevocationCacheCounts{Hits: unrecorded.Hits, Evictions: unrecorded.Evictions, Entries: unrecorded.Entries}
	st.NarrowClears = c.narrowClears.Load()
	now := c.caps.Now()
	c.syncMu.Lock()
	c.noteLapsesLocked(now)
	c.syncMu.Unlock()
	st.Synced = c.vouches(now)
	st.Syncs = c.syncs.Load()
	st.SyncsLost = c.syncsLost.Load()
	if at := c.lastSyncLoss.Load(); at != nil {
		st.LastSyncLoss = *at
	}
	st.Signals = c.signals.Load()
	st.Lineage = c.lineage != nil
	return st
}

func countsOf(st ttlcache.Stats) RevocationCacheCounts {
	return RevocationCacheCounts{Hits: st.Hits, Misses: st.Misses, Lookups: st.Lookups, Evictions: st.Evictions, Stale: st.Stale, Entries: st.Entries}
}
