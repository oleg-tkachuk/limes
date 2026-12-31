package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/internal/errcode"
	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
	"github.com/oleg-tkachuk/limes/internal/storable"
)

// The refusals of an exchange, one per RFC 6749 §5.2 error (and RFC 8707's
// invalid_target, RFC 9396's invalid_authorization_details) the token
// endpoint answers with. A Policy refuses with ErrInvalidGrant,
// ErrInvalidTarget, ErrInvalidScope or ErrInvalidAuthorizationDetails; any
// other error it returns is the server's, answered as such. Each carries
// its limes.Code, the status of its problem, a title and its
// limes.Category, and is registered with limes as the package initialises,
// so limes.CodeOf, CategoryOf and ProblemOf answer it as the endpoint
// does, ahead of any limes error it wraps, and limes.Codes lists it: a code
// added here needs no release of limes.
var (
	// ErrInvalidRequest is a request missing a parameter or malformed.
	ErrInvalidRequest error = &codedError{"exchange: invalid request", limes.CodeInvalidRequest, http.StatusBadRequest, "The request is invalid", limes.CategoryInvalid}
	// ErrInvalidClient is a client the endpoint could not authenticate.
	ErrInvalidClient error = &codedError{"exchange: client not authenticated", limes.CodeInvalidClient, http.StatusUnauthorized, "The client is not authenticated", limes.CategoryUnauthenticated}
	// ErrUnauthorizedClient is a client the endpoint authenticated that may
	// not use it. HandlerConfig.Authenticate and
	// IntrospectionConfig.Authenticate return it, wrapped or not, to refuse
	// such a client.
	ErrUnauthorizedClient error = &codedError{"exchange: client not authorized to exchange", limes.CodeUnauthorizedClient, http.StatusBadRequest, "The client may not exchange tokens", limes.CategoryDenied}
	// ErrServerError is the server failing to decide on a request: its
	// client store unreachable, the issuer or a store failing, the policy
	// erring. HandlerConfig.Authenticate and
	// IntrospectionConfig.Authenticate return it, wrapped or not, so that
	// the endpoint answers 500 server_error, logged at ERROR, rather than
	// tell the client its credentials are wrong (RFC 6749 §5.2). Every
	// error Exchange and Narrow return that is no refusal wraps it, the
	// cause kept in its chain.
	ErrServerError error = &codedError{"exchange: server error", limes.CodeServerError, http.StatusInternalServerError, "The server could not decide on the request", limes.CategoryInternal}
	// ErrTemporarilyUnavailable is an ErrServerError that passes on its own:
	// a dependency — the identity provider's keys, the revocation status, a
	// store — did not answer. The endpoint answers it 503
	// temporarily_unavailable (RFC 6749 §4.1.2.1) with a Retry-After, but
	// for limes.ErrOutcomeUnknown, whose write may have been applied. It is
	// what an ErrServerError whose chain holds an error of
	// limes.CategoryUnavailable is answered as, and what Exchange and Narrow
	// return for one.
	ErrTemporarilyUnavailable error = &outageError{&codedError{"exchange: a dependency is unavailable", limes.CodeTemporarilyUnavailable, http.StatusServiceUnavailable, "The server cannot decide on the request now", limes.CategoryUnavailable}}
	// ErrInvalidGrant is a subject token refused: not genuine, expired, or
	// not one the client may present.
	ErrInvalidGrant error = &codedError{"exchange: subject token refused", limes.CodeInvalidGrant, http.StatusBadRequest, "The subject token was refused", limes.CategoryUnauthenticated}
	// ErrInvalidTarget is a resource or audience the exchange will not
	// issue for.
	ErrInvalidTarget error = &codedError{"exchange: target refused", limes.CodeInvalidTarget, http.StatusBadRequest, "The resource or audience was refused", limes.CategoryDenied}
	// ErrTargetExchanged is an ErrInvalidTarget of its own: under
	// Config.Exchanges' one capability per subject token, a token
	// exchanged already for other resources or audiences, whose capability
	// a second exchange cannot widen or narrow. The client is told so
	// rather than the target refused, and exchanges the token for its first
	// targets, or another token.
	ErrTargetExchanged = fmt.Errorf("%w: the subject token was exchanged already for other targets", ErrInvalidTarget)
	// ErrInvalidScope is a scope the exchange will not grant.
	ErrInvalidScope error = &codedError{"exchange: scope refused", limes.CodeInvalidScope, http.StatusBadRequest, "The scope was refused", limes.CategoryDenied}
	// ErrInvalidAuthorizationDetails is authorization_details the exchange
	// will not grant: malformed, or of a type or content it does not
	// understand (RFC 9396 §5).
	ErrInvalidAuthorizationDetails error = &codedError{"exchange: authorization details refused", limes.CodeInvalidAuthorizationDetails, http.StatusBadRequest, "The authorization details were refused", limes.CategoryDenied}
	// ErrUnsupportedGrantType is a token request for another grant.
	ErrUnsupportedGrantType error = &codedError{"exchange: grant type unsupported", limes.CodeUnsupportedGrantType, http.StatusBadRequest, "The grant type is not supported", limes.CategoryInvalid}
)

