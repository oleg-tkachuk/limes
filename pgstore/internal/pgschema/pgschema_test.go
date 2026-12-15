package pgschema

import "testing"

// A refusal appends the roles VersionTableGrantees read after its remedy,
// and nothing when it read none.
func TestGranteesFollowTheRemedy(t *testing.T) {
	names := `PUBLIC, "Writer"`
	for _, tc := range []struct {
		name  string
		names *string
		want  string
	}{
		{"none", nil, ""},
		{"some", &names, "; " + GranteesNamed + names},
	} {
		if got := Grantees(tc.names); got != tc.want {
			t.Errorf("%s: Grantees = %q, want %q", tc.name, got, tc.want)
		}
	}
}
