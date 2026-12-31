package limes

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
	"github.com/oleg-tkachuk/limes/jwks"
)

// Issuer mints capabilities, in this order:
//
//  1. Validate the request (caveats sane, parent narrowing if delegated).
//  2. Sign the token, then persist the record, and only then return the
//     token.
//
// Signing first means a capability whose token cannot be minted — a signer
// that fails, or a token past MaxTokenBytes — is never recorded. The token
// is returned only once its record is written: if the store write fails, the
// signed token is dropped, so no token leaves the issuer that audit could
// not find or Revoke, which refuses an id not on record, could not stop.
type Issuer struct {
	signer *Signer
	store  IssuanceStore
	clock  func() time.Time

	issuerName    string
	defaultTTL    time.Duration
	maxTokenBytes int
	// form seals a capability in the Biscuit form (Biscuit).
	form TokenForm

	logger *slog.Logger
	events IssuerEvents
}

// DefaultIssueTTL is IssuerConfig.DefaultTTL when it is zero.
const DefaultIssueTTL = 15 * time.Minute

// IssuerConfig is the wiring for NewIssuer.
type IssuerConfig struct {
	// Signer mints tokens (NewSigner), over a key in memory or one held in
	// a KMS or an HSM. Required.
	Signer *Signer

	// Store records what the issuer mints and answers whether a parent is
	// revoked. Any Store is one. Required.
	Store IssuanceStore

	// IssuerName is the value placed in the `iss` claim. Verifiers
	// require this to be in their TrustedIssuers list. Required.
	IssuerName string

	// DefaultTTL is the lifetime when IssueRequest.TTL is zero.
	// Zero: DefaultIssueTTL, short enough that revocation propagation
	// latency rarely matters. Negative is refused.
	DefaultTTL time.Duration

	// MaxTokenBytes refuses to mint a token longer than this, which a
	// verifier with the same limit (VerifierConfig.MaxTokenBytes) would
	// refuse unread. Zero: DefaultMaxTokenBytes; negative is refused.
	MaxTokenBytes int

	// Now is the clock. Nil: time.Now.
	Now func() time.Time

	// Biscuit is the form Issuer.Biscuit seals a capability in:
	// github.com/oleg-tkachuk/limes/biscuit's Form. Nil: Issuer.Biscuit
	// refuses, and this issuer mints JWTs alone.
	Biscuit TokenForm

	// Logger logs everything the issuer does, naming capabilities by id and
	// never logging a token or a key: each token minted at INFO, each
	// request refused at WARN, each call that failed for the server's own
	// reasons — a store or a signer — at ERROR. A Revoker logs the
	// revocations. Nil: slog.Default().
	Logger *slog.Logger

	// Events are called beside the log, for metrics or an audit sink. The
	// zero IssuerEvents calls nothing.
	Events IssuerEvents
}