// codedSentinels are the sentinels that carry their answer, registered with
// limes: ErrTargetExchanged is an ErrInvalidTarget, answered as it is.
var codedSentinels = []error{
	ErrInvalidRequest, ErrInvalidClient, ErrUnauthorizedClient, ErrServerError, ErrTemporarilyUnavailable, ErrInvalidGrant,
	ErrInvalidTarget, ErrInvalidScope, ErrInvalidAuthorizationDetails, ErrUnsupportedGrantType,
}

// The sentinels' codes, registered so limes answers them by code alone.
func init() {
	for _, err := range codedSentinels {
		if answered := errcode.Answered(nil); errors.As(err, &answered) {
			errcode.Register(errcode.ComponentExchange, answered)
		}
	}
}

// codedError is a sentinel that carries its limes answer (errcode.Answered):
// its code, the HTTP status and title of its problem, and its category.
type codedError struct {
	msg      string
	code     limes.Code
	status   int
	title    string
	category limes.Category
}

func (e *codedError) Error() string { return e.msg }

// LimesErrorCode is the sentinel's code, which limes answers it by.
func (e *codedError) LimesErrorCode() string { return string(e.code) }

// LimesErrorStatus is the HTTP status of the sentinel's problem: the one
// the token endpoint answers it with.
func (e *codedError) LimesErrorStatus() int { return e.status }

// LimesErrorTitle is the title of the sentinel's problem.
func (e *codedError) LimesErrorTitle() string { return e.title }

// LimesErrorCategory is the sentinel's limes.Category.
func (e *codedError) LimesErrorCategory() string { return string(e.category) }

var _ errcode.Answered = (*codedError)(nil)

// outageError is a codedError in ErrServerError's family.
type outageError struct{ *codedError }

func (e *outageError) Is(target error) bool { return target == ErrServerError }

// errPolicy is a policy that asked for more than the request allows: the
// server's fault, never the client's.
var errPolicy = fmt.Errorf("%w: exchange: the policy's issue request exceeds the exchange", ErrServerError)

// Client is the client asking for the exchange, as the token endpoint
// authenticated it, or as an in-process caller names itself.
type Client struct {
	// ID identifies the client: in logs, and as its share of the DPoP
	// replay cache. Required.
	ID string
	// SubjectAudiences are the audiences a subject token the client presents
	// may be issued for: a token is accepted only when its aud names one of
	// them, so a client presents only a token issued to itself. Required.
	SubjectAudiences []string
}

// Request is an exchange: the subject token, and what is asked for in
// exchange (RFC 8693 §2.1).
type Request struct {
	Client Client
	// SubjectToken is the token exchanged. Required.
	SubjectToken string
	// Resources are the RFC 8707 resources, and Audiences the RFC 8693
	// audiences, the capability is asked for. At least one of either; the
	// capability's audience is drawn from them. Each resource is an
	// absolute URI without a fragment, else refused with ErrInvalidTarget.
	Resources, Audiences []string
	// Scopes are the scopes asked for.
	Scopes []string
	// AuthorizationDetails is the RFC 9396 authorization_details, a JSON
	// array as sent; nil for none. The policy reads it.
	AuthorizationDetails json.RawMessage
	// DPoP is the request's proof of possession, binding the capability to
	// its key (RFC 9449 §5); a zero Proof issues a bearer capability.
	DPoP dpop.Proof
}

// Grant is what a Policy decides on: a verified subject, its client, and
// what is asked for.
type Grant struct {
	Subject              Subject
	Client               Client
	Resources, Audiences []string
	Scopes               []string
	AuthorizationDetails json.RawMessage
}

