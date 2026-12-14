package httpauth_test

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/httpauth"
	"github.com/oleg-tkachuk/limes/jwks"
	"github.com/oleg-tkachuk/limes/memstore"
)

func ExampleMiddleware() {
	key, err := limes.GenerateKey()
	if err != nil {
		log.Fatal(err)
	}
	records, err := memstore.NewStore(memstore.StoreConfig{})
	if err != nil {
		log.Fatal(err)
	}
	signer, err := limes.NewSigner(limes.SignerConfig{KeyID: key.KeyID, Key: key.Private})
	if err != nil {
		log.Fatal(err)
	}
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: records, IssuerName: "example-issuer"})
	if err != nil {
		log.Fatal(err)
	}
	keys, err := jwks.NewStatic(jwks.StaticConfig{Keys: map[string]ed25519.PublicKey{key.KeyID: key.Public()}})
	if err != nil {
		log.Fatal(err)
	}
	verifier, err := limes.NewVerifier(limes.VerifierConfig{
		Keys: keys, Revocations: records, TrustedIssuers: []string{"example-issuer"},
	})
	if err != nil {
		log.Fatal(err)
	}

	// Each request asks for its method's op on its path.
	authorize, err := httpauth.Middleware(httpauth.Config{
		Verifier: verifier,
		Audience: "https://data.example.com",
		Check: func(r *http.Request) (limes.CheckRequest, error) {
			op := limes.OpGet
			if r.Method == http.MethodDelete {
				op = limes.OpDelete
			}
			return limes.CheckRequest{Op: op, Resource: strings.TrimPrefix(r.URL.Path, "/")}, nil
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	handler := authorize(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		granted, _ := httpauth.FromContext(r.Context())
		fmt.Fprintf(w, "hello, %s", granted.Capability().Subject.Subject)
	}))

	issued, err := issuer.Issue(context.Background(), limes.IssueRequest{
		ClientID: "example-agent",
		IssuedBy: limes.Principal{Subject: "operator@example.com"},
		Subject:  limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: uuid.New(), Subject: "research-orchestrator"},
		Audience: []string{"https://data.example.com"},
		TTL:      15 * time.Minute,
		Caveats: limes.Caveats{
			Ops:              []limes.Op{limes.OpGet},
			ResourcePrefixes: []string{"corpus/public/"},
			Requests:         limes.RequestCeiling{Max: 500},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequestWithContext(context.Background(), method, "https://data.example.com/corpus/public/report.pdf", http.NoBody)
		req.Header.Set(limes.AuthorizationHeader, "Bearer "+issued.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			fmt.Println(method, rec.Code, rec.Body.String())
		} else {
			fmt.Println(method, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	// Output:
	// GET 200 hello, research-orchestrator
	// DELETE 403 Bearer error="insufficient_scope", error_description="The token does not allow this request", realm="limes"
}
