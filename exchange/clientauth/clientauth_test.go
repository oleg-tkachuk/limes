package clientauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/exchange"
)

// A valid assertion authenticates its client, and the endpoint is told the
// client the registry holds.
func TestAuthenticateAcceptsAValidAssertion(t *testing.T) {
	f := newFixture(t, nil)
	got, err := f.auth.Authenticate(request(t, form(f.assertion(t, claims()))))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != testClient.ID || len(got.SubjectAudiences) != 1 || got.SubjectAudiences[0] != testClientID {
		t.Errorf("client = %+v, want %+v", got, testClient)
	}
}

// What an assertion may also be, and still authenticate: typed in any of
// the accepted ways, its aud an array of the issuer alone, beside a
// client_id naming the same client, with no iat but expiring soon, or with
// no kid over a set of one key.
func TestAuthenticateAcceptsTheVariants(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers map[string]any
		claims  func(map[string]any)
		form    func(f map[string][]string)
		noKID   bool
	}{
		{name: "typed explicitly", headers: map[string]any{jws.TypeKey: TypeClientAuthentication}},
		{name: "typed by media type", headers: map[string]any{jws.TypeKey: TypeClientAuthenticationMedia}},
		{name: "typed JWT", headers: map[string]any{jws.TypeKey: "jwt"}},
		{name: "aud an array of the issuer", claims: func(c map[string]any) { c[claimAudience] = []string{testIssuer} }},
		{name: "beside its client_id", form: func(f map[string][]string) { f[paramClientID] = []string{testClientID} }},
		{name: "no iat, expiring within MaxAge", claims: func(c map[string]any) { delete(c, "iat") }},
		{name: "no kid, over one key", noKID: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil)
			headers := map[string]any{jws.KeyIDKey: testKID}
			if tc.noKID {
				f.key = newClientKey(t, "")
				headers = map[string]any{}
			}
			maps.Copy(headers, tc.headers)
			c := claims()
			if tc.claims != nil {
				tc.claims(c)
			}
			fm := form(signed(t, f.key.private, jwa.EdDSAEd25519(), headers, c))
			if tc.form != nil {
				tc.form(fm)
			}
			if _, err := f.auth.Authenticate(request(t, fm)); err != nil {
				t.Errorf("err = %v, want the client", err)
			}
		})
	}
}

// Each claim that is not as the client's assertion must have it is refused
// as not authenticated — never as a refused grant.
func TestAuthenticateRefusesTheClaims(t *testing.T) {
	for name, edit := range map[string]func(map[string]any){
		// RFC 10070: the issuer identifier alone.
		"aud the token endpoint":      func(c map[string]any) { c[claimAudience] = testTokenEndpoint },
		"aud naming another as well":  func(c map[string]any) { c[claimAudience] = []string{testIssuer, "https://other.example.com"} },
		"aud the issuer with a slash": func(c map[string]any) { c[claimAudience] = testIssuer + "/" },
		"no aud":                      func(c map[string]any) { delete(c, claimAudience) },
		"sub another client":          func(c map[string]any) { c[claimSubject] = "https://other.example.com" },
		"no sub":                      func(c map[string]any) { delete(c, claimSubject) },
		"iss a client not registered": func(c map[string]any) { c[claimIssuer], c[claimSubject] = "unknown", "unknown" },
		"no iss":                      func(c map[string]any) { delete(c, claimIssuer) },
		"iss null":                    func(c map[string]any) { c[claimIssuer] = nil },
		"expired":                     func(c map[string]any) { c[claimExpiry] = testNow.Add(-time.Hour).Unix() },
		"no exp":                      func(c map[string]any) { delete(c, claimExpiry) },
		"issued longer than MaxAge ago": func(c map[string]any) {
			c["iat"], c[claimExpiry] = testNow.Add(-DefaultMaxAge-limes.DefaultLeeway-time.Second).Unix(), testNow.Add(time.Hour).Unix()
		},
		"no iat, expiring past MaxAge": func(c map[string]any) {
			delete(c, "iat")
			c[claimExpiry] = testNow.Add(DefaultMaxAge + limes.DefaultLeeway + time.Second).Unix()
		},
		"issued in the future": func(c map[string]any) { c["iat"] = testNow.Add(time.Hour).Unix() },
		"not yet valid":        func(c map[string]any) { c["nbf"] = testNow.Add(time.Hour).Unix() },
		"no jti":               func(c map[string]any) { delete(c, claimJWTID) },
		"a blank jti":          func(c map[string]any) { c[claimJWTID] = " " },
		"a jti too long":       func(c map[string]any) { c[claimJWTID] = strings.Repeat("j", dpop.MaxJTIBytes+1) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			c := claims()
			edit(c)
			_, err := f.auth.Authenticate(request(t, form(f.assertion(t, c))))
			wantRefused(t, err)
		})
	}
}

