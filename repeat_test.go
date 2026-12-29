package limes_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/memstore"
)

// lossyStore records what it is given and, armed, loses the answer once, as
// a database does whose connection drops after COMMIT left.
type lossyStore struct {
	*memstore.Store
	lose    bool
	inserts int
	// hidden answers every GetRecord as a store scoped to another tenant.
	hidden bool
	// closed is what CheckTenant refuses every tenant with, nil for none.
	closed error
}

func (s *lossyStore) CheckTenant(context.Context, uuid.UUID) error { return s.closed }

func (s *lossyStore) Insert(ctx context.Context, req limes.InsertRequest) error {
	s.inserts++
	if err := s.Store.Insert(ctx, req); err != nil {
		return err
	}
	if s.lose {
		s.lose = false
		return limes.ErrOutcomeUnknown
	}
	return nil
}

func (s *lossyStore) GetRecord(ctx context.Context, id uuid.UUID) (limes.Record, error) {
	if s.hidden {
		return limes.Record{}, limes.ErrNotFound
	}
	return s.Store.GetRecord(ctx, id)
}

// repeatStack is an issuer over a lossyStore, on a clock the test moves.
type repeatStack struct {
	exampleStack
	store *lossyStore
	clock *reissueClock
}

func newRepeatStack(t *testing.T) repeatStack {
	t.Helper()
	clock := &reissueClock{now: time.Now()}
	records, err := memstore.NewStore(memstore.StoreConfig{Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	key, err := limes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := limes.NewSigner(limes.SignerConfig{KeyID: key.KeyID, Key: key.Private})
	if err != nil {
		t.Fatal(err)
	}
	store := &lossyStore{Store: records}
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: store, IssuerName: exampleIssuerName, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := limes.NewVerifier(limes.VerifierConfig{
		Keys: exampleKeys(key.KeyID, key.Public()), Revocations: records, TrustedIssuers: []string{exampleIssuerName}, Now: clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return repeatStack{
		issuer: issuer, verifier: verifier, records: records, tenantID: uuid.New(),
		store: store, clock: clock,
	}
}

// repeatTTL is how long the capabilities of these tests live, and
// repeatPause how long after the first try the second is sent.
const (
	repeatTTL   = 10 * time.Minute
	repeatPause = 3500 * time.Millisecond
)

// request is a root issuance naming an id.
func (s repeatStack) request() limes.IssueRequest {
	return limes.IssueRequest{
		ID: uuid.NewV7(), ClientID: exampleClientID, Session: "session-1", SubjectIssuer: "https://idp.example",
		IssuedBy: limes.Principal{Subject: "operator"},
		Subject:  limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: s.tenantID, Subject: "agent", Agent: &limes.AgentPrincipal{RunID: uuid.New()}},
		Audience: []string{exampleAudience}, TTL: repeatTTL,
		Caveats: limes.Caveats{Ops: []limes.Op{limes.OpGet, limes.OpShare}, Requests: limes.RequestCeiling{Max: 5}},
	}
}

// An Issue and a Delegate whose commit's answer was lost, sent again under
// the ID they named, return the capability the first try recorded: the
// caller holds its token, and nothing else was issued.
func TestARepeatedIssuanceReturnsTheOneOnRecord(t *testing.T) {
	ctx := t.Context()
	s := newRepeatStack(t)
	req := s.request()
	var parent limes.VerifiedCapability
	childID := uuid.NewV7()
	for _, tc := range []struct {
		name string
		id   uuid.UUID
		call func() (limes.IssueResult, error)
	}{
		{"Issue", req.ID, func() (limes.IssueResult, error) { return s.issuer.Issue(ctx, req) }},
		{"Delegate", childID, func() (limes.IssueResult, error) {
			// Longer than the parent lasts, so cut to its expiry on each try.
			return s.issuer.Delegate(ctx, limes.DelegateRequest{
				ID: childID, Parent: parent, Subject: limes.Principal{Type: limes.PrincipalTypeAgent, Subject: "worker"},
				InheritCaveats: true, TTL: repeatTTL,
			})
		}},
	} {
		s.store.lose = true
		if _, err := tc.call(); !errors.Is(err, limes.ErrOutcomeUnknown) {
			t.Fatalf("%s with its commit's answer lost: err = %v, want ErrOutcomeUnknown", tc.name, err)
		}
		s.clock.now = s.clock.now.Add(repeatPause)
		got, err := tc.call()
		if err != nil {
			t.Fatalf("%s sent again: %v", tc.name, err)
		}
		rec, err := s.records.GetRecord(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Capability.ID != tc.id || !reflect.DeepEqual(got.Capability, rec.Capability) {
			t.Errorf("%s sent again = %+v, want the capability on record %+v", tc.name, got.Capability, rec.Capability)
		}
		again, err := tc.call()
		if err != nil || again.Token != got.Token {
			t.Errorf("%s sent a third time: another token, or %v; want the same", tc.name, err)
		}
		parent = s.verified(got.Token)
	}
}

// An ID on record for another grant is refused, whatever differs, and the
// record stays as it was.
func TestARepeatedIDNamesOneGrant(t *testing.T) {
	ctx := t.Context()
	s := newRepeatStack(t)
	req := s.request()
	if _, err := s.issuer.Issue(ctx, req); err != nil {
		t.Fatal(err)
	}
	before, err := s.records.GetRecord(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*limes.IssueRequest){
		"tenant":         func(r *limes.IssueRequest) { r.Subject.TenantID = uuid.New() },
		"subject":        func(r *limes.IssueRequest) { r.Subject.Subject = "other" },
		"run":            func(r *limes.IssueRequest) { r.Subject.Agent = nil },
		"issued by":      func(r *limes.IssueRequest) { r.IssuedBy.Subject = "other" },
		"audience":       func(r *limes.IssueRequest) { r.Audience = []string{"other"} },
		"caveats":        func(r *limes.IssueRequest) { r.Caveats.Requests.Max++ },
		"ttl":            func(r *limes.IssueRequest) { r.TTL += time.Minute },
		"not before":     func(r *limes.IssueRequest) { r.NotBefore = s.clock.now.Add(time.Minute) },
		"client":         func(r *limes.IssueRequest) { r.ClientID = "other" },
		"key":            func(r *limes.IssueRequest) { r.ConfirmationJKT = "0ZcOCORZNYy-DWpqq30jZyJGHTN0d2HglBV3uiguA4I" },
		"session":        func(r *limes.IssueRequest) { r.Session = "session-2" },
		"subject issuer": func(r *limes.IssueRequest) { r.SubjectIssuer = "" },
		"on behalf of": func(r *limes.IssueRequest) {
			r.OnBehalfOf = &limes.Principal{Type: limes.PrincipalTypeUser, TenantID: r.Subject.TenantID, Subject: "user"}
		},
	} {
		other := req
		change(&other)
		res, err := s.issuer.Issue(ctx, other)
		if !errors.Is(err, limes.ErrAlreadyExists) || res.Token != "" {
			t.Errorf("another %s under the same ID: %v, token %q; want ErrAlreadyExists and no token", name, err, res.Token)
		}
	}
	if after, err := s.records.GetRecord(ctx, req.ID); err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("the record after the refused repeats = %+v, %v; want %+v", after, err, before)
	}
	s.store.hidden = true
	if _, err := s.issuer.Issue(ctx, req); !errors.Is(err, limes.ErrAlreadyExists) || errors.Is(err, limes.ErrNotFound) {
		t.Errorf("a repeat of a record the store does not show: err = %v, want ErrAlreadyExists", err)
	}
}

// A repeat hands out no token of a capability revoked or expired since.
func TestARepeatedIssuanceIsLive(t *testing.T) {
	ctx := t.Context()
	s := newRepeatStack(t)
	revoked, expired := s.request(), s.request()
	for _, req := range []limes.IssueRequest{revoked, expired} {
		if _, err := s.issuer.Issue(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.records.Revoke(ctx, limes.RevokeRequest{CapabilityID: revoked.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.issuer.Issue(ctx, revoked); !errors.Is(err, limes.ErrRevoked) {
		t.Errorf("a repeat of a revoked capability: err = %v, want ErrRevoked", err)
	}
	s.clock.now = s.clock.now.Add(repeatTTL)
	if _, err := s.issuer.Issue(ctx, expired); !errors.Is(err, limes.ErrExpired) {
		t.Errorf("a repeat of an expired capability: err = %v, want ErrExpired", err)
	}
}

// A capability on record is not signed again, by a repeat or by Reissue, for
// a tenant the store no longer mints for: it is refused as an issuance is.
func TestACapabilityOfAClosedTenantIsNotSignedAgain(t *testing.T) {
	ctx := t.Context()
	s := newRepeatStack(t)
	req := s.request()
	issued, err := s.issuer.Issue(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	child := limes.DelegateRequest{
		ID: uuid.NewV7(), Parent: s.verified(issued.Token), InheritCaveats: true,
		Subject: limes.Principal{Type: limes.PrincipalTypeAgent, Subject: "worker"},
	}
	if _, err := s.issuer.Delegate(ctx, child); err != nil {
		t.Fatal(err)
	}
	for closed, want := range map[error]error{
		limes.ErrUnknownTenant:    limes.ErrUnknownTenant,
		limes.ErrTenantDeleted:    limes.ErrTenantDeleted,
		limes.ErrTenantErased:     limes.ErrTenantGone,
		limes.ErrStoreUnavailable: limes.ErrStoreUnavailable,
		nil:                       nil,
	} {
		s.store.closed = closed
		for name, call := range map[string]func() (limes.IssueResult, error){
			"Issue":    func() (limes.IssueResult, error) { return s.issuer.Issue(ctx, req) },
			"Delegate": func() (limes.IssueResult, error) { return s.issuer.Delegate(ctx, child) },
			"Reissue":  func() (limes.IssueResult, error) { return s.issuer.Reissue(ctx, req.ID) },
		} {
			res, err := call()
			if !errors.Is(err, want) || errors.Is(err, limes.ErrRevoked) || (res.Token == "") != (want != nil) {
				t.Errorf("%s with the tenant refused as %v: err = %v, token %q; want %v", name, closed, err, res.Token, want)
			}
		}
	}
}

// An ID needs a store that reads records back: over any other, a request
// naming one is the server's misconfiguration, found before anything is
// recorded rather than at the repeat, as another grant's.
func TestARequestedIDNeedsAStoreThatReadsRecords(t *testing.T) {
	ctx := t.Context()
	s := newRepeatStack(t)
	issued, err := s.issuer.Issue(ctx, s.request())
	if err != nil {
		t.Fatal(err)
	}
	key, err := limes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := limes.NewSigner(limes.SignerConfig{KeyID: key.KeyID, Key: key.Private})
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: insertOnly{s.store}, IssuerName: exampleIssuerName, Now: s.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	req := s.request()
	child := limes.DelegateRequest{
		ID: uuid.NewV7(), Parent: s.verified(issued.Token), InheritCaveats: true,
		Subject: limes.Principal{Type: limes.PrincipalTypeAgent, Subject: "worker"},
	}
	before := s.store.inserts
	if _, err := issuer.Issue(ctx, req); !errors.Is(err, limes.ErrInvalidConfig) {
		t.Errorf("Issue naming an ID: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := issuer.Delegate(ctx, child); !errors.Is(err, limes.ErrInvalidConfig) {
		t.Errorf("Delegate naming an ID: err = %v, want ErrInvalidConfig", err)
	}
	if s.store.inserts != before {
		t.Errorf("the refused requests reached the store %d times", s.store.inserts-before)
	}
	req.ID, child.ID = uuid.Nil(), uuid.Nil()
	if _, err := issuer.Issue(ctx, req); err != nil {
		t.Errorf("Issue naming no ID: %v", err)
	}
	if _, err := issuer.Delegate(ctx, child); err != nil {
		t.Errorf("Delegate naming no ID: %v", err)
	}
}

// An ID is a UUIDv7, as a fresh one is: any other is refused before the
// store is asked.
func TestARequestedIDIsAUUIDv7(t *testing.T) {
	s := newRepeatStack(t)
	parentToken, err := s.issuer.Issue(t.Context(), s.request())
	if err != nil {
		t.Fatal(err)
	}
	before := s.store.inserts
	req := s.request()
	req.ID = uuid.New()
	if _, err := s.issuer.Issue(t.Context(), req); !errors.Is(err, limes.ErrInvalidRequest) {
		t.Errorf("Issue under a UUIDv4: err = %v, want ErrInvalidRequest", err)
	}
	_, err = s.issuer.Delegate(t.Context(), limes.DelegateRequest{
		ID: uuid.New(), Parent: s.verified(parentToken.Token), InheritCaveats: true,
		Subject: limes.Principal{Type: limes.PrincipalTypeAgent, Subject: "worker"},
	})
	if !errors.Is(err, limes.ErrInvalidRequest) {
		t.Errorf("Delegate under a UUIDv4: err = %v, want ErrInvalidRequest", err)
	}
	if s.store.inserts != before {
		t.Errorf("refused ids reached the store %d times", s.store.inserts-before)
	}
}
