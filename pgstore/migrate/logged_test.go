package migrate

import (
	"errors"
	"strings"
	"testing"
)

// loggedArm is a store relation left unlogged, as a former owner can leave
// it before the hand-over, and the remedy Run's refusal names for it.
type loggedArm struct {
	name string
	// unlog leaves the relations unlogged, the referencing tables first.
	unlog []string
	// named are the relations the refusal must name.
	named []string
	// remedy sets them logged again, the referenced tables first.
	remedy []string
}

var loggedArms = []loggedArm{
	{
		name:   "the revocations",
		unlog:  []string{"ALTER TABLE limes.revocations SET UNLOGGED"},
		named:  []string{"limes.revocations"},
		remedy: []string{"ALTER TABLE limes.revocations SET LOGGED"},
	},
	{
		name:   "the counter sequence",
		unlog:  []string{"ALTER SEQUENCE limes.counter_seq SET UNLOGGED"},
		named:  []string{"limes.counter_seq"},
		remedy: []string{"ALTER SEQUENCE limes.counter_seq SET LOGGED"},
	},
	{
		name: "the capabilities and the tables that reference them",
		unlog: []string{
			"ALTER TABLE limes.revocations SET UNLOGGED",
			"ALTER TABLE limes.biscuit_revocations SET UNLOGGED",
			"ALTER TABLE limes.exchanges SET UNLOGGED",
			"ALTER TABLE limes.capabilities SET UNLOGGED",
		},
		named: []string{"limes.capabilities", "limes.revocations", "limes.biscuit_revocations", "limes.exchanges"},
		remedy: []string{
			"ALTER TABLE limes.capabilities SET LOGGED",
			"ALTER TABLE limes.revocations SET LOGGED",
			"ALTER TABLE limes.biscuit_revocations SET LOGGED",
			"ALTER TABLE limes.exchanges SET LOGGED",
		},
	},
}

// A built store with a relation left unlogged is refused, whether or not it
// has steps left to run: crash recovery or a failover empties an unlogged
// table, and an emptied revocation table verifies what was revoked. The
// refusal names each relation, and setting them logged clears it.
func TestAnUnloggedStoreRelationIsRefused(t *testing.T) {
	for _, arm := range loggedArms {
		t.Run(arm.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Fatal(err)
			}
			for _, sql := range arm.unlog {
				if _, err := conn.Exec(ctx, sql); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			err := Run(ctx, conn, Options{})
			if !errors.Is(err, errNotLogged) {
				t.Fatalf("Run = %v, want errNotLogged", err)
			}
			for _, name := range arm.named {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("Run = %v, want %s named", err, name)
				}
			}
			for _, sql := range arm.remedy {
				if _, err := conn.Exec(ctx, sql); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Errorf("Run after the remedy = %v, want nil", err)
			}
		})
	}
}
