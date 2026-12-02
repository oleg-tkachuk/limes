package migrate

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// grantedOnVersion are privileges an owner may have granted a runtime role
// on the version table before Grants ran, at the table's level and the
// column's.
var grantedOnVersion = []string{
	"GRANT TRUNCATE, REFERENCES, TRIGGER ON " + versionTable + " TO " + runtimeRole,
	"GRANT UPDATE (version), REFERENCES (version) ON " + versionTable + " TO " + runtimeRole,
}

// Grants leaves a runtime role reads of the version table alone, whatever
// it held on it before, at the table's level or the column's.
func TestGrantsLeaveARuntimeRoleOnlyReadsOfTheVersion(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	role := pgx.Identifier{runtimeRole}.Sanitize()
	for _, stmt := range []string{"DROP ROLE IF EXISTS " + role, "CREATE ROLE " + role} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
	})
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	stmts, err := ddl.Grants([]string{runtimeRole})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range append(append([]string{}, grantedOnVersion...), stmts...) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, tc := range []struct {
		privilege, column string
		want              bool
	}{
		{"SELECT", "", true},
		{"TRUNCATE", "", false},
		{"REFERENCES", "", false},
		{"TRIGGER", "", false},
		{"UPDATE", pgschema.VersionColumn, false},
		{"REFERENCES", pgschema.VersionColumn, false},
	} {
		q, args := `SELECT pg_catalog.has_table_privilege($1, $2, $3)`, []any{runtimeRole, versionTable, tc.privilege}
		if tc.column != "" {
			q, args = `SELECT pg_catalog.has_column_privilege($1, $2, $3, $4)`, []any{runtimeRole, versionTable, tc.column, tc.privilege}
		}
		var got bool
		if err := conn.QueryRow(ctx, q, args...).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s %s after Grants: %v, want %v", tc.privilege, tc.column, got, tc.want)
		}
	}
	for range 2 {
		if err := Run(ctx, conn, Options{RuntimeRoles: []string{runtimeRole}}); err != nil {
			t.Fatalf("Run granting the runtime role: %v", err)
		}
	}
}

// writesOnVersion are writes an owner may have granted a runtime role on the
// version table before an upgrade to a pgstore whose guard refuses them.
var writesOnVersion = []string{
	"GRANT INSERT, TRUNCATE ON " + versionTable + " TO " + runtimeRole,
	"GRANT UPDATE (version) ON " + versionTable + " TO " + runtimeRole,
}

// An upgrade where a runtime role holds writes on the version table is
// migrated, at the last version and a step behind: under the lock Run takes
// back what its own grants would, before it checks the table, and leaves
// the role reads alone. A write another role holds is still refused.
func TestRunTakesBackItsRuntimeRolesWritesBeforeTheGuard(t *testing.T) {
	for _, tc := range []struct {
		name          string
		behind, other bool
	}{
		{name: "at the last version"},
		{name: "a step behind", behind: true},
		{name: "another role's write", other: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			role := pgx.Identifier{runtimeRole}.Sanitize()
			for _, stmt := range []string{"DROP ROLE IF EXISTS " + role, "CREATE ROLE " + role} {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() {
				_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
				_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
			})
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Fatal(err)
			}
			stmts := append([]string{}, writesOnVersion...)
			if tc.behind {
				stmts = append(stmts, "UPDATE "+versionTable+" SET version = version - 1")
			}
			if tc.other {
				stmts = append(stmts, "GRANT INSERT ON "+versionTable+" TO PUBLIC")
			}
			for _, stmt := range stmts {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			err := Run(ctx, conn, Options{RuntimeRoles: []string{runtimeRole}})
			if tc.other {
				if !errors.Is(err, ErrSchemaOwner) {
					t.Errorf("Run with another role's write = %v, want ErrSchemaOwner", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Run upgrading a store whose runtime role writes the version = %v", err)
			}
			for _, tc := range []struct {
				privilege, column string
				want              bool
			}{
				{pgschema.PrivilegeSelect, "", true},
				{"INSERT", "", false},
				{"TRUNCATE", "", false},
				{"UPDATE", pgschema.VersionColumn, false},
			} {
				q, args := `SELECT pg_catalog.has_table_privilege($1, $2, $3)`, []any{runtimeRole, versionTable, tc.privilege}
				if tc.column != "" {
					q, args = `SELECT pg_catalog.has_column_privilege($1, $2, $3, $4)`, []any{runtimeRole, versionTable, tc.column, tc.privilege}
				}
				var got bool
				if err := conn.QueryRow(ctx, q, args...).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Errorf("%s %s after Run: %v, want %v", tc.privilege, tc.column, got, tc.want)
				}
			}
		})
	}
}
