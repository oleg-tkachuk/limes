package pgschema

import (
	"errors"
	"testing"
)

// A refusal appends the roles VersionTableGrantees read after its remedy,
// nothing when it read none, and why when they could not be read.
func TestGranteesFollowTheRemedy(t *testing.T) {
	names := `PUBLIC, "Writer"`
	failure := errors.New("connection reset")
	for _, tc := range []struct {
		name  string
		names *string
		err   error
		want  string
	}{
		{"none", nil, nil, ""},
		{"some", &names, nil, "; " + GranteesNamed + names},
		{"unread", nil, failure, "; " + GranteesUnnamed + failure.Error()},
	} {
		if got := Grantees(tc.names, tc.err); got != tc.want {
			t.Errorf("%s: Grantees = %q, want %q", tc.name, got, tc.want)
		}
	}
}
