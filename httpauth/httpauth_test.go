package httpauth_test

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/httpauth"
	"github.com/oleg-tkachuk/limes/jwks"
	"github.com/oleg-tkachuk/limes/memstore"
)

const (
	testIssuer   = "test-issuer"
	testAudience = "https://data.example.com"
	testURL      = "https://data.example.com/corpus/public/report.pdf"
)

// stack is an issuer and a verifier over one in-memory store.
type stack struct {
	issuer   *limes.Issuer
	verifier *limes.Verifier
	tenantID uuid.UUID
}

func newStack(t *testing.T, nonces dpop.Nonces) stack {
	t.Helper()
	key, err := limes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	records, err := memstore.NewStore(memstore.StoreConfig{})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := limes.NewSigner(limes.SignerConfig{KeyID: key.KeyID, Key: key.Private})
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: records, IssuerName: testIssuer})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := jwks.NewStatic(jwks.StaticConfig{Keys: map[string]ed25519.PublicKey{key.KeyID: key.Public()}})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{})
	if err != nil {
		t.Fatal(err)
	}
	proofs, err := dpop.NewVerifier(dpop.VerifierConfig{Replay: replay, Nonces: nonces})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := limes.NewVerifier(limes.VerifierConfig{
		Keys: keys, Revocations: records, TrustedIssuers: []string{testIssuer}, DPoP: proofs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return stack{issuer: issuer, verifier: verifier, tenantID: uuid.New()}
}

// issue is a token allowing GET under corpus/public/, bound to jkt when set.
func (s stack) issue(t *testing.T, jkt string) string {
	t.Helper()
	issued, err := s.issuer.Issue(context.Background(), limes.IssueRequest{
		ClientID: "test-client",
		IssuedBy: limes.Principal{Subject: "operator@example.com"},
		Subject:  limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: s.tenantID, Subject: "worker"},
		Audience: []string{testAudience},
		TTL:      time.Minute,
		Caveats: limes.Caveats{
			Ops:              []limes.Op{limes.OpGet},
			ResourcePrefixes: []string{"corpus/public/"},
			Requests:         limes.RequestCeiling{Max: 100},
		},
		ConfirmationJKT: jkt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return issued.Token
}

// checkPath asks for the request's method on its path, past the leading /.
func checkPath(r *http.Request) (limes.CheckRequest, error) {
	op := limes.OpGet
	if r.Method != http.MethodGet {
		op = limes.OpDelete
	}
	return limes.CheckRequest{Op: op, Resource: strings.TrimPrefix(r.URL.Path, "/")}, nil
}

// serve runs req through the middleware and reports the response and the
// subject the wrapped handler saw, empty when it did not run.
func serve(t *testing.T, cfg httpauth.Config, req *http.Request) (*httptest.ResponseRecorder, string) {
	t.Helper()
	mw, err := httpauth.Middleware(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var subject string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		granted, ok := httpauth.FromContext(r.Context())
		if !ok {
			t.Error("handler ran without a capability in its context")
		}
		subject = granted.Capability().Subject.Subject
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	mw(next).ServeHTTP(rec, req)
	return rec, subject
}

func newRequest(method, target string) *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), method, target, http.NoBody)
	if strings.HasPrefix(target, "https:") {
		req.TLS = &tls.ConnectionState{}
	}
	return req
}

func TestMiddlewareRefusesAnIncompleteConfig(t *testing.T) {
	s := newStack(t, nil)
	for name, cfg := range map[string]httpauth.Config{
		"no verifier": {Audience: testAudience, Check: checkPath},
		"no audience": {Verifier: s.verifier, Check: checkPath},
		"no check":    {Verifier: s.verifier, Audience: testAudience},
	} {
		if _, err := httpauth.Middleware(cfg); !errors.Is(err, limes.ErrInvalidConfig) {
			t.Errorf("%s: err = %v; want ErrInvalidConfig", name, err)
		}
	}
}

func TestMiddlewareAuthorizesABearerToken(t *testing.T) {
	s := newStack(t, nil)
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: checkPath}

	req := newRequest(http.MethodGet, testURL)
	req.Header.Set(limes.AuthorizationHeader, "Bearer "+s.issue(t, ""))
	rec, subject := serve(t, cfg, req)
	if rec.Code != http.StatusNoContent || subject != "worker" {
		t.Fatalf("status %d, subject %q; want 204 for worker", rec.Code, subject)
	}
}

