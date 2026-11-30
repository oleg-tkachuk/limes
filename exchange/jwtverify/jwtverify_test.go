package jwtverify

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oleg-tkachuk/limes/exchange"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"
)

// typJWT is the generic type some identity providers give their access
// tokens instead of RFC 9068's.
const typJWT = "JWT"

func newVerifier(t *testing.T, cfg Config) *Verifier {
	t.Helper()
	v, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// An RFC 9068 access token verifies, and its claims are read as the profile
// defines them.
func TestVerifierReadsAnAccessToken(t *testing.T) {
	p := newIDP(t)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock})
	claims := accessClaims()
	for _, typ := range []string{TypeAccessToken, TypeAccessTokenMedia, "AT+JWT"} {
		s, err := v.VerifySubject(t.Context(), p.sign(t, typ, claims))
		if err != nil {
			t.Fatalf("typ %s: %v", typ, err)
		}
		if s.Issuer != idpIssuer || s.Subject != userSubject || s.ClientID != idpClient || s.ID != claims[claimJWTID] ||
			!slices.Equal(s.Audience, []string{mcpServer}) || !slices.Equal(s.Scopes, []string{"tools:read", "tools:write"}) ||
			!s.ExpiresAt.Equal(testNow.Add(subjectTTL)) || !s.IssuedAt.Equal(testNow) || s.JKT != "" || s.Claims[ClaimClientID] != idpClient {
			t.Errorf("typ %s: subject %+v", typ, s)
		}
	}
}

// Subject.Claims gives the registered claims jwx holds in types of its own
// as plain Go values: aud a []string, exp and iat a time.Time.
func TestVerifierGivesRegisteredClaimsAsGoValues(t *testing.T) {
	p := newIDP(t)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock})
	s, err := v.VerifySubject(t.Context(), p.sign(t, TypeAccessToken, accessClaims()))
	if err != nil {
		t.Fatal(err)
	}
	aud, audOK := s.Claims[jwt.AudienceKey].([]string)
	exp, expOK := s.Claims[jwt.ExpirationKey].(time.Time)
	iat, iatOK := s.Claims[jwt.IssuedAtKey].(time.Time)
	if !audOK || !slices.Equal(aud, []string{mcpServer}) || !expOK || !exp.Equal(testNow.Add(subjectTTL)) || !iatOK || !iat.Equal(testNow) {
		t.Errorf("claims aud %T %v, exp %T %v, iat %T %v; want []string and time.Time", s.Claims[jwt.AudienceKey], aud, s.Claims[jwt.ExpirationKey], exp, s.Claims[jwt.IssuedAtKey], iat)
	}
}

// Whatever RFC 9068 requires of an access token, and the verifier's own
// issuer, keys, types and algorithms, a token lacking is refused — each by
// the check for what it lacks, not by another that happens to refuse it.
func TestVerifierRefusals(t *testing.T) {
	p, other := newIDP(t), newIDP(t)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock})
	claims := accessClaims()
	type refusal struct {
		token string
		// gate reports whether err is the refusal of the check this case
		// is for.
		gate func(err error) bool
	}
	cases := map[string]refusal{
		"typ JWT":                {p.sign(t, typJWT, claims), says("typ ")},
		"no typ":                 {p.sign(t, "", claims), says("typ ")},
		"another issuer":         {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimIssuer: "https://other.example.com"})), is(jwt.InvalidIssuerError{})},
		"expired":                {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimExpiry: testNow.Add(-subjectTTL).Unix()})), is(jwt.TokenExpiredError{})},
		"another key":            {other.sign(t, TypeAccessToken, claims), is(jws.VerifyError())},
		"a binding not DPoP":     {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimCnf: map[string]any{"x5t#S256": "abc"}})), says(claimCnf + " ")},
		"a binding besides DPoP": {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimCnf: map[string]any{cnfJKT: "0ZcOCORZNYy-DWpqq30jZyJGHTN0d2HglBV3uiguA4I", "x5t#S256": "abc"}})), says(claimCnf + " ")},
		"an empty jkt":           {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimCnf: map[string]any{cnfJKT: ""}})), says(claimCnf + " ")},
		"a scope not text":       {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimScope: 1})), says(claimScope + " ")},
		"not a JWS":              {"a.b.c", says("compact JWS")},
		// The issuer check runs before the required claims, and refuses
		// a token without one as not the issuer's.
		"no " + claimIssuer: {p.sign(t, TypeAccessToken, with(claims, map[string]any{claimIssuer: nil})), is(jwt.InvalidIssuerError{})},
	}
	for _, claim := range []string{claimExpiry, claimAudience, claimSubject, ClaimClientID, claimIssuedAt, claimJWTID} {
		cases["no "+claim] = refusal{p.sign(t, TypeAccessToken, with(claims, map[string]any{claim: nil})), missing(claim)}
	}
	for name, c := range cases {
		_, err := v.VerifySubject(t.Context(), c.token)
		if !errors.Is(err, exchange.ErrInvalidGrant) || !c.gate(err) {
			t.Errorf("%s: %v, want exchange.ErrInvalidGrant from its own check", name, err)
		}
	}
}

