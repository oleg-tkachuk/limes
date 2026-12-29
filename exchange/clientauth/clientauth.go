// Package clientauth authenticates the clients of the exchange's endpoints
// by private_key_jwt: a JWT the client signs with its own key (RFC 7523
// §2.2), held to RFC 10070's audience rule: the method
// exchange.AuthMethodPrivateKeyJWT names. Authenticator.Authenticate is a
// HandlerConfig.Authenticate and an IntrospectionConfig.Authenticate. Like
// exchange/jwtverify, it is a package of its own so that package exchange
// links no JOSE library (docs/adr/0010-exchange-jose-subpackage.md).
package clientauth

import (
	"context"
	"crypto"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/exchange"
	"github.com/oleg-tkachuk/limes/exchange/internal/jose"
	"github.com/oleg-tkachuk/limes/internal/errs"
)

// The names private_key_jwt goes by on the wire.
const (
	// AssertionTypeJWTBearer is the client_assertion_type of a JWT client
	// assertion (RFC 7523 §2.2).
	AssertionTypeJWTBearer = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" //nolint:gosec // G101: a registered URN, no credential
	// TypeClientAuthentication is the explicit typ of a client
	// authentication JWT, and TypeClientAuthenticationMedia its media type
	// (RFC 10070).
	TypeClientAuthentication      = "client-authentication+jwt"
	TypeClientAuthenticationMedia = "application/client-authentication+jwt"
	// typeJWT is the generic typ most JOSE libraries set (RFC 7519 §5.1).
	typeJWT = "JWT"
)

// The form parameters a client assertion is sent in (RFC 7521 §4.2).
const (
	paramAssertion     = "client_assertion"
	paramAssertionType = "client_assertion_type"
	paramClientID      = "client_id"
)

// The claims an assertion must carry (RFC 7523 §3).
const (
	claimIssuer   = "iss"
	claimSubject  = "sub"
	claimAudience = "aud"
	claimExpiry   = "exp"
	claimJWTID    = "jti"
)

// replayNamespace prefixes an assertion's entry in the replay cache, its
// key and its holder alike: an assertion and a DPoP proof are never the
// same id, and a client's assertions take a share of their own, apart from
// its proofs', in a cache the two share.
const replayNamespace = "client-assertion:"

// DefaultMaxAge is how long after it was issued an assertion is accepted
// when the config names no MaxAge: long enough for a request in flight, and
// short enough that the replay cache holds its jti briefly.
const DefaultMaxAge = 5 * time.Minute

// maxDuration is the longest time.Duration: MaxAge and ClockSkew, added
// for an assertion without an iat, must sum within it.
const maxDuration = time.Duration(math.MaxInt64)

// acceptedTypes are the typ values an assertion may carry, compared without
// regard to case: none, the generic one, or the explicit type. A JWT typed
// as anything else — an access token, a DPoP proof — is not presented as a
// client assertion. RFC 10070 recommends against refusing an untyped one.
var acceptedTypes = []string{"", typeJWT, TypeClientAuthentication, TypeClientAuthenticationMedia}

// RegisteredClient is what the consumer's registry holds of a client.
type RegisteredClient struct {
	// Client is what the endpoint is told of the client once it is
	// authenticated. Its ID is the client_id the assertion names.
	Client exchange.Client
	// JWKS is the client's public keys, a JWK Set document (RFC 7517 §5):
	// the jwks of its registration (RFC 7591 §2). An assertion naming a kid
	// is checked under that key; one naming none, under the set's only key.
	JWKS []byte
}

