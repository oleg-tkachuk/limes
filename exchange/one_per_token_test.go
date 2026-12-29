package exchange

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
)

// racingExchanges is how many exchanges of one subject token race in the
// concurrency check.
const racingExchanges = 8

// longSubjectTTL is a subject token's lifetime past the issuer's default
// one, so a capability that takes the token's own lifetime is told apart.
const longSubjectTTL = time.Hour

// Exchanged again, a subject token yields the capability its first
// exchange issued: the same token, recorded once.
func TestOneCapabilityPerSubjectToken(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	first, err := f.ex.Exchange(t.Context(), request(token))
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.ex.Exchange(t.Context(), request(token))
	if err != nil {
		t.Fatal(err)
	}
	if first.Reissued || !second.Reissued {
		t.Errorf("Reissued = %v, %v; want false, then true", first.Reissued, second.Reissued)
	}
	if second.Token != first.Token || second.Capability.ID != first.Capability.ID {
		t.Errorf("the second exchange is capability %s; want the first's, %s, and its token", second.Capability.ID, first.Capability.ID)
	}
	if n := f.store.inserts.Load(); n != 1 {
		t.Errorf("%d capabilities recorded, want one", n)
	}
	other, err := f.ex.Exchange(t.Context(), request(f.idp.sign(t, typeAccessToken, accessClaims())))
	if err != nil || other.Capability.ID == first.Capability.ID || other.Reissued {
		t.Errorf("another subject token = %s, reissued %v, %v; want a capability of its own", other.Capability.ID, other.Reissued, err)
	}
}

// Exchanged again for other targets, a subject token is refused with
// ErrTargetExchanged, and the client is told why rather than only that the
// target was refused.
func TestASecondExchangeForOtherTargetsSaysSo(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	wide := request(token)
	wide.Resources = []string{toolResource, exchangeAudience}
	if _, err := f.ex.Exchange(t.Context(), wide); err != nil {
		t.Fatal(err)
	}
	_, err := f.ex.Exchange(t.Context(), request(token))
	if !errors.Is(err, ErrTargetExchanged) || !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("a second exchange for fewer targets: %v, want ErrTargetExchanged, an ErrInvalidTarget", err)
	}
	answer, ok := ErrorOf(err)
	if !ok || answer.Code != codeInvalidTarget || !strings.Contains(answer.Description, "exchanged already") {
		t.Errorf("ErrorOf = %+v, %v; want invalid_target saying the token was exchanged already", answer, ok)
	}
	if _, err := f.ex.Exchange(t.Context(), wide); err != nil {
		t.Errorf("the first targets again: %v, want the first capability", err)
	}
}

// Exchanges racing on one subject token, as replicas do, converge on one
// capability and one token.
func TestRacingExchangesConverge(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		tokens = map[string]int{}
	)
	for range racingExchanges {
		wg.Go(func() {
			res, err := f.ex.Exchange(t.Context(), request(token))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Errorf("a racing exchange: %v", err)
				return
			}
			tokens[res.Token]++
		})
	}
	wg.Wait()
	if len(tokens) != 1 {
		t.Errorf("racing exchanges handed out %d tokens, want one", len(tokens))
	}
}

// lostRace is an ExchangeStore that never finds the key and loses every
// claim to winner: the exchange that lost a race.
type lostRace struct{ winner uuid.UUID }

func (lostRace) ExchangedFor(context.Context, limes.ExchangeKey) (uuid.UUID, error) {
	return uuid.Nil(), limes.ErrNotFound
}

func (l lostRace) ClaimExchange(context.Context, limes.ClaimExchangeRequest) (uuid.UUID, bool, error) {
	return l.winner, false, nil
}