func TestMiddlewareRefusesWithoutServing(t *testing.T) {
	s := newStack(t, nil)
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: checkPath}
	token := s.issue(t, "")
	for _, tc := range []struct {
		name, method, target string
		headers              []string
		status               int
		challenge            string
	}{
		{"no credentials", http.MethodGet, testURL, nil, http.StatusUnauthorized, "Bearer realm="},
		{"two authorization fields", http.MethodGet, testURL, []string{"Bearer " + token, "Bearer " + token}, http.StatusBadRequest, `Bearer error="invalid_request"`},
		{"forged token", http.MethodGet, testURL, []string{"Bearer " + token + "x"}, http.StatusUnauthorized, `Bearer error="invalid_token"`},
		{"op not allowed", http.MethodDelete, testURL, []string{"Bearer " + token}, http.StatusForbidden, `Bearer error="insufficient_scope"`},
		{"resource out of scope", http.MethodGet, "https://data.example.com/corpus/private/a.txt", []string{"Bearer " + token}, http.StatusForbidden, `Bearer error="insufficient_scope"`},
	} {
		req := newRequest(tc.method, tc.target)
		for _, h := range tc.headers {
			req.Header.Add(limes.AuthorizationHeader, h)
		}
		rec, subject := serve(t, cfg, req)
		if subject != "" {
			t.Errorf("%s: the handler ran", tc.name)
		}
		if rec.Code != tc.status {
			t.Errorf("%s: status %d; want %d", tc.name, rec.Code, tc.status)
		}
		if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, tc.challenge) {
			t.Errorf("%s: challenge %q; want it to start %q", tc.name, got, tc.challenge)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
			t.Errorf("%s: content type %q; want a problem", tc.name, got)
		}
	}
}

func TestMiddlewareAnswersACheckError(t *testing.T) {
	s := newStack(t, nil)
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: func(*http.Request) (limes.CheckRequest, error) {
		return limes.CheckRequest{}, errors.New("unmapped route")
	}}
	req := newRequest(http.MethodGet, testURL)
	req.Header.Set(limes.AuthorizationHeader, "Bearer "+s.issue(t, ""))
	rec, subject := serve(t, cfg, req)
	if rec.Code != http.StatusInternalServerError || subject != "" {
		t.Fatalf("status %d, subject %q; want 500 unserved", rec.Code, subject)
	}
	if strings.Contains(rec.Body.String(), "unmapped") {
		t.Fatalf("the answer tells the error's text: %s", rec.Body)
	}
}