// Decision is what a Policy grants: the capability to issue, and the scopes
// granted.
type Decision struct {
	// Issue is the capability to issue, held to the grant as Policy says.
	// Leave its ID zero: a repeated exchange is Config.Exchanges's to
	// recognise, and its lifetime follows what the subject token has left.
	Issue limes.IssueRequest
	// Scopes are the scopes granted, each one the grant asked for: the
	// token response states them as its scope (RFC 6749 §5.1, RFC 8693
	// §2.2.1). Empty grants none: a policy granting every scope asked sets
	// Scopes to Grant.Scopes. A grant that asked for scopes and is granted
	// none is refused with ErrInvalidScope, since a response without scope
	// would state every scope asked. A scope not asked for is the policy's
	// fault, answered as the server's failure. A scope named twice is
	// stated once.
	Scopes []string
}

// Policy turns a grant into the capability to issue and the scopes granted,
// or refuses it with ErrInvalidGrant, ErrInvalidTarget, ErrInvalidScope or
// ErrInvalidAuthorizationDetails. It refuses authorization_details of a
// type it does not understand (RFC 9396 §5). In its Decision.Issue,
// Audience must be drawn from the grant's resources and audiences, or be
// empty to take them all; ConfirmationJKT must be empty, the Exchanger
// setting it from the proof; SubjectIssuer, when set, must be the subject
// token's issuer, and OnBehalfOf, when set, must name its subject; an
// empty SubjectIssuer, Session or ClientID takes the subject token's. TTL,
// the Issuer's default when zero (limes.Issuer.DefaultTTL; the subject
// token's remaining lifetime under Config.Exchanges), is capped at the
// subject token's remaining lifetime. A Decision.Issue breaking these is
// the policy's fault, answered as the server's failure. Nothing is granted
// that the policy did not choose: there is no default policy. A subject
// token may be exchanged again and again until it expires, each exchange
// issuing a capability of its own, with ceilings of its own, unless
// Config.Exchanges issues one capability per subject token: a policy that
// grants a budget per user, not per exchange, keys it on Grant.Subject
// (its Issuer and Subject). Set both ceilings explicitly: Caveats.Requests
// to a Max or Unlimited, since Issue refuses a capability no request can
// use and the exchange answers that as the server's failure;
// Caveats.Budget to what it may spend, the zero budget being none.
type Policy func(ctx context.Context, g Grant) (Decision, error)

// Result is an exchange's capability.
type Result struct {
	Capability limes.Capability
	Token      string
	// Scopes are the scopes the policy granted (Decision.Scopes), each
	// once: the token response's scope. Under
	// Config.Exchanges they are this exchange's policy's answer, a
	// reissued capability's among them.
	Scopes []string
	// TokenType is how the capability is presented: TokenTypeDPoP when bound
	// to a key, else TokenTypeBearer (RFC 9449 §5, RFC 6750).
	TokenType string
	// Reissued reports that the capability is the one an earlier exchange
	// of the same subject token issued (Config.Exchanges).
	Reissued bool
}

// The token types of an exchange's response.
const (
	TokenTypeBearer = "Bearer"
	TokenTypeDPoP   = "DPoP"
	// IssuedTokenTypeCapability is the issued_token_type of a limes
	// capability (RFC 8693 §3): a URI of this module's own.
	IssuedTokenTypeCapability = "https://github.com/oleg-tkachuk/limes/exchange#capability" //nolint:gosec // G101: a token type URI, not a credential
)

// minTTL is the shortest lifetime an issued capability may have: Issue
// counts lifetimes in whole seconds.
const minTTL = time.Second

