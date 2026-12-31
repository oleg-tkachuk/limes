package limes

import (
	"context"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes/internal/logsafe"
)

// Revoker is the admin plane's way to revoke: one capability, the
// capabilities matching a selector, or one Biscuit copy, each carried out by
// the store and logged — revocation is the audit event that matters most —
// with an event for metrics or an audit sink, and the answers it outdates
// dropped from a RevocationCache in the same process. It holds no signing
// key, so a service that revokes needs none, and stands beside the Issuer
// and the Verifier rather than in either.
//
// Each method returns the store's result and error unchanged. A Revoker is
// safe for concurrent use.
type Revoker struct {
	store    RevocationStore
	bulk     BulkRevoker
	biscuits BiscuitRevocationStore
	cache    *RevocationCache

	logger *slog.Logger
	events RevokerEvents
}

// RevokerConfig is the wiring for NewRevoker.
type RevokerConfig struct {
	// Store revokes one capability. Any Store is one.
	Store RevocationStore

	// Bulk revokes the capabilities matching a selector (RevokeMatching).
	// memstore's and pgstore's Store are one. Nil: RevokeMatching refuses
	// with ErrInvalidConfig.
	Bulk BulkRevoker

	// Biscuits revokes one Biscuit copy (RevokeBiscuit). memstore's and
	// pgstore's Store are one. Nil: RevokeBiscuit refuses with
	// ErrInvalidConfig.
	Biscuits BiscuitRevocationStore

	// Cache is this process's RevocationCache, cleared of what each
	// revocation outdates as soon as the store returns: ClearRevoked of the
	// capability after Revoke, which reaches every descendant the cache
	// holds an answer for; Clear after RevokeMatching, whose result names
	// no capability, and after RevokeBiscuit, as a copy's revocation takes.
	// A store that returns an error is cleared after too: a write may have
	// committed before the error — a context ended, a connection lost on
	// the commit — and a dropped answer costs only a lookup. It reaches no
	// other process's cache: there, a revocation is seen through
	// pgstore.RevocationWatcher or once the cache's TTL runs out. Nil: no
	// cache is cleared.
	Cache *RevocationCache

	// Logger logs every revocation, naming capabilities by id and never
	// logging a token: each call the store carried out at INFO — a repeat
	// that wrote nothing among them — each request it refused at WARN, each
	// call that failed for the server's own reasons at ERROR. Nil:
	// slog.Default().
	Logger *slog.Logger

	// Events are called beside the log, for metrics or an audit sink. The
	// zero RevokerEvents calls nothing.
	Events RevokerEvents
}

// errNoRevokerBulk is RevokeMatching on a revoker given no BulkRevoker.
var errNoRevokerBulk = invalidConfig("limes: RevokerConfig.Bulk required to revoke matching capabilities")

// errNoRevokerBiscuits is RevokeBiscuit on a revoker given no
// BiscuitRevocationStore.
var errNoRevokerBiscuits = invalidConfig("limes: RevokerConfig.Biscuits required to revoke a Biscuit copy")

// NewRevoker validates wiring and returns a ready Revoker. It refuses, as
// ErrInvalidConfig, no Store, and a Store, Bulk or Biscuits holding a nil
// value.
func NewRevoker(cfg RevokerConfig) (*Revoker, error) {
	// An interface holding a nil pointer is not nil: unchecked, it would
	// pass here and panic at the first revocation.
	switch {
	case isNilValue(cfg.Store):
		return nil, invalidConfig("limes: RevokerConfig.Store required")
	case cfg.Bulk != nil && isNilValue(cfg.Bulk):
		return nil, invalidConfig("limes: RevokerConfig.Bulk holds a nil value")
	case cfg.Biscuits != nil && isNilValue(cfg.Biscuits):
		return nil, invalidConfig("limes: RevokerConfig.Biscuits holds a nil value")
	}
	return &Revoker{
		store:    cfg.Store,
		bulk:     cfg.Bulk,
		biscuits: cfg.Biscuits,
		cache:    cfg.Cache,
		logger:   cfg.Logger,
		events:   cfg.Events,
	}, nil
}

// Revoke revokes one capability through the store (RevocationStore.Revoke),
// then drops what that outdates from the cache, whether or not the store
// returned an error.
func (r *Revoker) Revoke(ctx context.Context, req RevokeRequest) (RevokeResult, error) {
	start := time.Now()
	attrs := []slog.Attr{
		slog.String(logKeyCapability, req.CapabilityID.String()),
		logsafe.String(logKeyActor, req.Actor),
		logsafe.String(logKeyNote, req.Note),
		slog.Bool(logKeyCascade, req.CascadeChildren),
	}
	res, err := clearedAfter(r.clearer(func(c *RevocationCache) { c.ClearRevoked(req.CapabilityID) }), func() (RevokeResult, error) {
		return r.store.Revoke(ctx, req)
	})
	if err != nil {
		r.refused(ctx, start, RevokerErrorEvent{Operation: RevokerOperationRevoke, CapabilityID: req.CapabilityID, Err: err}, r.withCacheCleared(attrs))
		return res, err
	}
	attrs = append(attrs,
		slog.Bool(logKeyAlreadyRevoked, res.AlreadyRevoked),
		slog.String(logKeyPrior, string(res.PriorDisposition)))
	r.revoked(ctx, start, RevokedEvent{
		Operation: RevokerOperationRevoke, CapabilityID: req.CapabilityID,
		Actor: req.Actor, Note: req.Note,
		AlreadyRevoked: res.AlreadyRevoked, PriorDisposition: res.PriorDisposition,
	}, attrs)
	return res, nil
}