func dpopKey(t *testing.T) (crypto.Signer, string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jkt, err := dpop.Thumbprint(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return key, jkt
}

func sign(t *testing.T, key crypto.Signer, method, url, token, nonce string) string {
	t.Helper()
	proof, err := dpop.Sign(context.Background(), key, dpop.SignRequest{
		Method: method, URL: url, Token: token, Nonce: nonce, IssuedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func TestMiddlewareChecksTheProofOfAKeyBoundToken(t *testing.T) {
	s := newStack(t, nil)
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: checkPath}
	key, jkt := dpopKey(t)
	token := s.issue(t, jkt)

	req := newRequest(http.MethodGet, testURL)
	req.Header.Set(limes.AuthorizationHeader, "DPoP "+token)
	req.Header.Set(dpop.Header, sign(t, key, http.MethodGet, testURL, token, ""))
	if rec, subject := serve(t, cfg, req); rec.Code != http.StatusNoContent || subject != "worker" {
		t.Fatalf("status %d, subject %q; want 204 for worker", rec.Code, subject)
	}

	for name, proof := range map[string]string{
		"no proof":              "",
		"proof for elsewhere":   sign(t, key, http.MethodGet, "https://data.example.com/other", token, ""),
		"proof over plain http": sign(t, key, http.MethodGet, strings.Replace(testURL, "https:", "http:", 1), token, ""),
	} {
		req := newRequest(http.MethodGet, testURL)
		req.Header.Set(limes.AuthorizationHeader, "DPoP "+token)
		if proof != "" {
			req.Header.Set(dpop.Header, proof)
		}
		rec, subject := serve(t, cfg, req)
		if rec.Code != http.StatusUnauthorized || subject != "" {
			t.Errorf("%s: status %d, subject %q; want 401 unserved", name, rec.Code, subject)
		}
		if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, `DPoP error="invalid_dpop_proof"`) {
			t.Errorf("%s: challenge %q; want invalid_dpop_proof", name, got)
		}
	}
}

func TestMiddlewareHandsOutANonceAndTakesItBack(t *testing.T) {
	secret := make([]byte, dpop.HMACNonceKeyBytes)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	nonces, err := dpop.NewHMACNonces(dpop.HMACNoncesConfig{Keys: dpop.SealNonceKeys(secret)})
	if err != nil {
		t.Fatal(err)
	}
	s := newStack(t, nonces)
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: checkPath}
	key, jkt := dpopKey(t)
	token := s.issue(t, jkt)

	req := newRequest(http.MethodGet, testURL)
	req.Header.Set(limes.AuthorizationHeader, "DPoP "+token)
	req.Header.Set(dpop.Header, sign(t, key, http.MethodGet, testURL, token, ""))
	rec, _ := serve(t, cfg, req)
	nonce := rec.Header().Get(dpop.NonceHeader)
	if rec.Code != http.StatusUnauthorized || nonce == "" ||
		!strings.Contains(rec.Header().Get("WWW-Authenticate"), `error="use_dpop_nonce"`) {
		t.Fatalf("status %d, nonce %q, challenge %q; want 401 use_dpop_nonce with a nonce",
			rec.Code, nonce, rec.Header().Get("WWW-Authenticate"))
	}

	req = newRequest(http.MethodGet, testURL)
	req.Header.Set(limes.AuthorizationHeader, "DPoP "+token)
	req.Header.Set(dpop.Header, sign(t, key, http.MethodGet, testURL, token, nonce))
	if rec, subject := serve(t, cfg, req); rec.Code != http.StatusNoContent || subject != "worker" {
		t.Fatalf("with the nonce: status %d, subject %q; want 204 for worker", rec.Code, subject)
	}
}

func TestMiddlewareHoldsASourceConstraintToClientAddr(t *testing.T) {
	s := newStack(t, nil)
	issued, err := s.issuer.Issue(context.Background(), limes.IssueRequest{
		ClientID: "test-client",
		IssuedBy: limes.Principal{Subject: "operator@example.com"},
		Subject:  limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: s.tenantID, Subject: "worker"},
		Audience: []string{testAudience},
		TTL:      time.Minute,
		Caveats: limes.Caveats{
			Ops: []limes.Op{limes.OpGet}, ResourcePrefixes: []string{"corpus/public/"},
			SourceIPCIDR: []string{"10.0.0.0/8"}, Requests: limes.RequestCeiling{Max: 100},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := httpauth.Config{Verifier: s.verifier, Audience: testAudience, Check: checkPath}
	for addr, want := range map[string]int{
		"10.1.2.3:4567":        http.StatusNoContent,
		"192.0.2.1:4567":       http.StatusForbidden,
		"not an addr":          http.StatusForbidden,
		"[::ffff:10.0.0.1]:80": http.StatusNoContent,
	} {
		req := newRequest(http.MethodGet, testURL)
		req.RemoteAddr = addr
		req.Header.Set(limes.AuthorizationHeader, "Bearer "+issued.Token)
		if rec, _ := serve(t, cfg, req); rec.Code != want {
			t.Errorf("from %s: status %d; want %d", addr, rec.Code, want)
		}
	}
}

func TestRequestURL(t *testing.T) {
	for target, want := range map[string]string{
		"https://data.example.com/a/b?x=1":   "https://data.example.com/a/b?x=1",
		"http://data.example.com:8080/a%2Fb": "http://data.example.com:8080/a%2Fb",
		"https://data.example.com":           "https://data.example.com",
	} {
		if got := httpauth.RequestURL(newRequest(http.MethodGet, target)); got != want {
			t.Errorf("RequestURL(%s) = %q; want %q", target, got, want)
		}
	}
}

func TestFromContextWithoutTheMiddleware(t *testing.T) {
	if _, ok := httpauth.FromContext(context.Background()); ok {
		t.Fatal("a bare context carries a capability")
	}
}