// is is a gate matching target's kind of error.
func is(target error) func(error) bool {
	return func(err error) bool { return errors.Is(err, target) }
}

// missing is a gate matching jwx's refusal of a token without claim.
func missing(claim string) func(error) bool {
	return func(err error) bool {
		m, ok := errors.AsType[jwt.MissingRequiredClaimError](err)
		return ok && m.Claim == claim
	}
}

// says is a gate matching a refusal of the verifier's own whose message
// names fragment.
func says(fragment string) func(error) bool {
	return func(err error) bool { return err != nil && strings.Contains(err.Error(), fragment) }
}

// The algorithms a verifier accepts are its config's, and only asymmetric
// ones may be named.
func TestVerifierHoldsItsAlgorithms(t *testing.T) {
	p := newIDP(t)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock, Algorithms: []string{jwa.ES256().String()}})
	if _, err := v.VerifySubject(t.Context(), p.sign(t, TypeAccessToken, accessClaims())); !errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("an Ed25519 token at a verifier of ES256 alone: %v", err)
	}
	for _, alg := range []string{jwa.HS256().String(), jwa.NoSignature().String()} {
		if _, err := New(Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Algorithms: []string{alg}}); err == nil {
			t.Errorf("a verifier accepting %s was built", alg)
		}
	}
	for name, cfg := range map[string]Config{"no issuer": {Keys: staticKeys(t, p.keys)}, "no keys": {Issuer: idpIssuer}} {
		if _, err := New(cfg); err == nil {
			t.Errorf("a verifier with %s was built", name)
		}
	}
}

// DefaultAlgorithms returns a fresh slice: a caller that changes it widens
// neither the list the next call returns nor what a config may name. Each
// algorithm on it has the kind of key it verifies with.
func TestDefaultAlgorithmsIsACopy(t *testing.T) {
	p := newIDP(t)
	symmetric := jwa.HS256().String()
	algs := DefaultAlgorithms()
	algs[0] = symmetric
	if slices.Contains(DefaultAlgorithms(), symmetric) {
		t.Errorf("DefaultAlgorithms() = %q after a caller changed its slice", DefaultAlgorithms())
	}
	if _, err := New(Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Algorithms: []string{symmetric}}); err == nil {
		t.Errorf("a verifier accepting %s was built after a caller changed DefaultAlgorithms()", symmetric)
	}
}

// A provider that types its tokens JWT and names the client in azp is read
// once its config says so.
func TestVerifierReadsAProviderOfItsOwn(t *testing.T) {
	p := newIDP(t)
	const azp = "azp"
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock, Types: []string{typJWT}, ClientIDClaim: azp})
	claims := with(accessClaims(), map[string]any{ClaimClientID: nil, azp: idpClient})
	s, err := v.VerifySubject(t.Context(), p.sign(t, typJWT, claims))
	if err != nil || s.ClientID != idpClient {
		t.Errorf("subject %+v, %v", s, err)
	}
}

// A token bound to a DPoP key names it; an ES256 identity provider is read
// like an Ed25519 one.
func TestVerifierReadsTheBindingAndOtherAlgorithms(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := jwk.Import[jwk.Key](key.Public())
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{jwk.KeyIDKey: idpKID, jwk.AlgorithmKey: jwa.ES256()} {
		if err := pub.Set(name, value); err != nil {
			t.Fatal(err)
		}
	}
	set := jwk.NewSet()
	if err := set.AddKey(pub); err != nil {
		t.Fatal(err)
	}
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, set), Now: clock})
	const jkt = "0ZcOCORZNYy-DWpqq30jZyJGHTN0d2HglBV3uiguA4I"
	token := signWith(t, key, jwa.ES256(), TypeAccessToken, with(accessClaims(), map[string]any{claimCnf: map[string]any{cnfJKT: jkt}}))
	s, err := v.VerifySubject(t.Context(), token)
	if err != nil || s.JKT != jkt {
		t.Errorf("subject %+v, %v; want bound to %s", s, err, jkt)
	}
}

// A token's sid is read as the session; one that is not a non-empty string
// is refused rather than dropped, so a session's capabilities are never
// recorded under none.
func TestVerifierReadsTheSession(t *testing.T) {
	p := newIDP(t)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: staticKeys(t, p.keys), Now: clock})
	got, err := v.VerifySubject(t.Context(), p.sign(t, TypeAccessToken, with(accessClaims(), map[string]any{claimSessionID: "sid-1"})))
	if err != nil || got.SessionID != "sid-1" {
		t.Errorf("subject %+v, %v; want session sid-1", got, err)
	}
	if got, err := v.VerifySubject(t.Context(), p.sign(t, TypeAccessToken, accessClaims())); err != nil || got.SessionID != "" {
		t.Errorf("a token without a sid: %+v, %v; want no session", got, err)
	}
	for _, bad := range []any{"", blankClaim, 7} {
		if _, err := v.VerifySubject(t.Context(), p.sign(t, TypeAccessToken, with(accessClaims(), map[string]any{claimSessionID: bad}))); !errors.Is(err, exchange.ErrInvalidGrant) {
			t.Errorf("sid %v: err = %v, want ErrInvalidGrant", bad, err)
		}
	}
}