// An exchange that loses its claim hands out the winner's capability, not
// the one it issued.
func TestALostClaimHandsOutTheWinners(t *testing.T) {
	f := newFixture(t, fixtureConfig{noDPoP: true})
	winner, err := f.ex.Exchange(t.Context(), request(f.idp.sign(t, typeAccessToken, accessClaims())))
	if err != nil {
		t.Fatal(err)
	}
	f.ex.cfg.Exchanges = lostRace{winner: winner.Capability.ID}
	got, err := f.ex.Exchange(t.Context(), request(f.idp.sign(t, typeAccessToken, accessClaims())))
	if err != nil {
		t.Fatal(err)
	}
	if got.Capability.ID != winner.Capability.ID || got.Token != winner.Token || !got.Reissued {
		t.Errorf("the losing exchange = %s, reissued %v; want the winner's %s", got.Capability.ID, got.Reissued, winner.Capability.ID)
	}
}

// A revoked exchange stays revoked: exchanging its token again is refused,
// and issues nothing.
func TestARevokedExchangeIsNotIssuedAgain(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	first, err := f.ex.Exchange(t.Context(), request(token))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Revoke(t.Context(), limes.RevokeRequest{CapabilityID: first.Capability.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ex.Exchange(t.Context(), request(token)); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("an exchange of a revoked capability's token: err = %v, want ErrInvalidGrant", err)
	}
	if n := f.store.inserts.Load(); n != 1 {
		t.Errorf("%d capabilities recorded, want only the revoked one", n)
	}
}

// A subject token without a jti cannot be told from another, so it is
// refused rather than issued a capability of its own.
func TestASubjectTokenWithoutAJTIIsRefused(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, with(accessClaims(), map[string]any{claimJWTID: nil}))
	if _, err := f.ex.Exchange(t.Context(), request(token)); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

// The capability is bound to the first exchange's key: an exchange that
// proves another key, or none, is refused, as is a bound one of a bearer
// capability.
func TestTheCapabilityKeepsItsBinding(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	bound := request(token)
	bound.DPoP = proof(t, clientKey(t), "")
	if _, err := f.ex.Exchange(t.Context(), bound); err != nil {
		t.Fatal(err)
	}
	other := request(token)
	other.DPoP = proof(t, clientKey(t), "")
	if _, err := f.ex.Exchange(t.Context(), other); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("another key: err = %v, want ErrInvalidGrant", err)
	}
	if _, err := f.ex.Exchange(t.Context(), request(token)); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("no proof: err = %v, want ErrInvalidGrant", err)
	}
	bearerToken := f.idp.sign(t, typeAccessToken, accessClaims())
	if _, err := f.ex.Exchange(t.Context(), request(bearerToken)); err != nil {
		t.Fatal(err)
	}
	late := request(bearerToken)
	late.DPoP = proof(t, clientKey(t), "")
	if _, err := f.ex.Exchange(t.Context(), late); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("a proof for a bearer capability: err = %v, want ErrInvalidGrant", err)
	}
}

// An exchange asking for another audience than the capability's is
// refused: one subject token, one capability.
func TestAnotherAudienceIsRefused(t *testing.T) {
	f := newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	if _, err := f.ex.Exchange(t.Context(), request(token)); err != nil {
		t.Fatal(err)
	}
	elsewhere := request(token)
	elsewhere.Resources = []string{toolResource + "/other"}
	if _, err := f.ex.Exchange(t.Context(), elsewhere); !errors.Is(err, ErrInvalidTarget) {
		t.Errorf("err = %v, want ErrInvalidTarget", err)
	}
}

// A policy that names no lifetime gives the capability the subject token's
// own, not the issuer's default: one capability per token must last as long
// as it.
func TestTheCapabilityLivesAsLongAsTheToken(t *testing.T) {
	claims := with(accessClaims(), map[string]any{claimExpiry: testNow.Add(longSubjectTTL).Unix()})
	for name, tc := range map[string]struct {
		onePerToken bool
		want        time.Duration
	}{
		"one per token": {onePerToken: true, want: longSubjectTTL},
		"one each time": {onePerToken: false, want: limes.DefaultIssueTTL},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, fixtureConfig{onePerToken: tc.onePerToken, noDPoP: true})
			res, err := f.ex.Exchange(t.Context(), request(f.idp.sign(t, typeAccessToken, claims)))
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Capability.ExpiresAt.Sub(testNow); got != tc.want {
				t.Errorf("the capability lives %s, want %s", got, tc.want)
			}
		})
	}
}

