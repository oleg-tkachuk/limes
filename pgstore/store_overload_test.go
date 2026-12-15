package pgstore

import (
	"context"
	"testing"

	"github.com/oleg-tkachuk/limes"
)

// overloadCopy is the Biscuit copy's revocation id the overload test
// revokes and then asks about.
const overloadCopy = "overload-copy"

// sqlPlantRevocationOverloads creates, in the store's own schema, overloads
// of its revocation functions that a role holding CREATE on it could add:
// each takes text where the store's takes uuid or bytea[], answers "not
// revoked", and is open to the store's role. An argument whose type the
// statement leaves unknown resolves to text, so a call that does not name
// its parameters' types runs these.
const sqlPlantRevocationOverloads = `
CREATE FUNCTION limes.is_revoked(target text, max_depth integer)
RETURNS TABLE (self boolean, deepest integer, in_chain boolean)
LANGUAGE sql AS 'SELECT false, 0, false';
CREATE FUNCTION limes.revocation_lineage(target text, max_depth integer)
RETURNS TABLE (self boolean, deepest integer, in_chain boolean, ancestors uuid[], known boolean)
LANGUAGE sql AS 'SELECT false, 0, false, ARRAY[]::uuid[], true';
CREATE FUNCTION limes.is_biscuit_revoked(revocation_ids text[])
RETURNS boolean LANGUAGE sql AS 'SELECT false';
GRANT EXECUTE ON FUNCTION limes.is_revoked(text, integer), limes.revocation_lineage(text, integer),
  limes.is_biscuit_revoked(text[]) TO ` + appUser

// sqlDropRevocationOverloads drops what sqlPlantRevocationOverloads made.
const sqlDropRevocationOverloads = `
DROP FUNCTION IF EXISTS limes.is_revoked(text, integer);
DROP FUNCTION IF EXISTS limes.revocation_lineage(text, integer);
DROP FUNCTION IF EXISTS limes.is_biscuit_revoked(text[])`

// The store's revocation answers come from its own functions, whatever
// overloads of them sit in its schema: each call names its parameters'
// types, so the exact signature wins over one taking text.
func TestRevocationAnswersResolveNoOverload(t *testing.T) {
	f := newTenantFixture(t)
	ctx := WithTenant(t.Context(), f.mine)
	if _, err := f.records.RevokeBiscuit(ctx, limes.RevokeBiscuitRequest{Copy: biscuitCopy(t, f.child.ID, []byte(overloadCopy))}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropRevocationOverloads); err != nil {
			t.Errorf("drop the overloads: %v", err)
		}
	})
	if _, err := owner.Exec(t.Context(), sqlPlantRevocationOverloads); err != nil {
		t.Fatalf("plant the overloads: %v", err)
	}

	if revoked, err := f.records.IsRevoked(t.Context(), f.child.ID); err != nil || !revoked {
		t.Errorf("IsRevoked of a revoked parent's child beside an overload = %v, %v; want revoked", revoked, err)
	}
	if a, err := f.records.RevocationLineage(t.Context(), f.child.ID); err != nil || !a.Revoked {
		t.Errorf("RevocationLineage of a revoked parent's child beside an overload = %+v, %v; want revoked", a, err)
	}
	if revoked, err := f.records.IsBiscuitRevoked(t.Context(), [][]byte{[]byte(overloadCopy)}); err != nil || !revoked {
		t.Errorf("IsBiscuitRevoked of a revoked copy beside an overload = %v, %v; want revoked", revoked, err)
	}
}