// Config configures an Exchanger.
type Config struct {
	// Issuer issues the capabilities. Required. No request to a token
	// endpoint names a tenant, so a store that scopes its rows by tenant
	// must record each capability in its own: with pgstore, give the
	// Issuer pgstore.ScopedIssuance(store).
	Issuer *limes.Issuer
	// Subjects verifies subject tokens. Required.
	Subjects SubjectVerifier
	// Policy decides what each grant issues. Required.
	Policy Policy
	// DPoP checks proofs of possession; nil refuses every request with one.
	DPoP *dpop.Verifier
	// Capabilities verifies a capability given as the subject token, to
	// narrow (Narrow); nil narrows none. CapabilityAudience is the audience
	// such a capability must name: the exchange's own. NarrowPolicy decides
	// each narrowing. All three, or none. A bound capability's proof is
	// checked by Capabilities' own DPoP verifier: give it the nonces of DPoP,
	// so a nonce this endpoint hands out is one that verifier takes.
	Capabilities       *limes.Verifier
	CapabilityAudience string
	NarrowPolicy       NarrowPolicy
	// Exchanges, when set, makes the Exchanger issue one capability per
	// subject token, by its issuer and jti within the tenant the policy
	// names (docs/adr/0009-one-capability-per-subject-token.md): the first
	// exchange issues and records it; every later one, from any replica,
	// hands the same capability back, its token signed again from the
	// record (limes.Issuer.Reissue), so its ceilings are counted once. In
	// this mode a subject token without a jti is refused; an exchange of a
	// capability revoked or expired is refused, never issued anew; one with
	// a proof by another key than the capability is bound to, or none for a
	// bound one, or one for a bearer one, is refused; so is one whose policy
	// names another holder (Subject, OnBehalfOf, ClientID) or grants less
	// than the capability's caveats allow; all with ErrInvalidGrant. One
	// whose audience, as the policy draws it from the targets, is not the
	// capability's is refused with ErrTargetExchanged.
	// A policy that names no TTL gets the subject token's remaining
	// lifetime, not the Issuer's default. The policy still runs on every
	// exchange: it names the tenant, and may refuse. Give each exchange of one
	// token the same ceilings: a policy that grants what is left of a budget
	// refuses the capability it granted before. Nil: every exchange issues a
	// capability of its own. The Issuer's store must read records back
	// (limes.RecordReader), as every limes.Store does.
	Exchanges limes.ExchangeStore
	// Now is the clock. Nil: time.Now.
	Now func() time.Time
	// Logger logs every exchange and refusal. Nil: slog.Default().
	Logger *slog.Logger
}

// Exchanger exchanges subject tokens for capabilities.
type Exchanger struct {
	cfg Config
}

// NewExchanger builds an Exchanger, refusing a config without an issuer, a
// subject verifier or a policy.
func NewExchanger(cfg Config) (*Exchanger, error) {
	switch {
	case cfg.Issuer == nil:
		return nil, fmt.Errorf("%w: exchange: Config.Issuer required", limes.ErrInvalidConfig)
	case cfg.Subjects == nil:
		return nil, fmt.Errorf("%w: exchange: Config.Subjects required", limes.ErrInvalidConfig)
	case cfg.Policy == nil:
		return nil, fmt.Errorf("%w: exchange: Config.Policy required", limes.ErrInvalidConfig)
	case (cfg.Capabilities != nil) != (cfg.CapabilityAudience != "") || (cfg.Capabilities != nil) != (cfg.NarrowPolicy != nil):
		return nil, fmt.Errorf("%w: exchange: Config.Capabilities, CapabilityAudience and NarrowPolicy go together", limes.ErrInvalidConfig)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Exchanger{cfg: cfg}, nil
}

// Exchange exchanges req's subject token for a capability: it verifies the
// token and that the client may present it, checks the proof of possession,
// asks the policy, holds the policy's answer to the request, records the
// proof and issues. A refusal is one of the errors above, or a dpop error
// for the proof; every exchange and refusal is logged.
func (e *Exchanger) Exchange(ctx context.Context, req Request) (Result, error) {
	res, subject, err := e.exchange(ctx, req)
	err = serverError(err)
	log := e.cfg.Logger.With(logsafe.String("client", req.Client.ID))
	if subject.Subject != "" {
		log = log.With(logsafe.String("subject_issuer", subject.Issuer), logsafe.String("subject", subject.Subject))
	}
	if err != nil {
		level := slog.LevelWarn
		if !isRefusal(err) {
			level = slog.LevelError
		}
		log.Log(ctx, level, "exchange refused", logsafe.Error("error", err))
		return Result{}, err
	}
	log.InfoContext(ctx, "exchange granted",
		slog.String("capability", res.Capability.ID.String()),
		slog.Any("audience", res.Capability.Audience), //nolint:forbidigo // the audiences the policy granted
		slog.String("token_type", res.TokenType),
		slog.Bool("reissued", res.Reissued),
		slog.Time("expires_at", res.Capability.ExpiresAt))
	return res, nil
}

// exchange is Exchange, and the subject once verified, for the log.
func (e *Exchanger) exchange(ctx context.Context, req Request) (Result, Subject, error) {
	if err := checkExchangeRequest(req); err != nil {
		return Result{}, Subject{}, err
	}
	subject, remaining, err := e.verifySubject(ctx, req)
	if err != nil {
		return Result{}, subject, err
	}
	if e.cfg.Exchanges != nil && subject.ID == "" {
		return Result{}, subject, fmt.Errorf("%w: no jti, and each subject token is exchanged for one capability", ErrInvalidGrant)
	}
	checked, bound, err := e.checkProof(ctx, req, subject)
	if err != nil {
		return Result{}, subject, err
	}
	issue, scopes, err := e.grant(ctx, req, subject, remaining)
	if err != nil {
		return Result{}, subject, err
	}
	res, err := e.mint(ctx, subject, checked, bound, issue)
	if err != nil {
		return Result{}, subject, err
	}
	res.Scopes = scopes
	return res, subject, nil
}

// mint issues the capability issue asks for, or under Config.Exchanges
// hands back the one an earlier exchange of the subject token issued, bound
// to checked's key when bound.
func (e *Exchanger) mint(ctx context.Context, subject Subject, checked dpop.CheckedProof, bound bool, issue limes.IssueRequest) (Result, error) {
	if bound {
		issue.ConfirmationJKT = checked.JKT()
	}
	key := limes.ExchangeKey{TenantID: issue.Subject.TenantID, Issuer: subject.Issuer, TokenID: subject.ID}
	if e.cfg.Exchanges != nil {
		res, found, err := e.exchangedBefore(ctx, key, issue)
		if err != nil || found {
			if err == nil && bound {
				err = e.cfg.DPoP.Record(ctx, checked)
			}
			return res, err
		}
	}
	if bound {
		// Recorded only now, once everything else passed, and before the
		// capability exists: a replayed proof never mints one.
		if err := e.cfg.DPoP.Record(ctx, checked); err != nil {
			return Result{}, err
		}
	}
	minted, err := e.cfg.Issuer.Issue(ctx, issue)
	if err != nil {
		return Result{}, fmt.Errorf("exchange: issue: %w", err)
	}
	if e.cfg.Exchanges == nil {
		return resultOf(minted), nil
	}
	return e.claim(ctx, key, subject.ExpiresAt, issue, minted)
}

// exchangedBefore is the capability an earlier exchange of the subject
// token issued under key, reissued, with found true; found is false when
// there is none.
func (e *Exchanger) exchangedBefore(ctx context.Context, key limes.ExchangeKey, issue limes.IssueRequest) (Result, bool, error) {
	id, err := e.cfg.Exchanges.ExchangedFor(ctx, key)
	if errors.Is(err, limes.ErrNotFound) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, fmt.Errorf("exchange: the earlier exchange of the subject token: %w", err)
	}
	res, err := e.reissue(ctx, id, issue)
	return res, true, err
}

