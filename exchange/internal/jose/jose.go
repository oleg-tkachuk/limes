// Package jose holds the JWS checks exchange's JOSE subpackages share —
// jwtverify's subject tokens and clientauth's client assertions — over
// jwx. Each check refuses with the error family its caller passes, so a
// subject token's refusal stays exchange.ErrInvalidGrant and a client
// assertion's exchange.ErrInvalidClient.
package jose

import (
	"bytes"
	"fmt"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
)

// Algorithms are the asymmetric JWS algorithms the subpackages accept, and
// the only ones a config may name. A symmetric one would let anyone holding
// the key mint tokens: an identity provider's other clients, or a server
// holding a client's key. Each call returns a fresh slice.
func Algorithms() []string {
	return []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA", "Ed25519"}
}

// keyKind is the key type an algorithm verifies with and, for an elliptic
// curve, the curve.
type keyKind struct {
	typ   jwa.KeyType
	curve jwa.EllipticCurveAlgorithm
}

// keyKinds are the keys each of Algorithms() verifies with (RFC 7518 §3,
// RFC 8037, RFC 9864). An algorithm's signature is checked only under a key
// of its kind, never under one another algorithm would use.
var keyKinds = map[string]keyKind{
	"RS256": {typ: jwa.RSA()}, "RS384": {typ: jwa.RSA()}, "RS512": {typ: jwa.RSA()},
	"PS256": {typ: jwa.RSA()}, "PS384": {typ: jwa.RSA()}, "PS512": {typ: jwa.RSA()},
	"ES256": {jwa.EC(), jwa.P256()}, "ES384": {jwa.EC(), jwa.P384()}, "ES512": {jwa.EC(), jwa.P521()},
	"EdDSA": {jwa.OKP(), jwa.Ed25519()}, "Ed25519": {jwa.OKP(), jwa.Ed25519()},
}

// NotCompact is why a token that is not one compact JWS is refused.
const NotCompact = "not a compact JWS"

// jsonObjectOpen opens a JSON object, which an RFC 7519 claims set is.
const jsonObjectOpen = '{'

// ParseCompact parses token as one compact JWS whose payload is a JSON
// object, and returns its protected header and payload, unverified. A
// payload that is itself a JWS, or anything but a claims set, would be
// unwrapped and verified a second time by jwt.ParseString under the outer
// header's key, past the typ and alg its caller checks.
func ParseCompact(token string, refusal error) (jws.Headers, []byte, error) {
	msg, err := jws.ParseString(token, jws.WithCompact())
	if err != nil || len(msg.Signatures()) != 1 {
		return nil, nil, fmt.Errorf("%w: %s", refusal, NotCompact)
	}
	if !isJSONObject(msg.Payload()) {
		return nil, nil, fmt.Errorf("%w: the payload is not a JSON object", refusal)
	}
	return msg.Signatures()[0].ProtectedHeaders(), msg.Payload(), nil
}

// isJSONObject reports whether payload, white space aside, opens a JSON
// object; the claims parser checks the rest.
func isJSONObject(payload []byte) bool {
	trimmed := bytes.TrimSpace(payload)
	return len(trimmed) > 0 && trimmed[0] == jsonObjectOpen
}

// KeyFor is the key of keys the header names by kid, if it is one alg
// verifies with: of alg's key type and curve, and naming no other algorithm.
// A key set may hold keys for several algorithms, and jwx would verify with
// the algorithm a key names whatever the header says; the header's alg is
// the one the configured algorithms admitted, so it is the one verified.
func KeyFor(keys jwk.Set, kid string, alg jwa.SignatureAlgorithm, refusal error) (jwk.Key, error) {
	if kid == "" {
		return nil, fmt.Errorf("%w: no kid", refusal)
	}
	key, ok := keys.LookupKeyID(kid)
	if !ok {
		return nil, fmt.Errorf("%w: kid %q names no key of the set", refusal, kid)
	}
	if err := CheckKey(key, kid, alg, refusal); err != nil {
		return nil, err
	}
	return key, nil
}

// CheckKey refuses a key, kid, that names another algorithm than alg, is of
// another type than alg verifies with, or is on another curve than alg
// needs.
func CheckKey(key jwk.Key, kid string, alg jwa.SignatureAlgorithm, refusal error) error {
	if named, ok := key.Algorithm(); ok && named.String() != alg.String() {
		return fmt.Errorf("%w: kid %q is a key for %q, not %q", refusal, kid, named, alg)
	}
	kind, ok := keyKinds[alg.String()]
	if !ok {
		return fmt.Errorf("%w: %q is no algorithm a key is checked for", refusal, alg)
	}
	if key.KeyType() != kind.typ {
		return fmt.Errorf("%w: kid %q is a %s key, not one %q verifies with", refusal, kid, key.KeyType(), alg)
	}
	if kind.curve == (jwa.EllipticCurveAlgorithm{}) {
		return nil
	}
	c, ok := key.(interface {
		Crv() (jwa.EllipticCurveAlgorithm, bool)
	})
	if !ok {
		return fmt.Errorf("%w: kid %q names no curve", refusal, kid)
	}
	if crv, ok := c.Crv(); !ok || crv != kind.curve {
		return fmt.Errorf("%w: kid %q is not on %s, as %q needs", refusal, kid, kind.curve, alg)
	}
	return nil
}
