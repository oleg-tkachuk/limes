package jwtverify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/exchange"
	"github.com/oleg-tkachuk/limes/jwks"
)

// The kids of a key the identity provider rotates in, and of keys it never
// published.
const (
	rotatedKID = "idp-key-2"
	madeUpKID  = "made-up-1"
	madeUpKID2 = "made-up-2"
)

// fetchMessage is what RemoteKeys logs when a token starts a fetch.
const fetchMessage = "jwtverify: fetching the identity provider's keys"

// keyClock is a clock a test moves.
type keyClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *keyClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *keyClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// jwksServer is an identity provider's JWKS endpoint: the document it
// serves, or a failure, and how many fetches it answered.
type jwksServer struct {
	*httptest.Server
	doc     atomic.Value // []byte
	failing atomic.Bool
	fetches atomic.Int64
}

func newJWKSServer(t *testing.T, sets ...jwk.Set) *jwksServer {
	t.Helper()
	s := &jwksServer{}
	s.publish(t, sets...)
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.fetches.Add(1)
		if s.failing.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", jsonContentType)
		_, _ = w.Write(s.doc.Load().([]byte))
	}))
	t.Cleanup(s.Close)
	return s
}

// publish serves the keys of sets as one JWK Set.
func (s *jwksServer) publish(t *testing.T, sets ...jwk.Set) {
	t.Helper()
	all := jwk.NewSet()
	for _, set := range sets {
		for i := range set.Len() {
			key, _ := set.Key(i)
			if err := all.AddKey(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	doc, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	s.doc.Store(doc)
}

// messages is a slog.Handler keeping the messages it is given.
type messages struct {
	mu   sync.Mutex
	msgs []string
}

func (m *messages) Enabled(context.Context, slog.Level) bool { return true }
func (m *messages) Handle(_ context.Context, r slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, r.Message)
	return nil
}
func (m *messages) WithAttrs([]slog.Attr) slog.Handler { return m }
func (m *messages) WithGroup(string) slog.Handler      { return m }

func (m *messages) count(msg string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, got := range m.msgs {
		if got == msg {
			n++
		}
	}
	return n
}

// remoteFixture is RemoteKeys over srv on a clock the test moves, waited
// on until its first set is fetched in the background, the clock then moved
// past the shortest time between two fetches a token starts.
func remoteFixture(t *testing.T, srv *jwksServer) (*KeySource, *keyClock, *messages) {
	t.Helper()
	clk := &keyClock{now: testNow}
	logs := &messages{}
	r, err := newRemote(t.Context(), RemoteKeysConfig{URL: srv.URL, Client: srv.Client(), Logger: slog.New(logs)}, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(remoteKeysWait)
	for r.lastFetched().IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("the keys were never fetched")
		}
		time.Sleep(remoteKeysPoll)
	}
	clk.advance(jwks.DefaultMinRefreshInterval)
	return r.source(), clk, logs
}

// A token naming a key the identity provider rotated in since the set was
// fetched has the set fetched again, and verifies under it.
func TestRemoteKeysFetchAnUnknownKID(t *testing.T) {
	p, rotated := newIDP(t), newIDPKey(t, rotatedKID)
	srv := newJWKSServer(t, p.keys)
	keys, _, logs := remoteFixture(t, srv)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
	srv.publish(t, p.keys, rotated.keys)
	before := srv.fetches.Load()
	if _, err := v.VerifySubject(t.Context(), rotated.sign(t, TypeAccessToken, accessClaims())); err != nil {
		t.Fatalf("a token under the rotated-in key: %v", err)
	}
	if n := srv.fetches.Load() - before; n != 1 {
		t.Errorf("%d fetches, want 1", n)
	}
	if logs.count(fetchMessage) == 0 {
		t.Error("the fetch was not logged")
	}
}

// Tokens naming kids nobody published fetch the set at most once per
// jwks.DefaultMinRefreshInterval, and are refused as the token's fault.
func TestRemoteKeysFetchAtMostOncePerInterval(t *testing.T) {
	p := newIDP(t)
	srv := newJWKSServer(t, p.keys)
	keys, clk, _ := remoteFixture(t, srv)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
	before := srv.fetches.Load()
	for _, kid := range []string{madeUpKID, madeUpKID2} {
		token := signWithKID(t, p.key, jwa.EdDSAEd25519(), TypeAccessToken, kid, accessClaims())
		if _, err := v.VerifySubject(t.Context(), token); !errors.Is(err, exchange.ErrInvalidGrant) {
			t.Errorf("kid %s: err = %v, want ErrInvalidGrant", kid, err)
		}
	}
	if n := srv.fetches.Load() - before; n != 1 {
		t.Errorf("%d fetches for two unknown kids within the interval, want 1", n)
	}
	clk.advance(jwks.DefaultMinRefreshInterval)
	if _, err := v.VerifySubject(t.Context(), signWithKID(t, p.key, jwa.EdDSAEd25519(), TypeAccessToken, madeUpKID, accessClaims())); !errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("after the interval: err = %v, want ErrInvalidGrant", err)
	}
	if n := srv.fetches.Load() - before; n != 2 {
		t.Errorf("%d fetches after the interval, want 2", n)
	}
}