// claim records minted as the capability of key, whose subject token
// expires at tokenExpiresAt. When another exchange of
// the same subject token claimed key first, its capability is reissued and
// minted is left to expire: its token never left this process, so nothing
// can present it.
func (e *Exchanger) claim(ctx context.Context, key limes.ExchangeKey, tokenExpiresAt time.Time, issue limes.IssueRequest, minted limes.IssueResult) (Result, error) {
	recorded, claimed, err := e.cfg.Exchanges.ClaimExchange(ctx, limes.ClaimExchangeRequest{Key: key, TokenExpiresAt: tokenExpiresAt, CapabilityID: minted.Capability.ID})
	if err != nil {
		return Result{}, fmt.Errorf("exchange: record the exchange of the subject token: %w", err)
	}
	if claimed {
		return resultOf(minted), nil
	}
	e.cfg.Logger.InfoContext(ctx, "exchange lost a race for its subject token; the capability it issued is left to expire unused",
		slog.String("capability", minted.Capability.ID.String()), slog.String("winner", recorded.String()))
	return e.reissue(ctx, recorded, issue)
}

// reissue hands back the capability id an earlier exchange issued, held to
// this exchange: live, bound to the key this request proves, if any, for
// this exchange's audience, and within what its policy grants
// (withinDecision).
func (e *Exchanger) reissue(ctx context.Context, id uuid.UUID, issue limes.IssueRequest) (Result, error) {
	again, err := e.cfg.Issuer.Reissue(ctx, id)
	switch {
	// Not on record: Purge took the capability the subject token was
	// exchanged for, its token still presentable; it is not issued anew.
	case errors.Is(err, limes.ErrRevoked), errors.Is(err, limes.ErrExpired), errors.Is(err, limes.ErrNotFound):
		return Result{}, errs.Errorf("%w: the subject token's capability is no longer live: %w", ErrInvalidGrant, err)
	case err != nil:
		return Result{}, fmt.Errorf("exchange: reissue: %w", err)
	}
	c := again.Capability
	if c.ConfirmationJKT != issue.ConfirmationJKT {
		return Result{}, fmt.Errorf("%w: the subject token's capability is bound to another key than this request proves, or to none", ErrInvalidGrant)
	}
	if !slices.Equal(sortedCopy(c.Audience), sortedCopy(issue.Audience)) {
		return Result{}, fmt.Errorf("%w: its capability is for %q, not %q", ErrTargetExchanged, c.Audience, issue.Audience)
	}
	if err := withinDecision(c, issue); err != nil {
		return Result{}, err
	}
	res := resultOf(again)
	res.Reissued = true
	return res, nil
}