// Config configures an Authenticator.
type Config struct {
	// Issuer is the authorization server's issuer identifier, an https URL
	// without a query or fragment (RFC 8414 §2): an assertion's aud must be
	// it, and nothing else (RFC 10070). Required.
	Issuer string
	// Clients looks a client up by its client_id: found is false for one the
	// registry does not hold, which is refused as not authenticated. An
	// error is the registry's failure, answered as the server's. Required.
	Clients func(ctx context.Context, clientID string) (c RegisteredClient, found bool, err error)
	// Replay refuses an assertion's jti seen before. It may be the cache a
	// dpop.Verifier uses: an assertion's entries are kept apart from proofs',
	// each client holding a share of its own for them. An entry lives
	// dpop.ReplayClockSkew past the last instant the assertion is accepted,
	// MaxAge, the skew and that margin at most, so a client's share must
	// hold its peak requests over that time: the default
	// dpop.DefaultReplayEntriesPerHolder over DefaultMaxAge is some three a
	// second. A client past it is answered 429
	// temporarily_unavailable (Authenticate wraps dpop.ErrReplayQuota).
	// A dpop.MemoryReplayCache shared with a dpop.Verifier must also have
	// MaxEntries for every client's assertions, each held some five times
	// as long as a proof by default: full, it refuses proofs and
	// assertions alike. A cache of its own keeps the two apart.
	// Required: without it a captured assertion is good until it expires.
	Replay dpop.ReplayCache
	// Algorithms are the JWS algorithms accepted, each named once. Empty:
	// every asymmetric one exchange/jwtverify accepts
	// (jwtverify.DefaultAlgorithms), which are the only ones a config may
	// name.
	Algorithms []string
	// MaxAge bounds how long after its iat an assertion is accepted, and,
	// for one without an iat, how far ahead its exp may be. Zero:
	// DefaultMaxAge; negative is refused.
	MaxAge time.Duration
	// ClockSkew is how far exp, nbf and iat may be off the clock: the
	// client's clock is not the server's. Zero: limes.DefaultLeeway;
	// negative is refused.
	ClockSkew time.Duration
	// Now is the clock. Nil: time.Now.
	Now func() time.Time
}

// Authenticator authenticates clients by private_key_jwt.
type Authenticator struct {
	cfg Config
}

