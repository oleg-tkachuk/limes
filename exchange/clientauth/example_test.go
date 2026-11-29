package clientauth_test

import (
	"context"
	"fmt"
	"log"

	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/exchange"
	"github.com/oleg-tkachuk/limes/exchange/clientauth"
)

// exampleIssuer is the exchange's issuer identifier: the one audience a
// client's assertion may name, and the issuer of its metadata.
const exampleIssuer = "https://exchange.example.com"

// exampleClient is a registered client and the public keys it signs its
// assertions with, as its registration's jwks holds them.
var exampleClient = clientauth.RegisteredClient{
	Client: exchange.Client{ID: "https://mcp.example.com", SubjectAudiences: []string{"https://mcp.example.com"}},
	JWKS:   []byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","kid":"mcp-1","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"}]}`),
}

// exampleExchanger stands for the deployment's Exchanger.
var exampleExchanger *exchange.Exchanger

// The token endpoint authenticates its clients by private_key_jwt, and its
// metadata says so.
func ExampleNew() {
	// The cache a dpop.Verifier uses may hold the assertions' ids too.
	replay, err := dpop.NewMemoryReplayCache(dpop.MemoryReplayCacheConfig{})
	if err != nil {
		log.Fatal(err)
	}
	auth, err := clientauth.New(clientauth.Config{
		Issuer: exampleIssuer,
		Clients: func(_ context.Context, clientID string) (clientauth.RegisteredClient, bool, error) {
			// The consumer's registry; an error is its failure.
			return exampleClient, clientID == exampleClient.Client.ID, nil
		},
		Replay: replay,
	})
	if err != nil {
		log.Fatal(err)
	}
	// The token endpoint, and the introspection endpoint alike, take it as
	// their Authenticate.
	endpoint := exchange.HandlerConfig{Exchanger: exampleExchanger, Authenticate: auth.Authenticate}
	_ = endpoint
	_, err = exchange.NewAuthorizationServerMetadataHandler(exchange.AuthorizationServerMetadata{
		Issuer: exampleIssuer, TokenEndpoint: exampleIssuer + "/token",
		TokenEndpointAuthMethodsSupported:          []string{exchange.AuthMethodPrivateKeyJWT},
		TokenEndpointAuthSigningAlgValuesSupported: auth.SigningAlgorithms(),
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(auth.SigningAlgorithms())
	// Output:
	// [RS256 RS384 RS512 PS256 PS384 PS512 ES256 ES384 ES512 EdDSA Ed25519]
}