// withinDecision refuses c, on record for a subject token, when it is
// another holder's than issue names or allows more than issue does: the
// policy answers each exchange, and what it granted another client, for
// other scopes or before it changed is not what it grants now. A capability
// that allows less is handed back as it is. An agent's run and model are not
// compared, since a policy may name a new run each time.
func withinDecision(c limes.Capability, issue limes.IssueRequest) error {
	if c.ClientID != issue.ClientID || !samePrincipal(&c.Subject, &issue.Subject) || !samePrincipal(c.OnBehalfOf, issue.OnBehalfOf) {
		return fmt.Errorf("%w: the subject token's capability is another holder's than the policy names", ErrInvalidGrant)
	}
	granted := c
	granted.Caveats = issue.Caveats
	if err := limes.Narrows(granted, c); err != nil {
		return errs.Errorf("%w: the subject token's capability allows more than the policy grants: %w", ErrInvalidGrant, err)
	}
	return nil
}

// samePrincipal reports whether a and b are one subject of one tenant, or
// both none.
func samePrincipal(a, b *limes.Principal) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.TenantID == b.TenantID && a.Subject == b.Subject
}

// sortedCopy is s sorted, s left as it is.
func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

// checkExchangeRequest refuses an exchange without a client that may present
// subject tokens, without a subject token, or asking for no target.
func checkExchangeRequest(req Request) error {
	switch {
	case req.Client.ID == "" || len(req.Client.SubjectAudiences) == 0:
		return fmt.Errorf("%w: a client with an id and the audiences it may present", ErrInvalidClient)
	case req.SubjectToken == "":
		return fmt.Errorf("%w: subject_token required", ErrInvalidRequest)
	}
	return requireTarget(req.Resources, req.Audiences)
}

// requireTarget refuses a request asking for neither a resource nor an
// audience, since a capability is for somewhere, or for a resource that is
// no absolute URI without a fragment (checkResources).
func requireTarget(resources, audiences []string) error {
	if len(resources) == 0 && len(audiences) == 0 {
		return fmt.Errorf("%w: a resource or an audience required", ErrInvalidTarget)
	}
	return checkResources(resources)
}

// checkResources refuses a resource that is no absolute URI without a
// fragment (RFC 8707 §2): the token endpoint and an in-process caller of
// Exchange or Narrow alike. An empty fragment counts, though url.Parse
// drops it.
func checkResources(resources []string) error {
	for _, resource := range resources {
		u, err := url.Parse(resource)
		if err != nil || !u.IsAbs() || u.Fragment != "" || strings.Contains(resource, fragmentSeparator) {
			return fmt.Errorf("%w: %s %q is not an absolute URI without a fragment", ErrInvalidTarget, paramResource, resource)
		}
	}
	return nil
}

// fragmentSeparator begins a URI's fragment (RFC 3986 §3.5).
const fragmentSeparator = "#"

// verifySubject verifies req's subject token, and returns it with the time
// it has left, refusing one issued for another client or about to expire.
func (e *Exchanger) verifySubject(ctx context.Context, req Request) (Subject, time.Duration, error) {
	subject, err := e.cfg.Subjects.VerifySubject(ctx, req.SubjectToken)
	if err != nil {
		if !errors.Is(err, ErrInvalidGrant) {
			return Subject{}, 0, fmt.Errorf("exchange: verify subject token: %w", err)
		}
		return Subject{}, 0, err
	}
	// Refused here, before anything is claimed or minted: the token's
	// issuer, id and subject are what an exchange and its capability keep.
	if !storable.Text(append([]string{subject.Issuer, subject.Subject, subject.ClientID, subject.ID, subject.JKT, subject.SessionID}, subject.Audience...)...) {
		return Subject{}, 0, fmt.Errorf("%w: the subject token carries text that is not valid UTF-8 or holds a NUL", ErrInvalidGrant)
	}
	if !slices.ContainsFunc(subject.Audience, func(aud string) bool { return slices.Contains(req.Client.SubjectAudiences, aud) }) {
		return subject, 0, fmt.Errorf("%w: issued for %q, not for the client", ErrInvalidGrant, subject.Audience)
	}
	remaining := subject.ExpiresAt.Sub(e.cfg.Now()).Truncate(time.Second)
	if remaining < minTTL {
		return subject, 0, fmt.Errorf("%w: expires within %s", ErrInvalidGrant, minTTL)
	}
	return subject, remaining, nil
}