// An assertion signed otherwise than by the client's key, under an accepted
// algorithm, is refused.
func TestAuthenticateRefusesTheSignatures(t *testing.T) {
	f := newFixture(t, nil)
	other := newClientKey(t, testKID)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := jwk.Import[jwk.Key](ec)
	if err != nil {
		t.Fatal(err)
	}
	// The client's public key as an HMAC secret: what alg confusion signs
	// with.
	secret, err := jwk.Import[jwk.Key](f.key.jwks)
	if err != nil {
		t.Fatal(err)
	}
	kid := map[string]any{jws.KeyIDKey: testKID}
	for name, token := range map[string]string{
		"another key, the client's kid":  signed(t, other.private, jwa.EdDSAEd25519(), kid, claims()),
		"an unknown kid":                 signed(t, f.key.private, jwa.EdDSAEd25519(), map[string]any{jws.KeyIDKey: "other"}, claims()),
		"ES256 under the client's kid":   signed(t, ecKey, jwa.ES256(), kid, claims()),
		"HS256 with the public key":      signed(t, secret, jwa.HS256(), kid, claims()),
		"a subject token's typ":          signed(t, f.key.private, jwa.EdDSAEd25519(), map[string]any{jws.KeyIDKey: testKID, jws.TypeKey: "at+jwt"}, claims()),
		"a DPoP proof's typ":             signed(t, f.key.private, jwa.EdDSAEd25519(), map[string]any{jws.KeyIDKey: testKID, jws.TypeKey: "dpop+jwt"}, claims()),
		"unsigned":                       unsigned(t, claims()),
		"not a JWS":                      "not-a-jws",
		"a nested JWS":                   signed(t, f.key.private, jwa.EdDSAEd25519(), kid, map[string]any{"jws": f.assertion(t, claims())}),
		"the client's token, tampered":   tampered(f.assertion(t, claims())),
		"a payload that is no JSON text": signedRaw(t, f.key.private, []byte("not json")),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.auth.Authenticate(request(t, form(token)))
			wantRefused(t, err)
		})
	}
	if len(f.cache.entries) != 0 {
		t.Errorf("the replay cache was asked %d times for assertions no client signed", len(f.cache.entries))
	}
}

// unsigned is c as an unsecured JWT (alg none).
func unsigned(t *testing.T, c map[string]any) string {
	t.Helper()
	header := `{"alg":"none","kid":"` + testKID + `"}`
	body := signedPayloadSegment(t, c)
	return b64(header) + "." + body + "."
}

// tampered is token with its payload's last character changed.
func tampered(token string) string {
	parts := strings.Split(token, ".")
	p := []byte(parts[1])
	if p[len(p)-1] == 'A' {
		p[len(p)-1] = 'B'
	} else {
		p[len(p)-1] = 'A'
	}
	parts[1] = string(p)
	return strings.Join(parts, ".")
}

// signedRaw is payload signed by key, its kid named.
func signedRaw(t *testing.T, key jwk.Key, payload []byte) string {
	t.Helper()
	h := jws.NewHeaders()
	if err := h.Set(jws.KeyIDKey, testKID); err != nil {
		t.Fatal(err)
	}
	token, err := jws.Sign(payload, jws.WithKey(jwa.EdDSAEd25519(), key, jws.WithProtectedHeaders(h)))
	if err != nil {
		t.Fatal(err)
	}
	return string(token)
}

