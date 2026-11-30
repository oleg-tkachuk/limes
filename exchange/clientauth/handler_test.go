package clientauth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/exchange"
	"github.com/oleg-tkachuk/limes/memstore"
)

const (
	// testSubjectToken is the one subject token the handler's verifier
	// knows, issued to the client.
	testSubjectToken = "opaque-access-token"
	// testResource is what the capability is asked for.
	testResource = "https://tools.example.com"
)

// opaqueSubjects verifies only testSubjectToken.
type opaqueSubjects struct{}

func (opaqueSubjects) VerifySubject(context.Context, string) (exchange.Subject, error) {
	return exchange.Subject{
		Issuer: "https://idp.example.com", Subject: "user-1", ClientID: "mcp-client",
		Audience: []string{testClientID}, IssuedAt: testNow, ExpiresAt: testNow.Add(testLifetime),
	}, nil
}

// newHandler is a token endpoint authenticating its clients with auth.
func newHandler(t *testing.T, auth *Authenticator) http.Handler {
	t.Helper()
	key, err := limes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := limes.NewSigner(limes.SignerConfig{KeyID: key.KeyID, Key: key.Private})
	if err != nil {
		t.Fatal(err)
	}
	records, err := memstore.NewStore(memstore.StoreConfig{Now: testClock})
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: records, IssuerName: "limes-exchange", Now: testClock})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uuid.New()
	policy := func(_ context.Context, g exchange.Grant) (exchange.Decision, error) {
		return exchange.Decision{Issue: limes.IssueRequest{
			IssuedBy: limes.Principal{Type: limes.PrincipalTypeService, Subject: testClientID},
			Subject:  limes.Principal{Type: limes.PrincipalTypeUser, TenantID: tenant, Subject: g.Subject.Subject},
			Caveats:  limes.Caveats{Requests: limes.RequestCeiling{Unlimited: true}, Ops: []limes.Op{limes.OpGet}},
		}}, nil
	}
	ex, err := exchange.NewExchanger(exchange.Config{
		Issuer: issuer, Subjects: opaqueSubjects{}, Policy: policy, Now: testClock, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := exchange.NewHandler(exchange.HandlerConfig{Exchanger: ex, Authenticate: auth.Authenticate, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// exchangeWith posts a token exchange authenticated by assertion, and
// returns the status and the error code answered.
func exchangeWith(t *testing.T, h http.Handler, assertion string) (int, string) {
	t.Helper()
	f := form(assertion)
	f.Set("grant_type", exchange.GrantTypeTokenExchange)
	f.Set("subject_token", testSubjectToken)
	f.Set("subject_token_type", exchange.TokenTypeAccessToken)
	f.Set("resource", testResource)
	// The handler reads the body itself, as from a client.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, testTokenEndpoint, strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", formContentType)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&body)
	return rec.Code, body.Error
}

// Through the token endpoint: a valid assertion is granted, a refused one
// is invalid_client with 400 (no Authorization header was sent), a client
// past its replay share is asked to retry later, and the registry failing
// is server_error.
func TestTheTokenEndpointAuthenticatesByAssertion(t *testing.T) {
	f := newFixture(t, nil)
	h := newHandler(t, f.auth)
	if status, code := exchangeWith(t, h, f.assertion(t, claims())); status != http.StatusOK {
		t.Fatalf("a valid assertion: %d %s, want 200", status, code)
	}

	endpoint := claims()
	endpoint[claimAudience] = testTokenEndpoint
	endpoint[claimJWTID] = "assertion-2"
	if status, code := exchangeWith(t, h, f.assertion(t, endpoint)); status != http.StatusBadRequest || code != "invalid_client" {
		t.Errorf("aud the token endpoint: %d %s, want 400 invalid_client", status, code)
	}
	if status, code := exchangeWith(t, h, f.assertion(t, claims())); status != http.StatusBadRequest || code != "invalid_client" {
		t.Errorf("a replayed assertion: %d %s, want 400 invalid_client", status, code)
	}

	f.cache.err = dpop.ErrReplayQuota
	full := claims()
	full[claimJWTID] = "assertion-4"
	if status, code := exchangeWith(t, h, f.assertion(t, full)); status != http.StatusTooManyRequests || code != "temporarily_unavailable" {
		t.Errorf("past its replay share: %d %s, want 429 temporarily_unavailable", status, code)
	}
	f.cache.err = nil

	f.lookup = func(context.Context, string) (RegisteredClient, bool, error) {
		return RegisteredClient{}, false, errors.New("registry unreachable")
	}
	fresh := claims()
	fresh[claimJWTID] = "assertion-3"
	if status, code := exchangeWith(t, h, f.assertion(t, fresh)); status != http.StatusInternalServerError || code != "server_error" {
		t.Errorf("the registry failing: %d %s, want 500 server_error", status, code)
	}
}