// grant is the issue request the policy makes of req, and the scopes it
// grants, held to the exchange: its targets and scopes, the subject token's
// client and subject, and a lifetime within the subject token's remaining.
func (e *Exchanger) grant(ctx context.Context, req Request, subject Subject, remaining time.Duration) (limes.IssueRequest, []string, error) {
	decision, err := e.cfg.Policy(ctx, Grant{
		Subject: subject, Client: req.Client, Resources: slices.Clone(req.Resources), Audiences: slices.Clone(req.Audiences),
		Scopes: slices.Clone(req.Scopes), AuthorizationDetails: slices.Clone(req.AuthorizationDetails),
	})
	if err != nil {
		return limes.IssueRequest{}, nil, err
	}
	scopes, err := holdScopes(decision.Scopes, req.Scopes)
	if err != nil {
		return limes.IssueRequest{}, nil, err
	}
	issue, err := e.holdIssue(decision.Issue, req, subject, remaining)
	if err != nil {
		return limes.IssueRequest{}, nil, err
	}
	return issue, scopes, nil
}

// holdScopes is the scopes a policy granted, each once in the order first
// named: refused with ErrInvalidScope when scopes were asked and none
// granted, and the policy's fault when it grants a scope not asked for.
func holdScopes(granted, asked []string) ([]string, error) {
	var held []string
	for _, scope := range granted {
		if !slices.Contains(asked, scope) {
			return nil, fmt.Errorf("%w: scope %q was not asked for", errPolicy, scope)
		}
		if !slices.Contains(held, scope) {
			held = append(held, scope)
		}
	}
	if len(held) == 0 && len(asked) > 0 {
		return nil, fmt.Errorf("%w: none of the scopes asked was granted", ErrInvalidScope)
	}
	return held, nil
}

// holdIssue is issue, a policy's, held to the exchange: its targets, the
// subject token's client and subject, and a lifetime within the subject
// token's remaining.
func (e *Exchanger) holdIssue(issue limes.IssueRequest, req Request, subject Subject, remaining time.Duration) (limes.IssueRequest, error) {
	var err error
	if issue.Audience, err = holdPolicy(issue.Audience, issue.ConfirmationJKT, targetsOf(req.Resources, req.Audiences)); err != nil {
		return limes.IssueRequest{}, err
	}
	// The identity provider's session is the capability's, unless the
	// policy names another, so ending the session revokes it.
	if issue.Session == "" {
		issue.Session = subject.SessionID
	}
	// The identity provider that issued the subject token is the one its
	// client and session were named by: recorded with them, so a bulk
	// revocation tells two providers' alike-named ones apart. A policy
	// naming another would record a provider that issued nothing here.
	switch issue.SubjectIssuer {
	case "":
		issue.SubjectIssuer = subject.Issuer
	case subject.Issuer:
	default:
		return limes.IssueRequest{}, fmt.Errorf("%w: it names subject issuer %q, not the subject token's %q", errPolicy, issue.SubjectIssuer, subject.Issuer)
	}
	// The client the identity provider issued the subject token to is the
	// capability's, unless the policy names another.
	if issue.ClientID == "" {
		issue.ClientID = subject.ClientID
	}
	// A capability acting on behalf of another acts for the subject token's
	// subject alone: naming anyone else would have the exchange speak for
	// someone who presented nothing.
	if issue.OnBehalfOf != nil && issue.OnBehalfOf.Subject != subject.Subject {
		return limes.IssueRequest{}, fmt.Errorf("%w: it acts on behalf of %q, not the subject token's %q", errPolicy, issue.OnBehalfOf.Subject, subject.Subject)
	}
	if issue.TTL == 0 {
		// The issuer's default, named here so it is capped below as a
		// policy's own lifetime is.
		issue.TTL = e.cfg.Issuer.DefaultTTL()
		if e.cfg.Exchanges != nil {
			// One capability per subject token: one shorter than the token
			// would leave the rest of its life refused.
			issue.TTL = remaining
		}
	}
	issue.TTL = min(issue.TTL, remaining)
	return issue, nil
}

// targetsOf is what a request asks for: its resources, then its audiences.
func targetsOf(resources, audiences []string) []string {
	return append(slices.Clone(resources), audiences...)
}