// A policy that names no lifetime gives the capability the issuer's default
// one (IssuerConfig.DefaultTTL), capped at the subject token's remaining.
func TestTheIssuersDefaultLifetimeIsTheCapabilitys(t *testing.T) {
	claims := with(accessClaims(), map[string]any{claimExpiry: testNow.Add(longSubjectTTL).Unix()})
	for name, tc := range map[string]struct {
		issuerTTL, want time.Duration
	}{
		"shorter than the token": {issuerTTL: longSubjectTTL / 2, want: longSubjectTTL / 2},
		"longer than the token":  {issuerTTL: 2 * longSubjectTTL, want: longSubjectTTL},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, fixtureConfig{noDPoP: true, issuerTTL: tc.issuerTTL})
			res, err := f.ex.Exchange(t.Context(), request(f.idp.sign(t, typeAccessToken, claims)))
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Capability.ExpiresAt.Sub(testNow); got != tc.want {
				t.Errorf("the capability lives %s, want %s", got, tc.want)
			}
		})
	}
}

// decide is readPolicy with change applied to each decision.
func decide(f **fixture, change func(g Grant, issue *limes.IssueRequest)) Policy {
	return func(ctx context.Context, g Grant) (Decision, error) {
		d, err := (*f).readPolicy(ctx, g)
		change(g, &d.Issue)
		return d, err
	}
}

// The clients and scope the policies below tell apart.
const (
	wideClient   = "wide-client"
	narrowClient = "narrow-client"
	writeScope   = "tools:write"
	readScope    = "tools:read"
)

// A subject token's capability is handed back only within what the policy
// grants this exchange: never to a client, for scopes or under a policy that
// is granted less, on any axis of the caveats.
func TestAWiderCapabilityIsNotHandedBack(t *testing.T) {
	const unit = "USD"
	for name, tc := range map[string]struct{ wide, narrow func(c *limes.Caveats) }{
		"ops": {
			wide:   func(c *limes.Caveats) { c.Ops = []limes.Op{limes.OpGet, limes.OpDelete} },
			narrow: func(*limes.Caveats) {},
		},
		"resources": {
			wide:   func(*limes.Caveats) {},
			narrow: func(c *limes.Caveats) { c.ResourcePrefixes = []string{toolResource + "/public/"} },
		},
		"requests": {
			wide:   func(c *limes.Caveats) { c.Requests = limes.RequestCeiling{Max: 2} },
			narrow: func(c *limes.Caveats) { c.Requests = limes.RequestCeiling{Max: 1} },
		},
		"budget": {
			wide:   func(c *limes.Caveats) { c.Budget = limes.BudgetCeiling{Max: 2, UnitCode: unit} },
			narrow: func(c *limes.Caveats) { c.Budget = limes.BudgetCeiling{Max: 1, UnitCode: unit} },
		},
		"source networks": {
			wide:   func(*limes.Caveats) {},
			narrow: func(c *limes.Caveats) { c.SourceIPCIDR = []string{"192.0.2.0/24"} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			var f *fixture
			f = newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true, policy: decide(&f, func(g Grant, issue *limes.IssueRequest) {
				if g.Client.ID == wideClient {
					tc.wide(&issue.Caveats)
				} else {
					tc.narrow(&issue.Caveats)
				}
			})})
			token := f.idp.sign(t, typeAccessToken, accessClaims())
			wide, narrow := request(token), request(token)
			wide.Client.ID, narrow.Client.ID = wideClient, narrowClient
			first, err := f.ex.Exchange(t.Context(), wide)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := f.ex.Exchange(t.Context(), narrow); !errors.Is(err, ErrInvalidGrant) || got.Token != "" {
				t.Errorf("a client granted less: token %q, err = %v; want none and ErrInvalidGrant", got.Token, err)
			}
			if again, err := f.ex.Exchange(t.Context(), wide); err != nil || again.Token != first.Token {
				t.Errorf("the first client again: err = %v, want the first token", err)
			}

			// The other way round, the capability allows less than is granted.
			token = f.idp.sign(t, typeAccessToken, accessClaims())
			wide.SubjectToken, narrow.SubjectToken = token, token
			if first, err = f.ex.Exchange(t.Context(), narrow); err != nil {
				t.Fatal(err)
			}
			if again, err := f.ex.Exchange(t.Context(), wide); err != nil || again.Token != first.Token || !again.Reissued {
				t.Errorf("a client granted more: err = %v, want the first token", err)
			}
		})
	}
}