// While the JWKS URL fails, the last set fetched is served for up to
// jwks.DefaultMaxStale; past it the keys are jwks.ErrUnavailable, the server's
// failure, not a refusal of the token.
func TestRemoteKeysServeAStaleSetForABoundedTime(t *testing.T) {
	p := newIDP(t)
	srv := newJWKSServer(t, p.keys)
	keys, clk, _ := remoteFixture(t, srv)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
	token := p.sign(t, TypeAccessToken, accessClaims())
	srv.failing.Store(true)
	clk.advance(jwks.DefaultMaxStale - 2*jwks.DefaultMinRefreshInterval)
	if _, err := v.VerifySubject(t.Context(), token); err != nil {
		t.Fatalf("within its bound, the last set: %v", err)
	}
	clk.advance(2 * jwks.DefaultMinRefreshInterval)
	_, err := v.VerifySubject(t.Context(), token)
	if !errors.Is(err, jwks.ErrUnavailable) || errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("past its bound: err = %v, want jwks.ErrUnavailable and no ErrInvalidGrant", err)
	}
}

// NewRemoteKeys refuses the intervals jwks.NewRemote refuses, and takes its
// defaults.
func TestNewRemoteKeysRefusesABadConfig(t *testing.T) {
	const url = "https://idp.example.com/jwks"
	cases := map[string]struct {
		cfg RemoteKeysConfig
		ok  bool
	}{
		"defaults":                      {RemoteKeysConfig{URL: url}, true},
		"no URL":                        {RemoteKeysConfig{}, false},
		"negative refresh":              {RemoteKeysConfig{URL: url, RefreshInterval: -1}, false},
		"negative rate limit":           {RemoteKeysConfig{URL: url, MinRefreshInterval: -1}, false},
		"negative stale":                {RemoteKeysConfig{URL: url, MaxStale: -1}, false},
		"negative document":             {RemoteKeysConfig{URL: url, MaxDocumentBytes: -1}, false},
		"stale before due a refresh":    {RemoteKeysConfig{URL: url, RefreshInterval: 2 * jwks.DefaultMaxStale}, false},
		"refresh inside the rate limit": {RemoteKeysConfig{URL: url, MinRefreshInterval: 2 * jwks.DefaultRefreshInterval}, false},
	}
	for name, tc := range cases {
		tc.cfg.Client = &http.Client{Transport: noTransport{}}
		tc.cfg.Logger = slog.New(slog.DiscardHandler)
		_, err := NewRemoteKeys(t.Context(), tc.cfg)
		if errors.Is(err, limes.ErrInvalidConfig) == tc.ok {
			t.Errorf("%s: err = %v, want accepted = %v", name, err, tc.ok)
		}
	}
}

// noTransport answers no request.
type noTransport struct{}

func (noTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network")
}

// waitingCallers is how many tokens wait behind one fetch in
// TestRemoteKeysWaitersTakeAFailedFetchsOutcome.
const waitingCallers = 5

// Tokens waiting behind a fetch that fails after as long as the rate limit
// take its failure: counted from the fetch's start, the limit would have
// passed, and each would fetch in turn.
func TestRemoteKeysWaitersTakeAFailedFetchsOutcome(t *testing.T) {
	p := newIDP(t)
	srv := newJWKSServer(t, p.keys)
	keys, clk, _ := remoteFixture(t, srv)
	reached := make(chan struct{}, waitingCallers)
	release := make(chan struct{})
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached <- struct{}{}
		<-release
		http.Error(w, "down", http.StatusServiceUnavailable)
	})
	results := make(chan error, waitingCallers)
	for range waitingCallers {
		go func() {
			_, err := keys.refetch(t.Context())
			results <- err
		}()
	}
	<-reached
	clk.advance(jwks.DefaultMinRefreshInterval)
	close(release)
	for range waitingCallers {
		if err := <-results; !errors.Is(err, jwks.ErrUnavailable) {
			t.Errorf("err = %v, want jwks.ErrUnavailable", err)
		}
	}
	if n := len(reached); n != 0 {
		t.Errorf("%d more fetches reached the endpoint, want none", n)
	}
}