// holdPolicy is the audience a policy asked for, targets when it asked for
// none, refused when it reaches past targets or binds the capability itself,
// which only the request's proof may.
func holdPolicy(audience []string, jkt string, targets []string) ([]string, error) {
	if len(audience) == 0 {
		audience = targets
	}
	for _, aud := range audience {
		if !slices.Contains(targets, aud) {
			return nil, fmt.Errorf("%w: audience %q was not asked for", errPolicy, aud)
		}
	}
	if jkt != "" {
		return nil, fmt.Errorf("%w: it binds the capability itself", errPolicy)
	}
	return audience, nil
}

// resultOf is the answer for a minted capability: a DPoP token when it is
// bound to a key, a bearer token otherwise.
func resultOf(minted limes.IssueResult) Result {
	tokenType := TokenTypeBearer
	if minted.Capability.ConfirmationJKT != "" {
		tokenType = TokenTypeDPoP
	}
	return Result{Capability: minted.Capability, Token: minted.Token, TokenType: tokenType}
}

// checkProof checks req's proof of possession, if it has one, as a token
// request's; a subject token bound to a key needs a proof by that key.
// bound reports whether the capability is to be bound to checked's key.
func (e *Exchanger) checkProof(ctx context.Context, req Request, subject Subject) (checked dpop.CheckedProof, bound bool, err error) {
	if req.DPoP.JWT == "" {
		if subject.JKT != "" {
			return dpop.CheckedProof{}, false, fmt.Errorf("%w: the subject token is bound to a key", dpop.ErrRequired)
		}
		return dpop.CheckedProof{}, false, nil
	}
	if e.cfg.DPoP == nil {
		return dpop.CheckedProof{}, false, fmt.Errorf("%w: this endpoint binds no capability to a key", dpop.ErrInvalid)
	}
	checked, err = e.cfg.DPoP.CheckTokenRequest(ctx, dpop.TokenRequest{Proof: req.DPoP, Holder: replayHolder(req.Client)})
	if err != nil {
		return dpop.CheckedProof{}, false, err
	}
	if subject.JKT != "" && checked.JKT() != subject.JKT {
		return dpop.CheckedProof{}, false, fmt.Errorf("%w: the proof is not by the key the subject token is bound to", dpop.ErrInvalid)
	}
	return checked, true, nil
}

// serverError is err as Exchange and Narrow return it: a refusal, or a
// failure already the server's, as it is; any other wrapped, its cause
// kept, so limes.ProblemOf answers it as the endpoint does: an outage in
// ErrTemporarilyUnavailable, 503, and whatever other limes error in
// ErrServerError, 500 — an issue refused for invalid caveats is the policy's
// fault, not the client's.
func serverError(err error) error {
	if err != nil && !isRefusal(err) && !errors.Is(err, ErrTemporarilyUnavailable) && isOutage(err) {
		return errs.Errorf("%w: %w", ErrTemporarilyUnavailable, err)
	}
	if err == nil || isRefusal(err) || errors.Is(err, ErrServerError) {
		return err
	}
	return errs.Errorf("%w: %w", ErrServerError, err)
}

// isOutage reports whether err's chain holds a dependency's failure: the
// keys, the revocation status or a store out of reach, to retry later. The
// chain is walked, as limes.CategoryOf answers the ErrServerError that wraps
// the cause.
func isOutage(err error) bool {
	if category, ok := limes.CategoryOf(err); !ok {
		return false
	} else if category == limes.CategoryUnavailable {
		return true
	}
	switch u := err.(type) { //nolint:errorlint // this node of the tree, which the walk unwraps
	case interface{ Unwrap() error }:
		return isOutage(u.Unwrap())
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(u.Unwrap(), isOutage)
	}
	return false
}

// isRefusal reports whether err is the client's: a refusal rather than the
// server's failure.
func isRefusal(err error) bool {
	for _, refusal := range []error{
		ErrInvalidRequest, ErrInvalidClient, ErrInvalidGrant, ErrInvalidTarget, ErrInvalidScope, ErrInvalidAuthorizationDetails,
		ErrUnsupportedGrantType, ErrUnauthorizedClient,
		dpop.ErrRequired, dpop.ErrInvalid, dpop.ErrReplayed, dpop.ErrReplayQuota, dpop.ErrNonceRequired,
	} {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// clientHolderPrefix starts the replay-cache holder of a client's
// token-request proofs. A resource request's proofs count against the
// capability's id, a UUID, which never starts with it: a client whose id
// spells a capability's shares no replay share with it.
const clientHolderPrefix = "client:"

// replayHolder is the replay-cache holder c's token-request proofs count
// against.
func replayHolder(c Client) string { return clientHolderPrefix + c.ID }
