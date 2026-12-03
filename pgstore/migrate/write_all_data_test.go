package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// writesAllRole is a role granted pgschema.WriteAllDataRole, which writes
// the version table with no privilege on it that the table's ACL shows.
const writesAllRole = "limes_writes_all"

// newWritesAll creates writesAllRole on conn, a superuser's, as a member of
// pgschema.WriteAllDataRole, and drops it, and what it was granted in
// conn's database, after t.
func newWritesAll(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	role := pgx.Identifier{writesAllRole}.Sanitize()
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
	})
	for _, stmt := range []string{
		"DROP ROLE IF EXISTS " + role,
		"CREATE ROLE " + role + " NOSUPERUSER NOBYPASSRLS",
		"GRANT " + pgschema.WriteAllDataRole + " TO " + role,
	} {
		if _, err := conn.Exec(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// revokeWriteAll is the words of the remedy that take a membership of
// pgschema.WriteAllDataRole back, and sqlRevokeWritesAll that remedy for
// writesAllRole, which no revoke on the version table can stand in for.
const (
	revokeWriteAll     = "REVOKE " + pgschema.WriteAllDataRole
	sqlRevokeWritesAll = revokeWriteAll + " FROM " + writesAllRole
)

// A runtime role that may write every table through
// pgschema.WriteAllDataRole may write the version, a step past one never
// applied, so once it is granted the store is refused as for a write
// granted on the table: by Run, naming the role and how to take the
// membership back, and by Setup and a step, which a tool applies. Run
// migrates once the membership is revoked.
func TestARuntimeRoleThatWritesEveryTableIsRefused(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	newWritesAll(t, conn)
	opts := Options{RuntimeRoles: []string{writesAllRole}}
	if err := Run(ctx, conn, opts); err != nil {
		t.Fatalf("Run granting a member of %s for the first time = %v", pgschema.WriteAllDataRole, err)
	}
	err := Run(ctx, conn, opts)
	if !errors.Is(err, ErrSchemaOwner) {
		t.Fatalf("Run with a runtime role that is a member of %s = %v, want ErrSchemaOwner", pgschema.WriteAllDataRole, err)
	}
	for _, want := range []string{writesAllRole, revokeWriteAll} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %q, want it to name %q", err, want)
		}
	}
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{"Setup": ddl.Setup(), "a step": steps[len(steps)-1].SQL()} {
		_, err := conn.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != pgschema.SQLStateNotOwner {
			t.Errorf("%s with a runtime role that is a member of %s = %v, want SQLSTATE %s", name, pgschema.WriteAllDataRole, err, pgschema.SQLStateNotOwner)
			continue
		}
		if !strings.Contains(pgErr.Hint, writesAllRole) {
			t.Errorf("%s's hint %q does not name %s", name, pgErr.Hint, writesAllRole)
		}
	}
	if _, err := conn.Exec(ctx, sqlRevokeWritesAll); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, opts); err != nil {
		t.Errorf("Run after %s = %v", sqlRevokeWritesAll, err)
	}
}

// A member of pgschema.WriteAllDataRole holding no privilege on the
// version table — a managed service's administrative role is one — is no
// role the store is served as, and leaves the store to migrate.
func TestAMemberOfWriteAllDataWithNoGrantIsLeftAlone(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	newWritesAll(t, conn)
	for range 2 {
		if err := Run(ctx, conn, Options{}); err != nil {
			t.Fatalf("Run beside a member of %s granted nothing = %v", pgschema.WriteAllDataRole, err)
		}
	}
	if _, err := conn.Exec(ctx, ddl.Setup()); err != nil {
		t.Errorf("Setup beside a member of %s granted nothing = %v", pgschema.WriteAllDataRole, err)
	}
}