// New builds an Authenticator, refusing with limes.ErrInvalidConfig a
// config with an issuer that is no issuer identifier, no client lookup, no
// replay cache, an algorithm that is not asymmetric or is named twice, a
// negative MaxAge or ClockSkew, or the two summing past the longest
// time.Duration.
func New(cfg Config) (*Authenticator, error) {
	if _, err := exchange.AuthorizationServerMetadataURL(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("clientauth: Config.Issuer: %w", err)
	}
	if cfg.Clients == nil {
		return nil, fmt.Errorf("%w: clientauth: Config.Clients required", limes.ErrInvalidConfig)
	}
	if cfg.Replay == nil {
		return nil, fmt.Errorf("%w: clientauth: Config.Replay required", limes.ErrInvalidConfig)
	}
	supported := jose.Algorithms()
	if len(cfg.Algorithms) == 0 {
		cfg.Algorithms = supported
	}
	for i, alg := range cfg.Algorithms {
		if !slices.Contains(supported, alg) {
			return nil, fmt.Errorf("%w: clientauth: Config.Algorithms names %q, which is not one of %q", limes.ErrInvalidConfig, alg, supported)
		}
		// SigningAlgorithms advertises them as they are: each once.
		if slices.Contains(cfg.Algorithms[:i], alg) {
			return nil, fmt.Errorf("%w: clientauth: Config.Algorithms names %q twice", limes.ErrInvalidConfig, alg)
		}
	}
	switch {
	case cfg.MaxAge < 0:
		return nil, fmt.Errorf("%w: clientauth: Config.MaxAge %s is negative", limes.ErrInvalidConfig, cfg.MaxAge)
	case cfg.MaxAge == 0:
		cfg.MaxAge = DefaultMaxAge
	}
	switch {
	case cfg.ClockSkew < 0:
		return nil, fmt.Errorf("%w: clientauth: Config.ClockSkew %s is negative", limes.ErrInvalidConfig, cfg.ClockSkew)
	case cfg.ClockSkew == 0:
		cfg.ClockSkew = limes.DefaultLeeway
	}
	if cfg.MaxAge > maxDuration-cfg.ClockSkew {
		return nil, fmt.Errorf("%w: clientauth: Config.MaxAge %s and ClockSkew %s sum past the longest duration", limes.ErrInvalidConfig, cfg.MaxAge, cfg.ClockSkew)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.Algorithms = slices.Clone(cfg.Algorithms)
	return &Authenticator{cfg: cfg}, nil
}

// SigningAlgorithms are the algorithms an assertion may be signed with, for
// AuthorizationServerMetadata.TokenEndpointAuthSigningAlgValuesSupported.
// Each call returns a fresh slice.
func (a *Authenticator) SigningAlgorithms() []string { return slices.Clone(a.cfg.Algorithms) }

// Authenticate authenticates the client of r by the JWT in its
// client_assertion form parameter (RFC 7523 §2.2), reading r.PostForm as the
// exchange's endpoints leave it, bounded. The assertion is refused unless:
// it is the only method the request uses, with no Authorization header; its
// typ is none, JWT or the explicit type; it is signed with an accepted
// algorithm by a key of the client its iss names; its iss and sub are that
// client_id, and so is a client_id parameter sent beside it; its aud is the
// issuer alone; it is unexpired and within MaxAge; and its jti is new. A
// refusal is exchange.ErrInvalidClient, which says nothing of the check that
// failed; a client past its share of the replay cache, dpop.ErrReplayQuota;
// the registry or the replay cache failing, exchange.ErrServerError, or
// exchange.ErrTemporarilyUnavailable when it is an outage
// (limes.CategoryUnavailable).
func (a *Authenticator) Authenticate(r *http.Request) (exchange.Client, error) {
	assertion, formClientID, err := assertionOf(r)
	if err != nil {
		return exchange.Client{}, err
	}
	headers, payload, err := jose.ParseCompact(assertion, exchange.ErrInvalidClient)
	if err != nil {
		return exchange.Client{}, err
	}
	alg, err := a.checkHeader(headers)
	if err != nil {
		return exchange.Client{}, err
	}
	clientID, err := claimedClient(payload, formClientID)
	if err != nil {
		return exchange.Client{}, err
	}
	ctx := r.Context()
	registered, err := a.lookUp(ctx, clientID)
	if err != nil {
		return exchange.Client{}, err
	}
	key, err := keyOf(registered, headers, alg, clientID)
	if err != nil {
		return exchange.Client{}, err
	}
	tok, err := a.verify(ctx, assertion, alg, key, clientID)
	if err != nil {
		return exchange.Client{}, err
	}
	if err := a.recordOnce(ctx, tok, key, clientID); err != nil {
		return exchange.Client{}, err
	}
	return registered.Client, nil
}

// assertionOf is r's client assertion, and the client_id sent beside it,
// if any.
func assertionOf(r *http.Request) (assertion, clientID string, err error) {
	if r.PostForm == nil {
		if err := r.ParseForm(); err != nil {
			return "", "", errs.Errorf("%w: clientauth: read the form: %w", exchange.ErrInvalidClient, err)
		}
	}
	if r.Header.Get("Authorization") != "" {
		// RFC 6749 §2.3: a client uses one authentication method per request.
		return "", "", fmt.Errorf("%w: clientauth: a client assertion beside an Authorization header", exchange.ErrInvalidClient)
	}
	form := r.PostForm
	for _, name := range []string{paramAssertion, paramAssertionType, paramClientID} {
		if len(form[name]) > 1 {
			return "", "", fmt.Errorf("%w: clientauth: %s sent %d times", exchange.ErrInvalidClient, name, len(form[name]))
		}
	}
	if typ := form.Get(paramAssertionType); typ != AssertionTypeJWTBearer {
		return "", "", fmt.Errorf("%w: clientauth: %s %q is not %q", exchange.ErrInvalidClient, paramAssertionType, typ, AssertionTypeJWTBearer)
	}
	assertion = form.Get(paramAssertion)
	if assertion == "" {
		return "", "", fmt.Errorf("%w: clientauth: no %s", exchange.ErrInvalidClient, paramAssertion)
	}
	return assertion, form.Get(paramClientID), nil
}

// checkHeader refuses an assertion typed as another kind of JWT, or signed
// with an algorithm not accepted, and returns its algorithm.
func (a *Authenticator) checkHeader(headers jws.Headers) (jwa.SignatureAlgorithm, error) {
	typ, _ := headers.Type()
	if !slices.ContainsFunc(acceptedTypes, func(t string) bool { return strings.EqualFold(t, typ) }) {
		return jwa.SignatureAlgorithm{}, fmt.Errorf("%w: clientauth: typ %q is not a client assertion's", exchange.ErrInvalidClient, typ)
	}
	alg, _ := headers.Algorithm()
	if !slices.Contains(a.cfg.Algorithms, alg.String()) {
		return jwa.SignatureAlgorithm{}, fmt.Errorf("%w: clientauth: alg %q is not one of %q", exchange.ErrInvalidClient, alg, a.cfg.Algorithms)
	}
	return alg, nil
}

// claimedClient is the client_id the unverified payload's iss names, which
// picks the keys the signature is checked under; verify holds iss, and sub,
// to it once the signature is. A client_id sent beside the assertion must
// be the same.
func claimedClient(payload []byte, formClientID string) (string, error) {
	var claims struct {
		Issuer string `json:"iss"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || strings.TrimSpace(claims.Issuer) == "" {
		return "", fmt.Errorf("%w: clientauth: the assertion names no client in %s", exchange.ErrInvalidClient, claimIssuer)
	}
	if formClientID != "" && formClientID != claims.Issuer {
		return "", fmt.Errorf("%w: clientauth: %s %q is not the assertion's %s %q", exchange.ErrInvalidClient, paramClientID, formClientID, claimIssuer, claims.Issuer)
	}
	return claims.Issuer, nil
}

// failure is the sentinel err, the registry's or the replay cache's failure,
// is answered as.
func failure(err error) error {
	if category, _ := limes.CategoryOf(err); category == limes.CategoryUnavailable {
		return exchange.ErrTemporarilyUnavailable
	}
	return exchange.ErrServerError
}

// lookUp is the registered client clientID, refused when the registry
// holds none.
func (a *Authenticator) lookUp(ctx context.Context, clientID string) (RegisteredClient, error) {
	registered, found, err := a.cfg.Clients(ctx, clientID)
	switch {
	case err != nil:
		return RegisteredClient{}, errs.Errorf("%w: clientauth: look up client %q: %w", failure(err), clientID, err)
	case !found:
		return RegisteredClient{}, fmt.Errorf("%w: clientauth: client %q is not registered", exchange.ErrInvalidClient, clientID)
	case registered.Client.ID != clientID:
		return RegisteredClient{}, fmt.Errorf("%w: clientauth: the lookup of client %q returned client %q", exchange.ErrServerError, clientID, registered.Client.ID)
	}
	return registered, nil
}

// keyOf is the client's key the assertion is checked under: the one its
// kid names, or the only one of a set when it names none.
func keyOf(registered RegisteredClient, headers jws.Headers, alg jwa.SignatureAlgorithm, clientID string) (jwk.Key, error) {
	set, err := jwk.Parse(registered.JWKS)
	if err != nil {
		return nil, errs.Errorf("%w: clientauth: client %q's keys: %w", exchange.ErrServerError, clientID, err)
	}
	kid, _ := headers.KeyID()
	if kid != "" || set.Len() != 1 {
		return jose.KeyFor(set, kid, alg, exchange.ErrInvalidClient)
	}
	key, _ := set.Key(0)
	if err := jose.CheckKey(key, kid, alg, exchange.ErrInvalidClient); err != nil {
		return nil, err
	}
	return key, nil
}

// verify checks the assertion's signature under key, its iss and sub
// against clientID, its times, and that its aud is the issuer alone.
func (a *Authenticator) verify(ctx context.Context, assertion string, alg jwa.SignatureAlgorithm, key jwk.Key, clientID string) (jwt.Token, error) {
	opts := []jwt.ParseOption{
		jwt.WithContext(ctx), jwt.WithKey(alg, key),
		jwt.WithIssuer(clientID), jwt.WithSubject(clientID),
		jwt.WithClock(jwt.ClockFunc(a.cfg.Now)), jwt.WithAcceptableSkew(a.cfg.ClockSkew),
		// A string claim given as null is refused, not read as "".
		jwt.WithStrictStringClaims(true),
		// Times compared to the instant, whatever jwt.Settings another
		// package gives the process.
		jwt.WithTruncation(0),
	}
	for _, claim := range []string{claimIssuer, claimSubject, claimAudience, claimExpiry, claimJWTID} {
		opts = append(opts, jwt.WithRequiredClaim(claim))
	}
	tok, err := jwt.ParseString(assertion, opts...)
	if err != nil {
		return nil, errs.Errorf("%w: clientauth: client %q's assertion: %w", exchange.ErrInvalidClient, clientID, err)
	}
	// RFC 10070: the issuer identifier as the sole audience, compared as
	// strings — never the token endpoint's URL, nor a list naming another.
	if aud, _ := tok.Audience(); len(aud) != 1 || aud[0] != a.cfg.Issuer {
		return nil, fmt.Errorf("%w: clientauth: client %q's assertion has aud %q, not %q alone", exchange.ErrInvalidClient, clientID, aud, a.cfg.Issuer)
	}
	if jti, _ := tok.JwtID(); strings.TrimSpace(jti) == "" || len(jti) > dpop.MaxJTIBytes {
		return nil, fmt.Errorf("%w: clientauth: client %q's assertion has a jti that is empty or over %d bytes", exchange.ErrInvalidClient, clientID, dpop.MaxJTIBytes)
	}
	return tok, nil
}

// recordOnce refuses an assertion older than MaxAge or seen before, and
// records its jti for as long as any verifier whose clock agrees within
// dpop.ReplayClockSkew could otherwise accept it.
func (a *Authenticator) recordOnce(ctx context.Context, tok jwt.Token, key jwk.Key, clientID string) error {
	until, err := a.acceptedUntil(tok, clientID)
	if err != nil {
		return err
	}
	thumbprint, err := key.Thumbprint(crypto.SHA256)
	if err != nil {
		return errs.Errorf("%w: clientauth: thumbprint client %q's key: %w", exchange.ErrServerError, clientID, err)
	}
	jti, _ := tok.JwtID()
	seen, err := a.cfg.Replay.Seen(ctx, dpop.ReplayEntry{
		JKT:    replayNamespace + base64.RawURLEncoding.EncodeToString(thumbprint),
		JTI:    jti,
		Holder: replayNamespace + clientID,
		// ExpiresAt bounds how long the entry holds its share: ReplayClockSkew
		// past the last instant the assertion is accepted, as the cache's
		// contract asks, so a cache that drops it by a clock running ahead
		// cannot let it through again while it is still accepted.
		ExpiresAt: until.Add(dpop.ReplayClockSkew),
	})
	switch {
	case errors.Is(err, dpop.ErrReplayQuota):
		// The client is authenticated, but past its share: told to retry
		// later (429), not that its credentials are wrong.
		return errs.Errorf("clientauth: client %q's assertion not recorded: %w", clientID, err)
	case err != nil:
		return errs.Errorf("%w: clientauth: record client %q's assertion: %w", failure(err), clientID, err)
	case seen:
		return fmt.Errorf("%w: clientauth: client %q's assertion %q was used before", exchange.ErrInvalidClient, clientID, jti)
	}
	return nil
}

// acceptedUntil is the last instant the assertion is accepted: at exp, or
// MaxAge after its iat when that is sooner, the clock skew allowed beyond.
// One issued longer than MaxAge ago, or without an iat and expiring further
// ahead than MaxAge, is refused.
func (a *Authenticator) acceptedUntil(tok jwt.Token, clientID string) (time.Time, error) {
	now, skew, maxAge := a.cfg.Now(), a.cfg.ClockSkew, a.cfg.MaxAge
	exp, _ := tok.Expiration()
	iat, hasIAT := tok.IssuedAt()
	if !hasIAT {
		if exp.After(now.Add(maxAge + skew)) {
			return time.Time{}, fmt.Errorf("%w: clientauth: client %q's assertion has no iat and expires further ahead than %s", exchange.ErrInvalidClient, clientID, maxAge)
		}
		return exp.Add(skew), nil
	}
	stale := iat.Add(maxAge)
	if now.After(stale.Add(skew)) {
		return time.Time{}, fmt.Errorf("%w: clientauth: client %q's assertion was issued more than %s ago", exchange.ErrInvalidClient, clientID, maxAge)
	}
	if exp.Before(stale) {
		stale = exp
	}
	return stale.Add(skew), nil
}