// RevokeMatching revokes a batch of the capabilities matching req through
// the BulkRevoker, then clears the cache, whether or not it returned an
// error. Without one it is ErrInvalidConfig.
func (r *Revoker) RevokeMatching(ctx context.Context, req RevokeMatchingRequest) (RevokeMatchingResult, error) {
	start := time.Now()
	attrs := matchingAttrs(req)
	if r.bulk == nil {
		r.refused(ctx, start, RevokerErrorEvent{Operation: RevokerOperationRevokeMatching, TenantID: req.TenantID, Err: errNoRevokerBulk}, attrs)
		return RevokeMatchingResult{}, errNoRevokerBulk
	}
	res, err := clearedAfter(r.clearer((*RevocationCache).Clear), func() (RevokeMatchingResult, error) {
		return r.bulk.RevokeMatching(ctx, req)
	})
	if err != nil {
		r.refused(ctx, start, RevokerErrorEvent{Operation: RevokerOperationRevokeMatching, TenantID: req.TenantID, Err: err}, r.withCacheCleared(attrs))
		return res, err
	}
	tenants := make([]string, len(res.Tenants))
	for i, t := range res.Tenants {
		tenants[i] = t.String()
	}
	attrs = append(attrs,
		slog.Int64(logKeyRevoked, res.Revoked),
		slog.Any(logKeyTenants, tenants), //nolint:forbidigo // a list of ids
		slog.Bool(logKeyMore, res.More))
	r.revoked(ctx, start, RevokedEvent{
		Operation: RevokerOperationRevokeMatching, TenantID: req.TenantID,
		Actor: req.Actor, Note: req.Note,
		Revoked: res.Revoked, Tenants: slices.Clone(res.Tenants), More: res.More,
	}, attrs)
	return res, nil
}

// RevokeBiscuit revokes one Biscuit copy through the BiscuitRevocationStore,
// then clears the cache, whether or not it returned an error. Without one it
// is ErrInvalidConfig. The copy is logged by its capability's id alone.
func (r *Revoker) RevokeBiscuit(ctx context.Context, req RevokeBiscuitRequest) (RevokeBiscuitResult, error) {
	start := time.Now()
	id := req.Copy.CapabilityID()
	attrs := []slog.Attr{
		slog.String(logKeyCapability, id.String()),
		logsafe.String(logKeyActor, req.Actor),
		logsafe.String(logKeyNote, req.Note),
	}
	if r.biscuits == nil {
		r.refused(ctx, start, RevokerErrorEvent{Operation: RevokerOperationRevokeBiscuit, CapabilityID: id, Err: errNoRevokerBiscuits}, attrs)
		return RevokeBiscuitResult{}, errNoRevokerBiscuits
	}
	res, err := clearedAfter(r.clearer((*RevocationCache).Clear), func() (RevokeBiscuitResult, error) {
		return r.biscuits.RevokeBiscuit(ctx, req)
	})
	if err != nil {
		r.refused(ctx, start, RevokerErrorEvent{Operation: RevokerOperationRevokeBiscuit, CapabilityID: id, Err: err}, r.withCacheCleared(attrs))
		return res, err
	}
	attrs = append(attrs, slog.Bool(logKeyAlreadyRevoked, res.AlreadyRevoked))
	r.revoked(ctx, start, RevokedEvent{
		Operation: RevokerOperationRevokeBiscuit, CapabilityID: id,
		Actor: req.Actor, Note: req.Note, AlreadyRevoked: res.AlreadyRevoked,
	}, attrs)
	return res, nil
}

// clearedAfter is call's answer, clear run once call ends, however it ends:
// a store that panics after committing a revocation leaves no cached "not
// revoked" answer behind it.
func clearedAfter[T any](clear func(), call func() (T, error)) (T, error) {
	defer clear()
	return call()
}

// clearer is clear applied to the revoker's cache, nothing without one.
func (r *Revoker) clearer(clear func(*RevocationCache)) func() {
	return func() {
		if r.cache != nil {
			clear(r.cache)
		}
	}
}

// withCacheCleared is attrs, saying that a store call that returned an
// error still cleared the cache, when the revoker has one: whether the
// call wrote is unknown, so what it may have outdated is dropped.
func (r *Revoker) withCacheCleared(attrs []slog.Attr) []slog.Attr {
	if r.cache == nil {
		return attrs
	}
	return append(attrs, slog.Bool(logKeyCacheCleared, true))
}

// matchingAttrs name a RevokeMatching request: its tenant, or every tenant,
// each selector it gives, and who asked and why.
func matchingAttrs(req RevokeMatchingRequest) []slog.Attr {
	var attrs []slog.Attr
	if req.AllTenants {
		attrs = append(attrs, slog.Bool(logKeyAllTenants, true))
	} else {
		attrs = append(attrs, slog.String(logKeyTenant, req.TenantID.String()))
	}
	for _, s := range []struct{ key, value string }{
		{logKeySubject, req.Subject},
		{logKeyOnBehalfOf, req.OnBehalfOf},
		{logKeyClient, req.ClientID},
		{logKeySession, req.Session},
		{logKeySubjectIssuer, req.SubjectIssuer},
	} {
		if s.value != "" {
			attrs = append(attrs, logsafe.String(s.key, s.value))
		}
	}
	if req.RunID != uuid.Nil() {
		attrs = append(attrs, slog.String(logKeyRun, req.RunID.String()))
	}
	return append(attrs, logsafe.String(logKeyActor, req.Actor), logsafe.String(logKeyNote, req.Note))
}
