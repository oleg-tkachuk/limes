package clientauth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"

	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/exchange"
)

const (
	// testIssuer is the authorization server's issuer identifier.
	testIssuer = "https://as.example.com"
	// testTokenEndpoint is its token endpoint, which an assertion must not
	// name as its audience.
	testTokenEndpoint = testIssuer + "/token"
	// testClientID is the registered client's id.
	testClientID = "https://client.example.com"
	// testKID names the client's key.
	testKID = "client-key-1"
	// testJTI is an assertion's id.
	testJTI = "assertion-1"
	// testLifetime is how long an assertion lives, iat to exp.
	testLifetime = time.Minute
	// formContentType is a token request's media type.
	formContentType = "application/x-www-form-urlencoded"
)

// testNow is the tests' fixed clock.
var testNow = time.Date(2026, time.March, 2, 9, 0, 0, 0, time.UTC)

func testClock() time.Time { return testNow }

// testClient is the registered client as the endpoint is told of it.
var testClient = exchange.Client{ID: testClientID, SubjectAudiences: []string{testClientID}}

// clientKey is a client's Ed25519 key pair, and its public key as a JWK
// Set document.
type clientKey struct {
	private jwk.Key
	jwks    []byte
}

// newClientKey is a fresh key pair, its public JWK named kid when kid is
// not empty.
func newClientKey(t *testing.T, kid string) clientKey {
	t.Helper()
	_, raw, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	private, err := jwk.Import[jwk.Key](raw)
	if err != nil {
		t.Fatal(err)
	}
	public, err := private.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if kid != "" {
		if err := public.Set(jwk.KeyIDKey, kid); err != nil {
			t.Fatal(err)
		}
	}
	set := jwk.NewSet()
	if err := set.AddKey(public); err != nil {
		t.Fatal(err)
	}
	doc, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return clientKey{private: private, jwks: doc}
}

// claims are an assertion's claims, valid for testClientID at testNow.
func claims() map[string]any {
	return map[string]any{
		claimIssuer: testClientID, claimSubject: testClientID, claimAudience: testIssuer,
		"iat": testNow.Unix(), claimExpiry: testNow.Add(testLifetime).Unix(), claimJWTID: testJTI,
	}
}

// signed is c signed with key under alg, with header members headers.
func signed(t *testing.T, key jwk.Key, alg jwa.SignatureAlgorithm, headers map[string]any, c map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	h := jws.NewHeaders()
	for name, value := range headers {
		if err := h.Set(name, value); err != nil {
			t.Fatal(err)
		}
	}
	token, err := jws.Sign(payload, jws.WithKey(alg, key, jws.WithProtectedHeaders(h)))
	if err != nil {
		t.Fatal(err)
	}
	return string(token)
}

// form is a request form carrying assertion as a client assertion.
func form(assertion string) url.Values {
	return url.Values{paramAssertionType: {AssertionTypeJWTBearer}, paramAssertion: {assertion}}
}

// request is a POST of f to the token endpoint, its form parsed as the
// exchange's endpoints parse it.
func request(t *testing.T, f url.Values) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, testTokenEndpoint, strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", formContentType)
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	return r
}

// recordingCache is a ReplayCache over a MemoryReplayCache that keeps each
// entry asked about, or fails with err when it is set.
type recordingCache struct {
	inner   dpop.ReplayCache
	entries []dpop.ReplayEntry
	err     error
}

func (c *recordingCache) Seen(ctx context.Context, e dpop.ReplayEntry) (bool, error) {
	c.entries = append(c.entries, e)
	if c.err != nil {
		return false, c.err
	}
	return c.inner.Seen(ctx, e)
}

// fixture is an Authenticator over one registered client.
type fixture struct {
	key    clientKey
	cache  *recordingCache
	auth   *Authenticator
	lookup func(ctx context.Context, clientID string) (RegisteredClient, bool, error)
}

// newFixture is an Authenticator registering testClientID with a key named
// testKID; edit, when set, changes its config first.
func newFixture(t *testing.T, edit func(*Config)) *fixture {
	t.Helper()
	f := &fixture{key: newClientKey(t, testKID)}
	inner, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{Now: testClock})
	if err != nil {
		t.Fatal(err)
	}
	f.cache = &recordingCache{inner: inner}
	f.lookup = func(_ context.Context, clientID string) (RegisteredClient, bool, error) {
		if clientID != testClientID {
			return RegisteredClient{}, false, nil
		}
		return RegisteredClient{Client: testClient, JWKS: f.key.jwks}, true, nil
	}
	cfg := Config{
		Issuer: testIssuer, Replay: f.cache, Now: testClock,
		Clients: func(ctx context.Context, id string) (RegisteredClient, bool, error) { return f.lookup(ctx, id) },
	}
	if edit != nil {
		edit(&cfg)
	}
	if f.auth, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	return f
}

// assertion is c signed by the fixture's client key, its kid named.
func (f *fixture) assertion(t *testing.T, c map[string]any) string {
	t.Helper()
	return signed(t, f.key.private, jwa.EdDSAEd25519(), map[string]any{jws.KeyIDKey: testKID}, c)
}

// wantRefused checks err refuses the client as not authenticated, and as
// nothing else the endpoints answer otherwise.
func wantRefused(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, exchange.ErrInvalidClient) {
		t.Fatalf("err = %v, want ErrInvalidClient", err)
	}
	for _, other := range []error{exchange.ErrInvalidGrant, exchange.ErrServerError, dpop.ErrReplayQuota} {
		if errors.Is(err, other) {
			t.Errorf("err = %v is also %v", err, other)
		}
	}
}