// NewIssuer validates wiring and returns a ready Issuer. A missing Signer,
// Store or IssuerName, or a negative DefaultTTL or MaxTokenBytes, is
// ErrInvalidConfig.
func NewIssuer(cfg IssuerConfig) (*Issuer, error) {
	if cfg.Signer == nil {
		return nil, invalidConfig("limes: IssuerConfig.Signer required")
	}
	if isNilValue(cfg.Store) {
		return nil, invalidConfig("limes: IssuerConfig.Store required")
	}
	if cfg.IssuerName == "" {
		return nil, invalidConfig("limes: IssuerConfig.IssuerName required")
	}
	if cfg.Biscuit != nil && isNilValue(cfg.Biscuit) {
		return nil, invalidConfig("limes: IssuerConfig.Biscuit holds a nil value")
	}
	if cfg.DefaultTTL < 0 {
		return nil, invalidConfig("limes: IssuerConfig.DefaultTTL %s is negative", cfg.DefaultTTL)
	}
	if cfg.DefaultTTL == 0 {
		cfg.DefaultTTL = DefaultIssueTTL
	}
	if cfg.MaxTokenBytes < 0 {
		return nil, invalidConfig("limes: IssuerConfig.MaxTokenBytes %d is negative", cfg.MaxTokenBytes)
	}
	if cfg.MaxTokenBytes == 0 {
		cfg.MaxTokenBytes = DefaultMaxTokenBytes
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Issuer{
		signer:        cfg.Signer,
		store:         cfg.Store,
		clock:         cfg.Now,
		issuerName:    cfg.IssuerName,
		defaultTTL:    cfg.DefaultTTL,
		maxTokenBytes: cfg.MaxTokenBytes,
		form:          cfg.Biscuit,
		logger:        cfg.Logger,
		events:        cfg.Events,
	}, nil
}

// DefaultTTL is the lifetime Issue gives a request naming none: the
// IssuerConfig.DefaultTTL it was built with, or DefaultIssueTTL. A caller
// that caps a lifetime of its own, as an exchange caps it at the subject
// token's, caps this one.
func (i *Issuer) DefaultTTL() time.Duration { return i.defaultTTL }

// fits refuses a token longer than MaxTokenBytes: one a verifier refuses
// unread is a capability nobody can use.
func (i *Issuer) fits(token string) error {
	if len(token) > i.maxTokenBytes {
		return refuseRequestf("the token would be past the largest one; narrow its caveats", "the token would be %d bytes, past MaxTokenBytes %d; narrow its caveats", len(token), i.maxTokenBytes)
	}
	return nil
}

// sign signs c and holds the token to MaxTokenBytes, before anything is
// recorded.
func (i *Issuer) sign(ctx context.Context, c Capability) (string, error) {
	token, err := i.signer.sign(ctx, c)
	if err != nil {
		return "", errs.Errorf("limes: sign: %w", err)
	}
	if err := i.fits(token); err != nil {
		return "", err
	}
	return token, nil
}

// IssueRequest is the input shape for Issuer.Issue. Subject (with its
// TenantID and Subject), IssuedBy, ClientID, Audience and Caveats are
// required; ID, TTL, NotBefore and ConfirmationJKT are optional, and the
// issuer fills in IssuedAt, ExpiresAt and Issuer. Caveats are validated
// (Caveats.Validate) before anything is persisted.
type IssueRequest struct {
	// ID is the id the capability takes, from uuid.NewV7 and kept by the
	// caller before the first try, which makes Issue safe to send again: a
	// request whose ID is on record for the same grant returns that
	// capability and its token, and issues nothing. Zero: a fresh id, and a
	// repeat issues another capability. An id of another UUID version is
	// refused, since a listing takes an id's order for its age. It needs an
	// IssuerConfig.Store that reads records back (a RecordReader, as every
	// Store is): over any other a request naming an ID is ErrInvalidConfig,
	// and records nothing.
	ID      uuid.UUID
	Subject Principal
	// IssuedBy is the principal REQUESTING the capability — an operator for a
	// root issuance, the parent's holder for a delegation. Distinct from
	// Subject, which is who the capability authorises. Its Subject is
	// required — a capability nobody requested cannot be audited — and the
	// rest is recorded as given: an operator need not be a tenant's
	// principal.
	IssuedBy  Principal
	Audience  []string
	Caveats   Caveats
	TTL       time.Duration // 0 → DefaultTTL; negative is refused; must reach the next whole second
	NotBefore time.Time     // zero → valid from issuance, no nbf claim
	// ConfirmationJKT binds the capability to the key with this RFC 7638
	// thumbprint (dpop.Thumbprint); empty issues a bearer capability.
	ConfirmationJKT string
	// ClientID is the OAuth client the capability is granted to
	// (Capability.ClientID): the client of the access token it was exchanged
	// for, or the software the subject runs as. Required.
	ClientID string
	// OnBehalfOf is the principal Subject acts for (Capability.OnBehalfOf),
	// of Subject's tenant; nil when Subject acts for itself.
	OnBehalfOf *Principal
	// Session is the identity provider's session the capability is issued
	// under, such as the OIDC sid of the token it was exchanged for:
	// recorded beside the capability, never a claim, so that every
	// capability of a session can be revoked together (BulkRevoker). Its
	// delegations take it. Empty for none.
	Session string
	// SubjectIssuer is the issuer of the token the subject was authenticated
	// by, such as the iss of the token the capability was exchanged for: the
	// identity provider ClientID and Session were named by. Recorded beside
	// the capability as Session is, never a claim, so a bulk revocation tells
	// two providers' clients and sessions apart (BulkRevoker). Its
	// delegations take it. Empty for none.
	SubjectIssuer string
}

// parentRunOf is the run a capability of p delegates from: an agent's RunID,
// zero for any other principal.
func parentRunOf(p Principal) uuid.UUID {
	if p.Agent == nil {
		return uuid.Nil()
	}
	return p.Agent.RunID
}

// IssueResult is what Issue and Delegate mint: the capability as recorded,
// to log or display, and its compact-form token, to ship to the agent.
type IssueResult struct {
	Capability Capability
	Token      string
	_          noCompare
}

// Issue mints a top-level capability. A tenant the store cannot mint for is
// its refusal — ErrUnknownTenant, ErrTenantDeleted — or ErrTenantGone for
// one whose usage was erased.
//
// Under a store that lost the answer to its commit it returns
// ErrOutcomeUnknown, and the capability may be on record with no token
// handed out. Sent again with the IssueRequest.ID it named, it returns the
// capability on record, signed again as Reissue signs it, or issues it if it
// never was; that is OnIssued and a log line for each. An ID on record for
// another grant — any claim, IssuedBy, Session or SubjectIssuer of another
// value, or another lifetime — is ErrAlreadyExists, and one whose capability
// has since expired or been revoked is ErrExpired or ErrRevoked. A tenant
// that can no longer be minted for is refused a repeat as it is an issuance,
// over a store that is a TenantChecker.
func (i *Issuer) Issue(ctx context.Context, req IssueRequest) (IssueResult, error) {
	start := time.Now()
	res, err := result(i.issue(ctx, req))
	if err != nil {
		i.refused(ctx, IssuerOperationIssue, start, uuid.Nil(), err,
			logsafe.String(logKeySubject, req.Subject.Subject), slog.String(logKeyTenant, req.Subject.TenantID.String()))
		return IssueResult{}, err
	}
	i.issued(ctx, IssuerOperationIssue, start, res.Capability)
	return res, nil
}

// Reissue signs the capability on record under id again, and records
// nothing: an exchange that issues one capability per subject token hands
// it out again without keeping its token (ExchangeStore). The claims are the
// record's, so under the same key the token is the one Issue returned. It
// refuses an id not on record (ErrNotFound), a capability expired
// (ErrExpired) or revoked (ErrRevoked), and an issuer whose store reads no
// record (a RecordReader, as every Store is) with ErrInvalidConfig. A
// revocation lookup that fails is ErrRevocationUnavailable. Over a store
// that is a TenantChecker, a tenant that can no longer be minted for is
// refused as Issue refuses it: ErrUnknownTenant, ErrTenantDeleted or
// ErrTenantGone.
func (i *Issuer) Reissue(ctx context.Context, id uuid.UUID) (IssueResult, error) {
	start := time.Now()
	res, err := i.reissue(ctx, id)
	if err != nil {
		i.refused(ctx, IssuerOperationReissue, start, id, err)
		return IssueResult{}, err
	}
	i.issued(ctx, IssuerOperationReissue, start, res.Capability)
	return res, nil
}

// reissue is Reissue, unlogged.
func (i *Issuer) reissue(ctx context.Context, id uuid.UUID) (IssueResult, error) {
	records, ok := i.store.(RecordReader)
	if !ok {
		return IssueResult{}, invalidConfig("limes: IssuerConfig.Store %T reads no record back (RecordReader), so nothing can be reissued", i.store)
	}
	rec, err := records.GetRecord(ctx, id)
	if err != nil {
		return IssueResult{}, errs.Errorf("limes: reissue %s: %w", id, err)
	}
	token, err := i.signRecorded(ctx, rec.Capability, "reissue")
	return result(rec.Capability, token, err)
}

// signRecorded signs c, a capability on record, again, as what names the
// call: refused once c is no longer live, or its tenant no longer one the
// store mints for.
func (i *Issuer) signRecorded(ctx context.Context, c Capability, what string) (string, error) {
	if err := i.checkLive(ctx, c, i.clock(), what); err != nil {
		return "", err
	}
	if tenants, ok := i.store.(TenantChecker); ok {
		if err := tenants.CheckTenant(ctx, c.Subject.TenantID); err != nil {
			return "", errs.Errorf("limes: %s %s: tenant: %w", what, c.ID, mintRefusal(err))
		}
	}
	return i.sign(ctx, c)
}

// result is a minted capability and its token as an IssueResult.
func result(c Capability, token string, err error) (IssueResult, error) {
	if err != nil {
		return IssueResult{}, err
	}
	return IssueResult{Capability: c, Token: token}, nil
}

// issue is Issue, returning the capability and its token apart.
func (i *Issuer) issue(ctx context.Context, req IssueRequest) (Capability, string, error) {
	if err := i.checkRequestedID(req.ID); err != nil {
		return Capability{}, "", err
	}
	if err := checkIssueRequest(req); err != nil {
		return Capability{}, "", err
	}
	return i.signAndRecord(ctx, recording{
		id: req.ID, what: "issuance",
		issuance: InsertRequest{IssuedBy: req.IssuedBy, Session: req.Session, SubjectIssuer: req.SubjectIssuer},
		mintAt:   func(now time.Time) (Capability, error) { return i.root(req, now) },
	})
}

// root mints the capability req asks for, issued at now.
func (i *Issuer) root(req IssueRequest, now time.Time) (Capability, error) {
	expires, err := i.expiry(now, req.TTL)
	if err != nil {
		return Capability{}, err
	}
	c := i.mint(grantTerms{
		ID: req.ID, Subject: req.Subject, Audience: req.Audience, Caveats: req.Caveats,
		ConfirmationJKT: req.ConfirmationJKT, IssuedAt: now, ExpiresAt: expires, ClientID: req.ClientID,
		OnBehalfOf: req.OnBehalfOf,
	})
	if err := checkLifetime(c); err != nil {
		return Capability{}, err
	}
	if err := setNotBefore(&c, req.NotBefore); err != nil {
		return Capability{}, err
	}
	return c, nil
}

// checkIssueRequest refuses a request missing whom the capability is for,
// who asks, or its client, or one whose terms are malformed.
func checkIssueRequest(req IssueRequest) error {
	if err := checkIssueSubject(req); err != nil {
		return err
	}
	if req.IssuedBy.Subject == "" {
		return refuseRequest("IssuedBy is required")
	}
	if req.ClientID == "" {
		return refuseRequest("ClientID is required (RFC 9068 client_id)")
	}
	return validateTerms(req.Audience, req.Caveats, req.ConfirmationJKT)
}

// checkRequestedID refuses an id a request names that is no UUIDv7
// (RFC 9562 §5.7), and any over a store that reads no record back, which
// could not tell a repeat from another grant; the zero id names none.
func (i *Issuer) checkRequestedID(id uuid.UUID) error {
	const (
		versionByte, versionShift, version7 = 6, 4, 0b0111
		variantByte, variantShift, variant  = 8, 6, 0b10
	)
	if id != uuid.Nil() && (id[versionByte]>>versionShift != version7 || id[variantByte]>>variantShift != variant) {
		return refuseRequestf("ID is not a UUIDv7", "ID %s is not a UUIDv7", id)
	}
	if _, ok := i.store.(RecordReader); !ok && id != uuid.Nil() {
		return invalidConfig("limes: IssuerConfig.Store %T reads no record back (RecordReader), so a request naming an ID cannot be repeated", i.store)
	}
	return nil
}

// checkIssueSubject refuses a subject without a tenant or a sub, malformed,
// or acting for a principal it may not act for.
func checkIssueSubject(req IssueRequest) error {
	if req.Subject.TenantID == uuid.Nil() {
		return refuseRequest("Issue requires Subject.TenantID")
	}
	if req.Subject.Subject == "" {
		return refuseRequest("Issue requires Subject.Subject (RFC 9068 sub)")
	}
	if err := req.Subject.Validate(); err != nil {
		return err
	}
	if req.OnBehalfOf == nil {
		return nil
	}
	return validateOnBehalfOf(*req.OnBehalfOf, req.Subject)
}

// validateTerms checks what an issued and a delegated capability both
// carry, in this order: its audience, its caveats and its key binding.
func validateTerms(audience []string, caveats Caveats, jkt string) error {
	if err := validateAudience(audience); err != nil {
		return err
	}
	if err := caveats.Validate(); err != nil {
		return err
	}
	if err := checkUsable(caveats.Requests); err != nil {
		return err
	}
	return validateThumbprint(jkt)
}

// checkUsable refuses, as ErrInvalidCaveats, a capability whose request
// ceiling allows no request: every meter refuses its first use, so nothing
// can be done with it. Set Requests explicitly, Unlimited or a Max.
func checkUsable(requests RequestCeiling) error {
	if !requests.Unlimited && requests.Max == 0 {
		return refuse(ErrInvalidCaveats, "a request ceiling of no request leaves the capability unusable; set Max or Unlimited",
			"requests: a ceiling of no request leaves the capability unusable; set Max or Unlimited")
	}
	return nil
}

// grantTerms are the fields of a capability its request decides.
type grantTerms struct {
	ID              uuid.UUID // zero: a fresh one
	Subject         Principal
	Audience        []string
	Caveats         Caveats
	ConfirmationJKT string
	IssuedAt        time.Time
	ExpiresAt       time.Time
	ParentID        uuid.UUID
	ClientID        string
	OnBehalfOf      *Principal
	PriorActors     []string
}

// mint is a capability of t under its id, or a fresh one, issued by i. It
// holds copies of t's slices and pointers, so the caller's request cannot
// alter it.
func (i *Issuer) mint(t grantTerms) Capability {
	if t.ID == uuid.Nil() {
		t.ID = uuid.NewV7()
	}
	var onBehalfOf *Principal
	if t.OnBehalfOf != nil {
		obo := t.OnBehalfOf.clone()
		onBehalfOf = &obo
	}
	return Capability{
		ID:              t.ID,
		Issuer:          i.issuerName,
		Subject:         t.Subject.clone(),
		Audience:        slices.Clone(t.Audience),
		Caveats:         t.Caveats.clone(),
		IssuedAt:        t.IssuedAt.Truncate(tokenTimeResolution),
		ExpiresAt:       t.ExpiresAt,
		ParentID:        t.ParentID,
		ConfirmationJKT: t.ConfirmationJKT,
		ClientID:        t.ClientID,
		OnBehalfOf:      onBehalfOf,
		PriorActors:     slices.Clone(t.PriorActors),
	}
}

// recording is a capability to sign and record.
type recording struct {
	// id is the one the request named, zero for none.
	id uuid.UUID
	// what names the record in an error from the store.
	what string
	// issuance is the metadata recorded beside the capability, whose
	// Capability signAndRecord sets.
	issuance InsertRequest
	// mintAt is the capability the request asks for, issued at now.
	mintAt func(now time.Time) (Capability, error)
}

// signAndRecord mints r's capability now, signs it and records it, and
// returns it with its token. Signed first: a capability whose token cannot
// be minted, or would be too long to use, is never recorded. An id the
// request named and the store has on record is replayed.
func (i *Issuer) signAndRecord(ctx context.Context, r recording) (Capability, string, error) {
	c, err := r.mintAt(i.clock().UTC())
	if err != nil {
		return Capability{}, "", err
	}
	r.issuance.Capability = c
	// Before the signature: a token is never minted for a capability no
	// store can record.
	if err := r.issuance.Validate(); err != nil {
		return Capability{}, "", err
	}
	token, err := i.sign(ctx, c)
	if err != nil {
		return Capability{}, "", err
	}
	if err := i.store.Insert(ctx, r.issuance); err != nil {
		err = errs.Errorf("limes: persist %s: %w", r.what, mintRefusal(err))
		if r.id != uuid.Nil() && errors.Is(err, ErrAlreadyExists) {
			return i.replay(ctx, r, err)
		}
		return Capability{}, "", err
	}
	return c, token, nil
}

// replay is the capability on record under the id r's request named, live
// and signed again, when the same request recorded it, and exists, the
// store's refusal, otherwise: a record of another grant, or one the store
// does not show this caller.
func (i *Issuer) replay(ctx context.Context, r recording, exists error) (Capability, string, error) {
	records, ok := i.store.(RecordReader)
	if !ok { // checkRequestedID refused the request
		return Capability{}, "", exists
	}
	rec, err := records.GetRecord(ctx, r.id)
	switch {
	case errors.Is(err, ErrNotFound):
		return Capability{}, "", exists
	case err != nil:
		return Capability{}, "", errs.Errorf("limes: read %s %s on record: %w", r.what, r.id, err)
	}
	same, err := i.recorded(r, rec)
	if err != nil {
		return Capability{}, "", err
	}
	if !same {
		return Capability{}, "", exists
	}
	token, err := i.signRecorded(ctx, rec.Capability, "repeat of")
	if err != nil {
		return Capability{}, "", err
	}
	return rec.Capability, token, nil
}

// recorded reports whether r's request, made when rec was issued, is what
// recorded rec: the same claims and the same issuance metadata.
func (i *Issuer) recorded(r recording, rec Record) (bool, error) {
	want, err := r.mintAt(rec.Capability.IssuedAt.UTC())
	if err != nil {
		return false, nil //nolint:nilerr // a request that could not have recorded it
	}
	// The record's issue time is rounded down, so a TTL of a fraction of a
	// second may end a second apart.
	if rec.Capability.ExpiresAt.Sub(want.ExpiresAt).Abs() <= tokenTimeResolution {
		want.ExpiresAt = rec.Capability.ExpiresAt
	}
	// A child's session is its parent's, which the store recorded.
	if want.ParentID == uuid.Nil() && (rec.Session != r.issuance.Session || rec.SubjectIssuer != r.issuance.SubjectIssuer) {
		return false, nil
	}
	return sameJSON(
		[]any{claimsOf(grant{Capability: want}), toWirePrincipal(r.issuance.IssuedBy)},
		[]any{claimsOf(grant{Capability: rec.Capability}), toWirePrincipal(rec.IssuedBy)},
	)
}

// sameJSON reports whether a and b encode alike.
func sameJSON(a, b any) (bool, error) {
	aJSON, err := json.Marshal(a)
	if err != nil {
		return false, errs.Errorf("limes: marshal claims: %w", err)
	}
	bJSON, err := json.Marshal(b)
	if err != nil {
		return false, errs.Errorf("limes: marshal claims: %w", err)
	}
	return bytes.Equal(aJSON, bJSON), nil
}

// mintRefusal is a store's refusal to record a new capability as the
// issuer answers it. ErrDelegationTooDeep and ErrTenantErased are the
// store's answers for a lineage or a tenant no capability of which may be
// on record; matched on the verify path they are revocations, but a mint
// presents no capability, so they become the refusals of a delegation the
// parent cannot grant (ErrDelegationDepthExceeded) and of a tenant gone
// (ErrTenantGone). The store's error is kept as text only: wrapped, it
// would match ErrRevoked again. Any other error is err.
func mintRefusal(err error) error {
	switch {
	case errors.Is(err, ErrDelegationTooDeep):
		return errs.Errorf("%w: past MaxDelegationDepth (%d): %v", ErrDelegationDepthExceeded, MaxDelegationDepth, err)
	case errors.Is(err, ErrTenantErased):
		return errs.Errorf("%w: %v", ErrTenantGone, err)
	}
	return err
}

// expiry resolves a requested TTL against the default. A negative TTL is a
// request error rather than an already-expired capability.
func (i *Issuer) expiry(now time.Time, ttl time.Duration) (time.Time, error) {
	if ttl < 0 {
		return time.Time{}, refuseRequestf("TTL is negative", "TTL %s is negative", ttl)
	}
	if ttl == 0 {
		ttl = i.defaultTTL
	}
	return now.Add(ttl).Truncate(tokenTimeResolution), nil
}

// checkLifetime refuses a capability that would expire no later than it is
// issued: a TTL ending within the second leaves a token whose whole second
// has already ended, valid only by leeway. Delegate needs no such check: a
// parent's expiry is a whole second, and one already reached is refused.
func checkLifetime(c Capability) error {
	if !c.ExpiresAt.After(c.IssuedAt) {
		return refuseRequestf("the capability would expire no later than it is issued; a token's times are whole seconds", "the capability would expire at %s, no later than it is issued: a token's times are whole seconds", c.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

// tokenTimeResolution is what a token's times carry: JWT NumericDates are
// whole seconds. The issuer records each time as the token carries it —
// issued and expiring rounded down, valid from rounded up — so the record
// and the token never disagree, and no time leaves the issuer earlier than
// the token allows or later than it ends.
const tokenTimeResolution = time.Second

// setNotBefore applies a requested not-before time, refusing one at or after
// the expiry: such a capability could never be used.
func setNotBefore(c *Capability, nbf time.Time) error {
	if nbf.IsZero() {
		return nil
	}
	nbf = nbf.UTC()
	if t := nbf.Truncate(tokenTimeResolution); !t.Equal(nbf) {
		nbf = t.Add(tokenTimeResolution) // up: never valid before it was asked to be
	}
	if !nbf.Before(c.ExpiresAt) {
		return refuseRequestf("NotBefore is not before ExpiresAt", "NotBefore %s is not before ExpiresAt %s", nbf, c.ExpiresAt)
	}
	c.NotBefore = nbf
	return nil
}

// validateAudience requires a non-empty audience of non-empty entries.
func validateAudience(aud []string) error {
	if len(aud) == 0 {
		return refuseRequest("non-empty Audience required")
	}
	if slices.Contains(aud, "") {
		return refuseRequest("Audience contains an empty entry")
	}
	return nil
}

// DelegateRequest narrows from a parent capability the caller already
// holds. The issuer enforces narrowing (Narrows) before persisting so a
// runtime widening attempt fails before any token is emitted.
type DelegateRequest struct {
	// Parent is the capability the child narrows, as the verifier accepted
	// it: only Verifier.Verify and Authorize make one.
	Parent VerifiedCapability
	// ID is the id the child takes, as IssueRequest.ID: named, a repeat of
	// the request returns the child on record and mints no other. It needs
	// the same of the store.
	ID uuid.UUID
	// Subject is who the child authorises; its TenantID defaults to the
	// parent's.
	Subject Principal
	// Audience defaults to the parent's, and must be a subset of it.
	Audience []string
	// Caveats are the child's; see InheritCaveats. A Budget naming no
	// UnitCode takes the parent's.
	Caveats Caveats
	// InheritCaveats copies the parent's caveats verbatim and ignores
	// Caveats. It must be asked for: Caveats with no Ops is refused, never
	// read as "inherit", which would replace every other field the caller
	// set — a budget of 2 would become the parent's 25 without a word.
	InheritCaveats bool
	// TTL defaults to IssuerConfig.DefaultTTL, and is cut so the child
	// expires no later than the parent. Negative is refused.
	TTL time.Duration
	// NotBefore is raised, when earlier, to the parent's start: its
	// NotBefore, else its IssuedAt.
	NotBefore time.Time
	// ConfirmationJKT binds the child to a key — typically the sub-agent's.
	// Empty keeps the parent's binding, if it has one: a bound parent's
	// child is always bound.
	ConfirmationJKT string
	// ClientID is the OAuth client the child is granted to. Empty: the
	// parent's.
	ClientID string
}

// Delegate mints a child capability narrower than the supplied parent, which
// the verifier accepted (VerifiedCapability), so its caveats are the ones its
// token carries. It does not trust it to be current, though: a parent that
// has expired (ErrExpired), or that the store reports revoked, itself or any
// ancestor (ErrRevoked), delegates nothing; a lookup that fails is
// ErrRevocationUnavailable. Nor does a Biscuit copy
// (VerifiedCapability.FromBiscuit), which is ErrInvalidRequest, as
// Issuer.Biscuit answers it — its holder attenuates it instead. The zero
// Parent, and a parent another issuer named, are ErrInvalidRequest: this
// issuer's store holds no record of the latter, so revoking it there would
// never reach the child. A child
// that would have more than MaxDelegationDepth ancestors is
// ErrDelegationDepthExceeded (403), refused by Store.Insert before it is on
// record; the parent stays valid. A parent whose caveats do not allow
// OpShare — the right to delegate — is ErrOpNotAllowed: delegating is the
// share operation, and a capability granted without it may not have the
// issuer mint a new principal any part of it. A repeat naming
// DelegateRequest.ID is answered as Issue answers one.
//
// A child is metered under its parent: every request and charge the child
// makes also counts against the parent and each ancestor (meter), so one
// request of the child is one more on the parent's counter as well, and a
// parent's limits bound everything delegated from it.
func (i *Issuer) Delegate(ctx context.Context, req DelegateRequest) (IssueResult, error) {
	start := time.Now()
	res, err := result(i.delegate(ctx, req))
	if err != nil {
		i.refused(ctx, IssuerOperationDelegate, start, req.Parent.c.ID, err,
			logsafe.String(logKeySubject, req.Subject.Subject))
		return IssueResult{}, err
	}
	i.issued(ctx, IssuerOperationDelegate, start, res.Capability)
	return res, nil
}

// delegate is Delegate, returning the capability and its token apart.
func (i *Issuer) delegate(ctx context.Context, req DelegateRequest) (Capability, string, error) {
	parent := req.Parent.c
	if err := i.checkDelegable(req.Parent); err != nil {
		return Capability{}, "", err
	}
	if err := i.checkRequestedID(req.ID); err != nil {
		return Capability{}, "", err
	}
	req, err := childRequest(req, parent)
	if err != nil {
		return Capability{}, "", err
	}
	if err := i.checkLive(ctx, parent, i.clock(), "delegate from parent"); err != nil {
		return Capability{}, "", err
	}
	// A delegation is requested by whoever holds the parent — that is not a
	// caller-supplied fact, it is what delegation means, so it is derived
	// rather than accepted as an argument.
	// Insert refuses a child past MaxDelegationDepth, so nothing is asked of
	// the store after it.
	return i.signAndRecord(ctx, recording{
		id: req.ID, what: "delegation",
		issuance: InsertRequest{IssuedBy: parent.Subject},
		mintAt:   func(now time.Time) (Capability, error) { return i.child(req, parent, now) },
	})
}

// checkDelegable refuses a parent this issuer delegates nothing from: one
// the verifier did not accept, a Biscuit copy, another issuer's, or one
// whose caveats do not allow OpShare.
func (i *Issuer) checkDelegable(p VerifiedCapability) error {
	parent := p.c
	switch {
	case parent.ID == uuid.Nil():
		return refuseRequest("Delegate requires a Parent the verifier accepted")
	case p.fromBiscuit || len(p.copies) > 0:
		// A Biscuit copy delegates nothing: the child would be an ordinary
		// token of the capability, which neither RevokeBiscuit of the copy
		// reaches nor the copy's own counters bound. Its holder attenuates
		// it instead.
		return refuseRequest("parent is a Biscuit copy; attenuate it instead")
	case parent.Issuer != i.issuerName:
		return refuseRequestf("the parent was issued by another issuer", "parent %s was issued by %q, not %q", parent.ID, parent.Issuer, i.issuerName)
	case !slices.Contains(parent.Caveats.Ops, OpShare):
		return fmt.Errorf("%w: parent %s does not allow %q", ErrOpNotAllowed, parent.ID, OpShare)
	}
	return nil
}

// childRequest is req with what it leaves out taken from parent — the
// tenant, the audience, the caveats when inherited, the budget's unit —
// refused when the child it asks for is malformed.
func childRequest(req DelegateRequest, parent Capability) (DelegateRequest, error) {
	if req.Subject.TenantID == uuid.Nil() {
		req.Subject.TenantID = parent.Subject.TenantID
	}
	if req.Subject.Subject == "" {
		return req, refuseRequest("Delegate requires Subject.Subject (RFC 9068 sub)")
	}
	if err := req.Subject.Validate(); err != nil {
		return req, err
	}
	if err := checkChildRun(req.Subject.Agent, parentRunOf(parent.Subject)); err != nil {
		return req, err
	}
	if len(req.Audience) == 0 {
		req.Audience = append([]string(nil), parent.Audience...)
	}
	if req.InheritCaveats {
		req.Caveats = parent.Caveats
	}
	// A child counts in its parent's unit; one that names none takes it,
	// before its caveats are validated against it.
	if req.Caveats.Budget.UnitCode == "" {
		req.Caveats.Budget.UnitCode = parent.Caveats.Budget.UnitCode
	}
	return req, validateTerms(req.Audience, req.Caveats, req.ConfirmationJKT)
}

// checkChildRun refuses a child agent whose runs contradict its parent's
// run: a parent run other than it, or the parent's own run as its run.
func checkChildRun(a *AgentPrincipal, parentRun uuid.UUID) error {
	if a == nil {
		return nil
	}
	if a.ParentRunID != uuid.Nil() && a.ParentRunID != parentRun {
		return refuseRequestf("Subject.Agent.ParentRunID is not the parent's RunID", "Subject.Agent.ParentRunID %s is not the parent's RunID %s", a.ParentRunID, parentRun)
	}
	// A child run is another run than the one it was delegated from: the
	// same id would make the run its own parent in an audit's run graph.
	if parentRun != uuid.Nil() && a.RunID == parentRun {
		return refuseRequestf("Subject.Agent.RunID is the parent's own run", "Subject.Agent.RunID %s is the parent's own run", a.RunID)
	}
	return nil
}

// checkLive refuses deriving anything from c, as what names the derivation
// ("delegate from parent", "biscuit of"), once c has expired at now or is
// revoked.
func (i *Issuer) checkLive(ctx context.Context, c Capability, now time.Time, what string) error {
	if !now.Before(c.ExpiresAt) {
		return errs.Errorf("limes: %s %s: %w", what, c.ID, ErrExpired)
	}
	revoked, err := i.store.IsRevoked(ctx, c.ID)
	if err != nil {
		return revocationLookupFailed(fmt.Sprintf("%s %s: revocation lookup", what, c.ID), err)
	}
	if revoked {
		return errs.Errorf("limes: %s %s: %w", what, c.ID, ErrRevoked)
	}
	return nil
}

// child mints the capability req asks for under parent, issued at now:
// ending no later than parent, taking what it leaves out from parent,
// starting no earlier, and refused when it does not narrow it (Narrows).
func (i *Issuer) child(req DelegateRequest, parent Capability, now time.Time) (Capability, error) {
	expires, err := i.expiry(now, req.TTL)
	if err != nil {
		return Capability{}, err
	}
	if expires.After(parent.ExpiresAt) {
		expires = parent.ExpiresAt
	}
	onBehalfOf, prior := actingOf(parent)
	child := i.mint(grantTerms{
		ID: req.ID, Subject: req.Subject, Audience: req.Audience, Caveats: req.Caveats,
		ConfirmationJKT: req.ConfirmationJKT, IssuedAt: now, ExpiresAt: expires, ParentID: parent.ID,
		ClientID: req.ClientID, OnBehalfOf: &onBehalfOf, PriorActors: prior,
	})
	inheritFrom(&child, parent)
	if err := setNotBefore(&child, childNotBefore(req.NotBefore, now, parent)); err != nil {
		return Capability{}, err
	}
	if err := Narrows(parent, child); err != nil {
		return Capability{}, err
	}
	return child, nil
}

// inheritFrom gives child what it does not name from parent: its key
// binding, its client, and, for an agent, the run it was delegated from.
func inheritFrom(child *Capability, parent Capability) {
	if child.ConfirmationJKT == "" {
		child.ConfirmationJKT = parent.ConfirmationJKT
	}
	if child.ClientID == "" {
		child.ClientID = parent.ClientID
	}
	// The run a child agent was delegated from is the parent's, taken from
	// the token the verifier accepted rather than on the caller's word.
	parentRun := parentRunOf(parent.Subject)
	if child.Subject.Type == PrincipalTypeAgent && parentRun != uuid.Nil() {
		if child.Subject.Agent == nil {
			child.Subject.Agent = &AgentPrincipal{}
		}
		child.Subject.Agent.ParentRunID = parentRun
	}
}

// childNotBefore is the not-before of a child asked to start at requested:
// a child starts no earlier than its parent, as it ends no later. The parent
// may start after now — a not-before ahead, or an issuer replica whose clock
// runs ahead of this one — and the child then waits for it.
func childNotBefore(requested, now time.Time, parent Capability) time.Time {
	start := requested
	if start.IsZero() {
		start = now.Truncate(tokenTimeResolution) // as IssuedAt records it
	}
	if ps := validFrom(parent); start.Before(ps) {
		return ps
	}
	return requested
}

// actingOf is who a child of parent acts for, and through: the principal its
// parent acts for, with the parent's holder the nearest prior actor, or, when
// the parent acts for itself, its holder, with none prior. Derived, never
// asked for: a child acts for whoever its parent's authority came from.
func actingOf(parent Capability) (Principal, []string) {
	if parent.OnBehalfOf == nil {
		return parent.Subject.clone(), nil
	}
	return parent.OnBehalfOf.clone(), append([]string{parent.Subject.Subject}, parent.PriorActors...)
}

// GenerateKey makes a fresh Ed25519 signing key under the kid jwks.KeyID
// derives for it. It lives only as long as the process unless saved.
func GenerateKey() (SigningKey, error) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return SigningKey{}, errs.Errorf("limes: generate key: %w", err)
	}
	key := SigningKey{KeyID: jwks.KeyID(pub), Private: SealKey(priv)}
	// SealKey keeps a copy; the key is held there alone.
	clear(priv)
	return key, nil
}

// validateThumbprint accepts "" (unbound) or a base64url SHA-256 thumbprint.
// A malformed binding could match no key, minting a capability nobody can use.
func validateThumbprint(jkt string) error {
	if jkt != "" && !dpop.IsThumbprint(jkt) {
		return refuseRequestf("ConfirmationJKT is not a base64url SHA-256 thumbprint", "ConfirmationJKT %q is not a base64url SHA-256 thumbprint", jkt)
	}
	return nil
}
