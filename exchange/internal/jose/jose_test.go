package jose

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
)

// errFamily stands for the error family a caller passes.
var errFamily = errors.New("refused")

// testKID names the keys the checks look up.
const testKID = "key-1"

// Every algorithm accepted has a key kind it is checked for, none is
// symmetric, and a caller changing its slice widens nothing.
func TestAlgorithmsHaveKeyKinds(t *testing.T) {
	for _, alg := range Algorithms() {
		if _, ok := keyKinds[alg]; !ok {
			t.Errorf("%s has no key kind", alg)
		}
		if strings.HasPrefix(alg, "HS") || alg == jwa.NoSignature().String() {
			t.Errorf("%s is accepted", alg)
		}
	}
	algs := Algorithms()
	algs[0] = jwa.HS256().String()
	if slices.Contains(Algorithms(), jwa.HS256().String()) {
		t.Error("Algorithms() changed with a caller's slice")
	}
}

// edKey is a fresh Ed25519 key pair as JWKs, the public one named testKID.
func edKey(t *testing.T) (private, public jwk.Key) {
	t.Helper()
	_, raw, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	private, err = jwk.Import[jwk.Key](raw)
	if err != nil {
		t.Fatal(err)
	}
	public, err = private.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := public.Set(jwk.KeyIDKey, testKID); err != nil {
		t.Fatal(err)
	}
	return private, public
}

// sign is payload signed compact with key under alg.
func sign(t *testing.T, payload []byte, alg jwa.SignatureAlgorithm, key jwk.Key) string {
	t.Helper()
	signed, err := jws.Sign(payload, jws.WithKey(alg, key))
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

// A compact JWS of a JSON object is parsed; any other token is refused in
// the caller's family.
func TestParseCompact(t *testing.T) {
	private, _ := edKey(t)
	claims := []byte(`{"iss":"a"}`)
	token := sign(t, claims, jwa.EdDSAEd25519(), private)
	headers, payload, err := ParseCompact(token, errFamily)
	if err != nil {
		t.Fatal(err)
	}
	if alg, _ := headers.Algorithm(); alg.String() != jwa.EdDSAEd25519().String() {
		t.Errorf("alg = %s", alg)
	}
	if string(payload) != string(claims) {
		t.Errorf("payload = %s", payload)
	}
	for name, bad := range map[string]string{
		"not a JWS":        "not.a.jws",
		"empty":            "",
		"a nested JWS":     sign(t, []byte(token), jwa.EdDSAEd25519(), private),
		"a payload string": sign(t, []byte(`"claims"`), jwa.EdDSAEd25519(), private),
	} {
		if _, _, err := ParseCompact(bad, errFamily); !errors.Is(err, errFamily) {
			t.Errorf("%s: err = %v, want the caller's family", name, err)
		}
	}
}

// A key is the one its kid names, of the kind its algorithm verifies with;
// every other is refused in the caller's family.
func TestKeyFor(t *testing.T) {
	_, public := edKey(t)
	set := jwk.NewSet()
	if err := set.AddKey(public); err != nil {
		t.Fatal(err)
	}
	if _, err := KeyFor(set, testKID, jwa.EdDSAEd25519(), errFamily); err != nil {
		t.Fatalf("the named key: %v", err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p384, err := jwk.Import[jwk.Key](ec.Public())
	if err != nil {
		t.Fatal(err)
	}
	named, err := public.Clone()
	if err != nil {
		t.Fatal(err)
	}
	if err := named.Set(jwk.AlgorithmKey, jwa.ES256()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		key  jwk.Key
		kid  string
		alg  jwa.SignatureAlgorithm
	}{
		{"no kid", public, "", jwa.EdDSAEd25519()},
		{"an unknown kid", public, "other", jwa.EdDSAEd25519()},
		{"another key type", public, testKID, jwa.RS256()},
		{"another curve", p384, testKID, jwa.ES256()},
		{"a key naming another algorithm", named, testKID, jwa.EdDSAEd25519()},
		{"a symmetric algorithm", public, testKID, jwa.HS256()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := jwk.NewSet()
			if err := tc.key.Set(jwk.KeyIDKey, testKID); err != nil {
				t.Fatal(err)
			}
			if err := set.AddKey(tc.key); err != nil {
				t.Fatal(err)
			}
			if _, err := KeyFor(set, tc.kid, tc.alg, errFamily); !errors.Is(err, errFamily) {
				t.Errorf("err = %v, want the caller's family", err)
			}
		})
	}
}