// What the request must be, around the assertion, is refused otherwise.
func TestAuthenticateRefusesTheRequests(t *testing.T) {
	f := newFixture(t, nil)
	good := f.assertion(t, claims())
	for name, tc := range map[string]struct {
		form   map[string][]string
		header string
	}{
		"no assertion":                {form: map[string][]string{paramAssertionType: {AssertionTypeJWTBearer}}},
		"no assertion type":           {form: map[string][]string{paramAssertion: {good}}},
		"another assertion type":      {form: map[string][]string{paramAssertionType: {"urn:ietf:params:oauth:client-assertion-type:saml2-bearer"}, paramAssertion: {good}}},
		"two assertions":              {form: map[string][]string{paramAssertionType: {AssertionTypeJWTBearer}, paramAssertion: {good, good}}},
		"two client ids":              {form: map[string][]string{paramAssertionType: {AssertionTypeJWTBearer}, paramAssertion: {good}, paramClientID: {testClientID, testClientID}}},
		"another client_id":           {form: map[string][]string{paramAssertionType: {AssertionTypeJWTBearer}, paramAssertion: {good}, paramClientID: {"https://other.example.com"}}},
		"an Authorization header too": {form: form(good), header: "Basic Y2xpZW50OnNlY3JldA=="},
	} {
		t.Run(name, func(t *testing.T) {
			r := request(t, tc.form)
			if tc.header != "" {
				r.Header.Set("Authorization", tc.header)
			}
			_, err := f.auth.Authenticate(r)
			wantRefused(t, err)
		})
	}
}

// An assertion is accepted once: its jti is recorded for the client, under
// its key's thumbprint, until it would be refused as stale anyway.
func TestAuthenticateRefusesAReplay(t *testing.T) {
	f := newFixture(t, nil)
	assertion := f.assertion(t, claims())
	if _, err := f.auth.Authenticate(request(t, form(assertion))); err != nil {
		t.Fatal(err)
	}
	_, err := f.auth.Authenticate(request(t, form(assertion)))
	wantRefused(t, err)
	e := f.cache.entries[0]
	// Apart from the client's DPoP proofs: its own key and share.
	if e.JTI != testJTI || e.Holder != replayNamespace+testClientID || !strings.HasPrefix(e.JKT, replayNamespace) || len(e.JKT) == len(replayNamespace) {
		t.Errorf("entry = %+v, want jti %q held for %q under a thumbprint, both in %q", e, testJTI, testClientID, replayNamespace)
	}
	// exp comes before iat + MaxAge here.
	if want := testNow.Add(testLifetime + limes.DefaultLeeway + dpop.ReplayClockSkew); !e.ExpiresAt.Equal(want) {
		t.Errorf("entry expires at %s, want %s", e.ExpiresAt, want)
	}
}

// A long-lived assertion's jti is held only as long as MaxAge accepts it.
func TestAuthenticateHoldsAJTIForMaxAgeAtMost(t *testing.T) {
	f := newFixture(t, nil)
	c := claims()
	c[claimExpiry] = testNow.Add(time.Hour).Unix()
	if _, err := f.auth.Authenticate(request(t, form(f.assertion(t, c)))); err != nil {
		t.Fatal(err)
	}
	if want := testNow.Add(DefaultMaxAge + limes.DefaultLeeway + dpop.ReplayClockSkew); !f.cache.entries[0].ExpiresAt.Equal(want) {
		t.Errorf("entry expires at %s, want %s", f.cache.entries[0].ExpiresAt, want)
	}
}

// replayAtTheEdge accepts claims() once at testNow, then replays it with the
// authenticator's clock at verifierAt and the replay cache's at cacheAt,
// returning the replay's error.
func replayAtTheEdge(t *testing.T, verifierAt, cacheAt time.Duration) error {
	t.Helper()
	verifierNow, cacheNow := testNow, testNow
	cache, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{Now: func() time.Time { return cacheNow }})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, func(c *Config) {
		c.Replay = cache
		c.Now = func() time.Time { return verifierNow }
	})
	assertion := f.assertion(t, claims())
	if _, err := f.auth.Authenticate(request(t, form(assertion))); err != nil {
		t.Fatal(err)
	}
	verifierNow, cacheNow = testNow.Add(verifierAt), testNow.Add(cacheAt)
	_, err = f.auth.Authenticate(request(t, form(assertion)))
	return err
}

// A replay is refused up to the last instant the assertion is accepted, on
// one clock and on replicas whose clocks the shared cache's leads by less
// than dpop.ReplayClockSkew: the jti is held that much longer.
func TestAuthenticateRefusesAReplayAtTheEdgeOfItsWindow(t *testing.T) {
	// claims() expires before iat + MaxAge, so it is last accepted just
	// before exp and the skew.
	last := testLifetime + limes.DefaultLeeway - time.Nanosecond
	for name, at := range map[string]struct{ verifier, cache time.Duration }{
		"at the last accepted instant":            {last, last + time.Nanosecond},
		"the cache's clock a second ahead":        {last - time.Second/2, last + time.Second/2},
		"the cache's clock just under the margin": {last, last + dpop.ReplayClockSkew},
	} {
		t.Run(name, func(t *testing.T) {
			wantRefused(t, replayAtTheEdge(t, at.verifier, at.cache))
		})
	}
}

