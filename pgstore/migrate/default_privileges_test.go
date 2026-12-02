package migrate

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// defaultsAppRole is the application role the migrating role's default
// privileges give every table it creates to, as ddl.Grants gives a runtime
// role the tables of later steps.
const defaultsAppRole = "limes_defaults_app"

// sqlMigratorDefaults are default privileges a migrating role commonly
// holds: DML on every table it creates for an application role, and INSERT
// for every role.
var sqlMigratorDefaults = []string{
	"ALTER DEFAULT PRIVILEGES GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO " + pgx.Identifier{defaultsAppRole}.Sanitize(),
	"ALTER DEFAULT PRIVILEGES GRANT INSERT ON TABLES TO PUBLIC",
}

// sqlForeignWrites counts the privileges other than SELECT that a role
// other than the version table's owner holds on it.
const sqlForeignWrites = `SELECT count(*) FROM pg_catalog.pg_class c, pg_catalog.aclexplode(c.relacl) p
  WHERE c.oid = '` + versionTable + `'::pg_catalog.regclass
    AND p.grantee <> c.relowner AND p.privilege_type <> '` + pgschema.PrivilegeSelect + `'`

// sqlAppReads is whether defaultsAppRole may still read the version, as its
// default privileges let it.
const sqlAppReads = `SELECT pg_catalog.has_table_privilege('` + defaultsAppRole + `', '` + versionTable + `', '` + pgschema.PrivilegeSelect + `')`

// A fresh install by a migrating role whose default privileges give other
// roles writes on every table it creates succeeds, through Run and through
// a tool's Setup, and leaves no role but the owner more than SELECT on the
// version table: Setup takes back what those defaults put on the table it
// has just made.
func TestAFreshInstallUnderTheMigratorsDefaultPrivilegesSucceeds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		install func(context.Context, *pgx.Conn) error
	}{
		{"Run", func(ctx context.Context, conn *pgx.Conn) error { return Run(ctx, conn, Options{}) }},
		{"Setup", func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, ddl.Setup())
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			app := pgx.Identifier{defaultsAppRole}.Sanitize()
			migratingRoles(t, conn, newRole)
			t.Cleanup(func() {
				_, _ = conn.Exec(context.Background(), "RESET ROLE")
				_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+app)
				_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+app)
			})
			for _, stmt := range append([]string{"DROP ROLE IF EXISTS " + app, "CREATE ROLE " + app, "SET ROLE " + newRole}, sqlMigratorDefaults...) {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			if err := tc.install(ctx, conn); err != nil {
				t.Fatalf("%s under the migrator's default privileges = %v", tc.name, err)
			}
			var writes int
			if err := conn.QueryRow(ctx, sqlForeignWrites).Scan(&writes); err != nil {
				t.Fatal(err)
			}
			if writes != 0 {
				t.Errorf("other roles hold %d privileges other than SELECT on %s", writes, versionTable)
			}
			var reads bool
			if err := conn.QueryRow(ctx, sqlAppReads).Scan(&reads); err != nil {
				t.Fatal(err)
			}
			if !reads {
				t.Errorf("%s lost the SELECT its default privileges gave it on %s", defaultsAppRole, versionTable)
			}
		})
	}
}
