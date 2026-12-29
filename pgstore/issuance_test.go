package pgstore

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// A capability issued where no tenant is in scope is refused by the store
// itself, and recorded in its tenant through ScopedIssuance, whatever
// tenant the caller's context names.
func TestScopedIssuanceRecordsInTheCapabilitysTenant(t *testing.T) {
	fresh(t)
	clock := newFakeClock()
	store, err := NewStore(Config{DB: app, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uuid.New()
	capability := func() limes.Capability {
		return limes.Capability{
			ID: uuid.New(), ExpiresAt: clock.Now().Add(rlsTTL),
			Subject: limes.Principal{Type: limes.PrincipalTypeUser, TenantID: tenant, Subject: "user"},
			Caveats: limes.Caveats{Ops: []limes.Op{limes.OpGet}, Requests: limes.RequestCeiling{Unlimited: true}},
		}
	}
	if err := store.Insert(t.Context(), limes.InsertRequest{Capability: capability()}); !errors.Is(err, limes.ErrScopeMismatch) {
		t.Fatalf("Insert with no tenant in scope = %v, want ErrScopeMismatch", err)
	}
	scoped := ScopedIssuance(store)
	for name, scope := range map[string]func(context.Context) context.Context{
		"no tenant in scope":      func(ctx context.Context) context.Context { return ctx },
		"another tenant in scope": func(ctx context.Context) context.Context { return WithTenant(ctx, uuid.New()) },
	} {
		c := capability()
		if err := scoped.Insert(scope(t.Context()), limes.InsertRequest{Capability: c}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := store.GetRecord(WithTenant(t.Context(), tenant), c.ID); err != nil {
			t.Errorf("%s: the record is not in its tenant: %v", name, err)
		}
		if revoked, err := scoped.IsRevoked(t.Context(), c.ID); err != nil || revoked {
			t.Errorf("%s: IsRevoked = %v, %v", name, revoked, err)
		}
	}
}

// An issuance whose COMMIT's answer was lost, sent again under its ID, is
// answered from the record, as this store reads it back, by the issuer
// behind a token endpoint; the same ID for another tenant is refused.
func TestScopedIssuanceRepeatsALostIssue(t *testing.T) {
	fresh(t)
	c := &cutter{}
	store, err := NewStore(Config{DB: cutPool(t, c)})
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
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: ScopedIssuance(store), IssuerName: "issuer"})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uuid.New()
	req := limes.IssueRequest{
		ID: uuid.NewV7(), ClientID: "client", Session: "session", SubjectIssuer: "https://idp.example",
		IssuedBy:   limes.Principal{Subject: "operator"},
		Subject:    limes.Principal{Type: limes.PrincipalTypeAgent, TenantID: tenant, Subject: "agent", Agent: &limes.AgentPrincipal{RunID: uuid.New()}},
		OnBehalfOf: &limes.Principal{Type: limes.PrincipalTypeUser, TenantID: tenant, Subject: "user"},
		Audience:   []string{"api"}, TTL: rlsTTL,
		Caveats: limes.Caveats{Ops: []limes.Op{limes.OpGet}, Requests: limes.RequestCeiling{Max: 1}},
	}
	c.armed.Store(true)
	if _, err := issuer.Issue(t.Context(), req); c.cut.Load() == 0 || !errors.Is(err, limes.ErrOutcomeUnknown) {
		t.Fatalf("Issue with its COMMIT's answer lost: %d cut, err = %v; want ErrOutcomeUnknown", c.cut.Load(), err)
	}
	again, err := issuer.Issue(t.Context(), req)
	if err != nil || again.Capability.ID != req.ID || again.Token == "" {
		t.Fatalf("Issue sent again = %+v, %v; want the capability on record", again.Capability, err)
	}
	other := req
	other.Subject.TenantID, other.OnBehalfOf = uuid.New(), nil
	if _, err := issuer.Issue(t.Context(), other); !errors.Is(err, limes.ErrAlreadyExists) {
		t.Errorf("the same ID for another tenant: err = %v, want ErrAlreadyExists", err)
	}
}

// Behind a token endpoint, a capability on record is not signed again once
// Config.CheckTenant refuses its tenant or its usage was erased, though it
// is still live.
func TestScopedIssuanceSignsNothingAgainForAClosedTenant(t *testing.T) {
	fresh(t)
	store, err := NewStore(Config{DB: app, CheckTenant: checkTenant})
	if err != nil {
		t.Fatal(err)
	}
	usage, err := NewUsageStore(Config{DB: app})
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
	issuer, err := limes.NewIssuer(limes.IssuerConfig{Signer: signer, Store: ScopedIssuance(store), IssuerName: "issuer"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		close func(tenant uuid.UUID) error
		want  error
	}{
		"deleted": {func(tenant uuid.UUID) error {
			_, err := owner.Exec(t.Context(), sqlDeleteTenant, tenant)
			return err
		}, limes.ErrTenantDeleted},
		"erased": {func(tenant uuid.UUID) error {
			_, err := usage.EraseTenantUsage(WithTenant(t.Context(), tenant), meter.EraseTenantUsageRequest{TenantID: tenant})
			return err
		}, limes.ErrTenantGone},
	} {
		tenant := newTenant(t)
		req := limes.IssueRequest{
			ID: uuid.NewV7(), ClientID: "client", IssuedBy: limes.Principal{Subject: "operator"},
			Subject:  limes.Principal{Type: limes.PrincipalTypeUser, TenantID: tenant, Subject: "user"},
			Audience: []string{"api"}, TTL: rlsTTL,
			Caveats: limes.Caveats{Ops: []limes.Op{limes.OpGet}, Requests: limes.RequestCeiling{Max: 1}},
		}
		calls := map[string]func() (limes.IssueResult, error){
			"Issue":   func() (limes.IssueResult, error) { return issuer.Issue(t.Context(), req) },
			"Reissue": func() (limes.IssueResult, error) { return issuer.Reissue(t.Context(), req.ID) },
		}
		if _, err := calls["Issue"](); err != nil {
			t.Fatal(err)
		}
		for call, again := range calls {
			if _, err := again(); err != nil {
				t.Errorf("%s again for a live tenant: %v", call, err)
			}
		}
		if err := tc.close(tenant); err != nil {
			t.Fatal(err)
		}
		for call, again := range calls {
			if res, err := again(); !errors.Is(err, tc.want) || res.Token != "" {
				t.Errorf("%s again for a tenant %s: err = %v, want %v and no token", call, name, err, tc.want)
			}
		}
	}
}