// The registry, the keys it holds and the replay cache failing are the
// server's failure; a client past its share of the cache is authenticated
// but asked to retry later: dpop.ErrReplayQuota, not a refusal.
func TestAuthenticateTellsTheServersFailures(t *testing.T) {
	broken := errors.New("store unreachable")
	for name, tc := range map[string]struct {
		edit       func(*fixture)
		serverFail bool
		quota      bool
	}{
		"the registry fails": {edit: func(f *fixture) {
			f.lookup = func(context.Context, string) (RegisteredClient, bool, error) {
				return RegisteredClient{}, false, broken
			}
		}, serverFail: true},
		"the registry answers another client": {edit: func(f *fixture) {
			f.lookup = func(context.Context, string) (RegisteredClient, bool, error) {
				return RegisteredClient{Client: exchange.Client{ID: "other"}, JWKS: f.key.jwks}, true, nil
			}
		}, serverFail: true},
		"the client's keys are no JWK Set": {edit: func(f *fixture) {
			f.lookup = func(context.Context, string) (RegisteredClient, bool, error) {
				return RegisteredClient{Client: testClient, JWKS: []byte("not a set")}, true, nil
			}
		}, serverFail: true},
		"the replay cache fails":     {edit: func(f *fixture) { f.cache.err = broken }, serverFail: true},
		"the client's share is used": {edit: func(f *fixture) { f.cache.err = dpop.ErrReplayQuota }, quota: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			tc.edit(f)
			_, err := f.auth.Authenticate(request(t, form(f.assertion(t, claims()))))
			if tc.quota {
				if !errors.Is(err, dpop.ErrReplayQuota) || errors.Is(err, exchange.ErrInvalidClient) || errors.Is(err, exchange.ErrServerError) {
					t.Fatalf("err = %v, want dpop.ErrReplayQuota alone", err)
				}
				return
			}
			if !errors.Is(err, exchange.ErrServerError) {
				t.Fatalf("err = %v, want ErrServerError", err)
			}
		})
	}
}

// A config that cannot authenticate safely is refused.
func TestNewRefusesABadConfig(t *testing.T) {
	cache, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(context.Context, string) (RegisteredClient, bool, error) { return RegisteredClient{}, false, nil }
	good := Config{Issuer: testIssuer, Clients: lookup, Replay: cache}
	for name, edit := range map[string]func(*Config){
		"no issuer":            func(c *Config) { c.Issuer = "" },
		"an http issuer":       func(c *Config) { c.Issuer = "http://as.example.com" },
		"an issuer with query": func(c *Config) { c.Issuer = testIssuer + "?a=b" },
		"no clients":           func(c *Config) { c.Clients = nil },
		"no replay cache":      func(c *Config) { c.Replay = nil },
		"HS256":                func(c *Config) { c.Algorithms = []string{jwa.HS256().String()} },
		"none":                 func(c *Config) { c.Algorithms = []string{jwa.NoSignature().String()} },
		"a negative MaxAge":    func(c *Config) { c.MaxAge = -time.Second },
		"a negative skew":      func(c *Config) { c.ClockSkew = -time.Second },
		"a duplicate algorithm": func(c *Config) {
			c.Algorithms = []string{jwa.ES256().String(), jwa.RS256().String(), jwa.ES256().String()}
		},
		// MaxAge and the skew are added as a Duration for an assertion
		// without an iat: a sum past its range would wrap negative and
		// refuse every such assertion.
		"a MaxAge the skew overflows": func(c *Config) { c.MaxAge = maxDuration - limes.DefaultLeeway + time.Nanosecond },
		"a skew MaxAge overflows":     func(c *Config) { c.ClockSkew = maxDuration - DefaultMaxAge + time.Nanosecond },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := good
			edit(&cfg)
			if _, err := New(cfg); !errors.Is(err, limes.ErrInvalidConfig) {
				t.Errorf("err = %v, want ErrInvalidConfig", err)
			}
		})
	}
	edge := good
	edge.MaxAge = maxDuration - limes.DefaultLeeway
	if _, err := New(edge); err != nil {
		t.Errorf("a MaxAge the skew just fits beside: %v", err)
	}
	a, err := New(good)
	if err != nil {
		t.Fatal(err)
	}
	algs := a.SigningAlgorithms()
	algs[0] = jwa.HS256().String()
	if got := a.SigningAlgorithms(); got[0] == jwa.HS256().String() {
		t.Error("SigningAlgorithms changed with a caller's slice")
	}
}