// One client that asks for fewer scopes the second time is not handed the
// capability its wider request was granted.
func TestFewerScopesAreNotAnsweredWithAWiderCapability(t *testing.T) {
	var f *fixture
	f = newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true, policy: decide(&f, func(g Grant, issue *limes.IssueRequest) {
		if slices.Contains(g.Scopes, writeScope) {
			issue.Caveats.Ops = []limes.Op{limes.OpGet, limes.OpPut}
		}
	})})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	write, read := request(token), request(token)
	write.Scopes, read.Scopes = []string{writeScope}, []string{readScope}
	if _, err := f.ex.Exchange(t.Context(), write); err != nil {
		t.Fatal(err)
	}
	_, err := f.ex.Exchange(t.Context(), read)
	if !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("err = %v, want ErrInvalidGrant", err)
	}
	if answer, ok := ErrorOf(err); !ok || answer.Code != codeInvalidGrant {
		t.Errorf("ErrorOf = %+v, %v; want invalid_grant", answer, ok)
	}
}

// A capability issued to one holder is not handed to another the policy
// names, while an agent's new run is the same holder.
func TestAnotherHoldersCapabilityIsNotHandedBack(t *testing.T) {
	agent := func(g Grant, issue *limes.IssueRequest) {
		user := issue.Subject
		issue.OnBehalfOf = &user
		issue.Subject = limes.Principal{
			Type: limes.PrincipalTypeAgent, TenantID: user.TenantID, Subject: "agent",
			Agent: &limes.AgentPrincipal{RunID: uuid.New()},
		}
	}
	for name, tc := range map[string]struct {
		change func(g Grant, issue *limes.IssueRequest)
		want   error
	}{
		"another subject": {func(g Grant, issue *limes.IssueRequest) { issue.Subject.Subject = g.Client.ID }, ErrInvalidGrant},
		"another client":  {func(g Grant, issue *limes.IssueRequest) { issue.ClientID = g.Client.ID }, ErrInvalidGrant},
		"another run":     {agent, nil},
		"on behalf, or not": {func(g Grant, issue *limes.IssueRequest) {
			if g.Client.ID == wideClient {
				user := issue.Subject
				issue.OnBehalfOf = &user
			}
		}, ErrInvalidGrant},
	} {
		t.Run(name, func(t *testing.T) {
			var f *fixture
			f = newFixture(t, fixtureConfig{onePerToken: true, noDPoP: true, policy: decide(&f, tc.change)})
			token := f.idp.sign(t, typeAccessToken, accessClaims())
			first, second := request(token), request(token)
			first.Client.ID, second.Client.ID = wideClient, narrowClient
			if _, err := f.ex.Exchange(t.Context(), first); err != nil {
				t.Fatal(err)
			}
			if _, err := f.ex.Exchange(t.Context(), second); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// An exchange that loses its claim is held to its own policy's decision as
// one that finds the capability on record is.
func TestALostClaimIsHeldToThePolicy(t *testing.T) {
	var f *fixture
	f = newFixture(t, fixtureConfig{noDPoP: true, policy: decide(&f, func(g Grant, issue *limes.IssueRequest) {
		if g.Client.ID == wideClient {
			issue.Caveats.Ops = []limes.Op{limes.OpGet, limes.OpDelete}
		}
	})})
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	wide, narrow := request(token), request(token)
	wide.Client.ID, narrow.Client.ID = wideClient, narrowClient
	winner, err := f.ex.Exchange(t.Context(), wide)
	if err != nil {
		t.Fatal(err)
	}
	f.ex.cfg.Exchanges = lostRace{winner: winner.Capability.ID}
	if _, err := f.ex.Exchange(t.Context(), narrow); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}
