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

// groupRole owns the store's schema in TestARoleOfTheOwningGroupIsToldToSetRole,
// and memberRole, a member of it, migrates.
const (
	groupRole  = "limes_owning_group"
	memberRole = "limes_group_member"
)

// remedySetRole is what a refusal of a role that does not own the store
// tells it to do, among the rest.
const remedySetRole = "SET ROLE"

// wantNotOwner fails t unless err is the version guard refusing a schema or
// version table the role running it does not own.
func wantNotOwner(t *testing.T, what string, err error) {
	t.Helper()
	if pgErr := (*pgconn.PgError)(nil); !errors.As(err, &pgErr) || pgErr.Code != pgschema.SQLStateNotOwner {
		t.Errorf("%s = %v, want SQLSTATE %s", what, err, pgschema.SQLStateNotOwner)
	}
}

// A tool migrating as the role the schema was handed over to runs nothing
// of the version table's former owner: Setup, a transactional step and a
// non-transactional one each refuse the table first, before they read or
// write it.
func TestAToolRunsNothingOfTheVersionTablesFormerOwner(t *testing.T) {
	conn := handOver(t, true)
	ctx := t.Context()
	steps, err := ddl.Steps()
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, ddl.Setup())
	wantNotOwner(t, "Setup", err)
	last := steps[len(steps)-1]
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, last.SQL())
		return err
	})
	wantNotOwner(t, last.Name, err)
	for _, s := range steps {
		if !s.InTransaction {
			_, err = conn.Exec(ctx, s.Statements()[0])
			wantNotOwner(t, s.Name+" statement 1", err)
			break
		}
	}
	if _, err := conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	var ran int
	if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Errorf("the former owner's policy or trigger ran %d times as the tool's role", ran)
	}
}

// handAfter hands the version table to formerRole, armed, right after the
// traced connection reads the version for the nth time, once the
// transaction that read it has ended: the second read is the one under the
// lock, between Run's owner check and the first step it applies.
type handAfter struct {
	n, reads      int
	hand          func()
	armed, handed bool
}

// txIdle is the transaction status of a connection in no transaction.
const txIdle = 'I'

// readUnderLock is which read of the version handAfter hands the table
// over after: the first is the one before the lock.
const readUnderLock = 2

func (h *handAfter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if d.SQL != sqlReadVersion {
		return ctx
	}
	h.reads++
	h.armed = h.armed || h.reads == h.n
	return ctx
}

func (h *handAfter) TraceQueryEnd(_ context.Context, conn *pgx.Conn, _ pgx.TraceQueryEndData) {
	if h.armed && !h.handed && conn.PgConn().TxStatus() == txIdle {
		h.handed = true
		h.hand()
	}
}

// A version table handed to another role after Run checked its owner is
// refused by the step's own guard, as ErrSchemaOwner.
func TestRunRefusesAVersionTableHandedOverWhileItRuns(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, formerRole, newRole)
	if _, err := conn.Exec(ctx, "SET ROLE "+newRole); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatalf("Run as the migrating role: %v", err)
	}
	if _, err := conn.Exec(ctx, "UPDATE "+versionTable+" SET version = version - 1"); err != nil {
		t.Fatal(err)
	}
	tracer := &handAfter{n: readUnderLock, hand: func() {
		for _, stmt := range append([]string{"RESET ROLE", "ALTER TABLE " + versionTable + " OWNER TO " + formerRole, "GRANT USAGE ON SCHEMA " + schema + " TO " + formerRole, "SET ROLE " + formerRole}, sqlArmVersionTable...) {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				t.Errorf("hand over: %s: %v", stmt, err)
			}
		}
	}}
	cfg := conn.Config().Copy()
	cfg.Tracer = tracer
	migrator, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = migrator.Close(context.Background()) })
	if _, err := migrator.Exec(ctx, "SET ROLE "+newRole); err != nil {
		t.Fatal(err)
	}
	runErr := Run(ctx, migrator, Options{})
	if !tracer.handed {
		t.Fatal("the version table was not handed over: Run read no version")
	}
	if !errors.Is(runErr, ErrSchemaOwner) {
		t.Errorf("Run = %v, want ErrSchemaOwner", runErr)
	}
	if _, err := conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	var ran int
	if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Errorf("the new owner's policy or trigger ran %d times as the migrating role", ran)
	}
}

// A member of the group that owns the store is refused, as any other role
// is, and told to SET ROLE to the owner: by Run, and by the guard a tool
// runs.
func TestARoleOfTheOwningGroupIsToldToSetRole(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, groupRole, memberRole)
	for _, stmt := range []string{"GRANT " + groupRole + " TO " + memberRole, "SET ROLE " + groupRole} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatalf("Run as the owning group: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET ROLE "+memberRole); err != nil {
		t.Fatal(err)
	}
	err := Run(ctx, conn, Options{})
	if !errors.Is(err, ErrSchemaOwner) || !strings.Contains(err.Error(), remedySetRole) {
		t.Errorf("Run as a member of the owning group = %v, want ErrSchemaOwner naming %s", err, remedySetRole)
	}
	_, err = conn.Exec(ctx, ddl.Setup())
	wantNotOwner(t, "Setup as a member of the owning group", err)
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && !strings.Contains(pgErr.Hint, remedySetRole) {
		t.Errorf("the guard's hint %q does not name %s", pgErr.Hint, remedySetRole)
	}
}