// An algorithm left out of the config is refused even when the client's
// key would verify it.
func TestAuthenticateHoldsToTheConfiguredAlgorithms(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.Algorithms = []string{jwa.ES256().String()} })
	_, err := f.auth.Authenticate(request(t, form(f.assertion(t, claims()))))
	wantRefused(t, err)
}

// The longest MaxAge an assertion without an iat is accepted under: one
// expiring that far ahead authenticates, rather than the sum with the skew
// wrapping and refusing it.
func TestAuthenticateTakesTheLongestMaxAge(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.MaxAge = maxDuration - limes.DefaultLeeway })
	c := claims()
	delete(c, "iat")
	c[claimExpiry] = testNow.Add(time.Hour).Unix()
	if _, err := f.auth.Authenticate(request(t, form(f.assertion(t, c)))); err != nil {
		t.Fatalf("an assertion without iat under the longest MaxAge: %v", err)
	}
}

// globalTruncation is a truncation of the clock jwx may be set to for the
// whole process: an hour, so an assertion issued minutes ahead compares as
// issued now.
const globalTruncation = time.Hour

// An assertion's times are compared to the instant, whatever truncation
// another package sets jwx to for the whole process.
func TestAuthenticateIgnoresAGlobalTruncation(t *testing.T) {
	if err := jwt.Settings(jwt.WithTruncation(globalTruncation)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := jwt.Settings(jwt.WithTruncation(0)); err != nil {
			t.Error(err)
		}
	})
	f := newFixture(t, nil)
	ahead := claims()
	// Issued past the skew from now, but within the hour testNow starts.
	ahead["iat"] = testNow.Add(limes.DefaultLeeway + time.Minute).Unix()
	ahead[claimExpiry] = testNow.Add(limes.DefaultLeeway + time.Minute + testLifetime).Unix()
	_, err := f.auth.Authenticate(request(t, form(f.assertion(t, ahead))))
	wantRefused(t, err)
}

// b64 is s base64url-encoded without padding, as a JWS segment.
func b64(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// signedPayloadSegment is c as a JWS payload segment.
func signedPayloadSegment(t *testing.T, c map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(payload)
}

// An assertion naming no kid is checked under the set's only key, which
// must verify its algorithm; over a set of several, it names none of them.
func TestAuthenticateWithoutKID(t *testing.T) {
	signer := newClientKey(t, "")
	other := newClientKey(t, "")
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecPublic, err := jwk.Import[jwk.Key](ec.Public())
	if err != nil {
		t.Fatal(err)
	}
	for name, keys := range map[string][]jwk.Key{
		"two keys":            {publicOf(t, signer), publicOf(t, other)},
		"a key of other kind": {ecPublic},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			f.key = clientKey{private: signer.private, jwks: setOf(t, keys...)}
			_, err := f.auth.Authenticate(request(t, form(signed(t, signer.private, jwa.EdDSAEd25519(), map[string]any{}, claims()))))
			wantRefused(t, err)
		})
	}
}

// publicOf is k's public JWK.
func publicOf(t *testing.T, k clientKey) jwk.Key {
	t.Helper()
	public, err := k.private.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	return public
}

// setOf is keys as a JWK Set document.
func setOf(t *testing.T, keys ...jwk.Key) []byte {
	t.Helper()
	set := jwk.NewSet()
	for _, k := range keys {
		if err := set.AddKey(k); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// A client's DPoP proofs and its assertions hold shares of their own in a
// cache they share: proofs that fill the client's share leave its
// assertions accepted.
func TestAssertionsTakeAShareApartFromProofs(t *testing.T) {
	shared, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{EntriesPerHolder: 1, Now: testClock})
	if err != nil {
		t.Fatal(err)
	}
	proof := dpop.ReplayEntry{JKT: "proof-key", JTI: testJTI, Holder: testClientID, ExpiresAt: testNow.Add(time.Minute)}
	if _, err := shared.Seen(t.Context(), proof); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, func(c *Config) { c.Replay = shared })
	if _, err := f.auth.Authenticate(request(t, form(f.assertion(t, claims())))); err != nil {
		t.Fatalf("an assertion beside a full share of proofs: %v", err)
	}
}