// Block refuses a kid the held set has, as the token's fault, until Unblock;
// a fixed set's too.
func TestKeySourceBlock(t *testing.T) {
	p := newIDP(t)
	srv := newJWKSServer(t, p.keys)
	remote, _, _ := remoteFixture(t, srv)
	doc, err := json.Marshal(p.keys)
	if err != nil {
		t.Fatal(err)
	}
	static, err := StaticKeys(doc)
	if err != nil {
		t.Fatal(err)
	}
	token := p.sign(t, TypeAccessToken, accessClaims())
	for name, keys := range map[string]*KeySource{"remote": remote, "static": static} {
		v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
		keys.Block(p.kid)
		if _, err := v.VerifySubject(t.Context(), token); !errors.Is(err, exchange.ErrInvalidGrant) {
			t.Errorf("%s: a blocked kid: err = %v, want ErrInvalidGrant", name, err)
		}
		keys.Unblock(p.kid)
		if _, err := v.VerifySubject(t.Context(), token); err != nil {
			t.Errorf("%s: an unblocked kid: %v", name, err)
		}
	}
	if err := static.Refresh(t.Context()); err != nil {
		t.Errorf("Refresh of a fixed set: %v", err)
	}
}

// Refresh fetches the set inside the rate limit, so a withdrawn key stops
// verifying, and returns the fetch's failure.
func TestRemoteKeysRefreshPicksUpAWithdrawal(t *testing.T) {
	p, rotated := newIDP(t), newIDPKey(t, rotatedKID)
	srv := newJWKSServer(t, p.keys, rotated.keys)
	keys, _, _ := remoteFixture(t, srv)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
	token := rotated.sign(t, TypeAccessToken, accessClaims())
	if err := keys.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.publish(t, p.keys)
	if _, err := v.VerifySubject(t.Context(), token); err != nil {
		t.Fatalf("before Refresh, the held set still has the kid: %v", err)
	}
	if err := keys.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := v.VerifySubject(t.Context(), token); !errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("a withdrawn kid after Refresh: err = %v, want ErrInvalidGrant", err)
	}
	srv.failing.Store(true)
	if err := keys.Refresh(t.Context()); !errors.Is(err, jwks.ErrUnavailable) {
		t.Errorf("Refresh with the endpoint down: err = %v, want jwks.ErrUnavailable", err)
	}
}

// A token naming a kid the held set lacks, while the JWKS URL fails, is
// jwks.ErrUnavailable for as long as no fetch has succeeded since: the kid
// may be one the identity provider rotated in, so the fault is the
// endpoint's, also when the rate limit skips the fetch. Once a fetch
// succeeds without it, the token is refused.
func TestRemoteKeysUnknownKIDWhileTheURLFails(t *testing.T) {
	p, rotated := newIDP(t), newIDPKey(t, rotatedKID)
	srv := newJWKSServer(t, p.keys)
	keys, clk, _ := remoteFixture(t, srv)
	v := newVerifier(t, Config{Issuer: idpIssuer, Keys: keys, Now: clock})
	token := rotated.sign(t, TypeAccessToken, accessClaims())
	srv.failing.Store(true)
	for _, attempt := range []string{"first", "within the interval"} {
		_, err := v.VerifySubject(t.Context(), token)
		if !errors.Is(err, jwks.ErrUnavailable) || errors.Is(err, exchange.ErrInvalidGrant) {
			t.Errorf("%s: err = %v, want jwks.ErrUnavailable and no ErrInvalidGrant", attempt, err)
		}
	}
	srv.failing.Store(false)
	clk.advance(jwks.DefaultMinRefreshInterval)
	if _, err := v.VerifySubject(t.Context(), token); !errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("recovered, kid still absent: err = %v, want ErrInvalidGrant", err)
	}
	if _, err := v.VerifySubject(t.Context(), token); !errors.Is(err, exchange.ErrInvalidGrant) {
		t.Errorf("recovered, within the interval: err = %v, want ErrInvalidGrant", err)
	}
}
