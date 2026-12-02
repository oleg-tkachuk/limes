package migrate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// sqlFormerFunctions are the functions a former owner of the version table
// hangs on it, each logging the role it runs as to plantLog: formerLogs as
// a CHECK or a DEFAULT, formerImmutable as an index or generated column's
// expression, formerTrigger as a trigger.
var sqlFormerFunctions = []string{
	`CREATE FUNCTION public.former_logs() RETURNS boolean LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN true; END $$`,
	`CREATE FUNCTION public.former_immutable(v pg_catalog.int4) RETURNS pg_catalog.int4 LANGUAGE plpgsql IMMUTABLE AS
  $$ BEGIN PERFORM public.former_logs(); RETURN v; END $$`,
	`CREATE FUNCTION public.former_trigger() RETURNS trigger LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN NEW; END $$`,
}

// shapeArm is what a former owner leaves on the version table that is none
// of a policy, a trigger on it, or a rule, whether it empties the table,
// which a DEFAULT needs to run at Setup's INSERT, and, for the shapes that
// run no code of their own, the remedy that clears it, from newRole's
// session, and the words of pgschema.NotOwnerRemedy that name it.
type shapeArm struct {
	name   string
	sql    []string
	empty  bool
	remedy []string
	named  string
}

// shapeArms are the hooks the version table can carry besides a policy, a
// trigger or a rule, each running code as whoever writes or reads it.
var shapeArms = []shapeArm{
	{name: "a CHECK", sql: []string{`ALTER TABLE ` + versionTable + ` ADD CONSTRAINT former_check CHECK (public.former_logs())`}},
	{name: "an expression index", sql: []string{`CREATE INDEX former_index ON ` + versionTable + ` ((public.former_immutable(version)))`}},
	{name: "a generated column", sql: []string{`ALTER TABLE ` + versionTable + ` ADD COLUMN former_generated pg_catalog.int4 GENERATED ALWAYS AS (public.former_immutable(version)) STORED`}},
	{name: "a DEFAULT", sql: []string{`ALTER TABLE ` + versionTable + ` ADD COLUMN former_default boolean DEFAULT public.former_logs()`}, empty: true},
	{name: "a child with a trigger", sql: []string{
		`CREATE TABLE public.former_child () INHERITS (` + versionTable + `)`,
		`INSERT INTO public.former_child VALUES (0)`,
		`CREATE TRIGGER former_child_trigger BEFORE UPDATE ON public.former_child FOR EACH ROW EXECUTE FUNCTION public.former_trigger()`,
		`GRANT SELECT, UPDATE ON public.former_child TO PUBLIC`,
	}},
	{name: "extended statistics", sql: []string{`CREATE STATISTICS public.former_stats ON (public.former_immutable(version)) FROM ` + versionTable},
		remedy: []string{"RESET ROLE", "REASSIGN OWNED BY " + formerRole + " TO " + newRole, "SET ROLE " + newRole, "DROP STATISTICS public.former_stats"}, named: "statistics object"},
	{name: "a typed table", sql: []string{`CREATE TYPE public.former_type AS (version pg_catalog.int4)`, `ALTER TABLE ` + versionTable + ` OF public.former_type`},
		remedy: []string{"ALTER TABLE " + versionTable + " NOT OF"}, named: "NOT OF"},
	{name: "an unlogged table", sql: []string{`ALTER TABLE ` + versionTable + ` SET UNLOGGED`},
		remedy: []string{"ALTER TABLE " + versionTable + " SET LOGGED"}, named: "SET LOGGED"},
	{name: "another table's foreign key", sql: []string{`CREATE TABLE public.former_ref (v pg_catalog.int4 REFERENCES ` + versionTable + ` (version))`},
		remedy: []string{"ALTER TABLE " + versionTable + " DROP CONSTRAINT " + versionPrimaryKey + " CASCADE", "ALTER TABLE " + versionTable + " ADD PRIMARY KEY (version)"}, named: "CASCADE"},
	{name: "a write granted on the table", sql: []string{`GRANT UPDATE, TRUNCATE, TRIGGER ON ` + versionTable + ` TO PUBLIC`},
		remedy: []string{"REVOKE ALL ON " + versionTable + " FROM PUBLIC"}, named: "REVOKE ALL"},
	{name: "a write granted on the column", sql: []string{`GRANT UPDATE (version), REFERENCES (version) ON ` + versionTable + ` TO PUBLIC`},
		remedy: []string{"REVOKE ALL ON " + versionTable + " FROM PUBLIC"}, named: "REVOKE ALL"},
}

// versionPrimaryKey is the name PostgreSQL gives the version table's
// primary key, which Setup does not name.
const versionPrimaryKey = "schema_version_pkey"

// Each shape that runs no code of its own is cleared by the step the
// refusal's remedy names for it, from the migrating role's session, and
// Run then migrates.
func TestEachShapesRemedyClearsIt(t *testing.T) {
	for _, arm := range shapeArms {
		if arm.remedy == nil {
			continue
		}
		t.Run(arm.name, func(t *testing.T) {
			if remedy := pgschema.NotOwnerRemedy; !strings.Contains(remedy, arm.named) {
				t.Errorf("the remedy %q does not name %s", remedy, arm.named)
			}
			conn := handOverShaped(t, arm)
			ctx := t.Context()
			if err := Run(ctx, conn, Options{}); !errors.Is(err, ErrSchemaOwner) {
				t.Fatalf("Run = %v, want ErrSchemaOwner", err)
			}
			for _, stmt := range arm.remedy {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Errorf("Run after the remedy = %v", err)
			}
		})
	}
}

// handOverShaped builds the store as formerRole, has it hang arm on the
// version table a step behind, and gives the schema and the version table
// to newRole, as the refusal's remedy says. It returns the owner
// connection, set to newRole.
func handOverShaped(t *testing.T, arm shapeArm) *pgx.Conn {
	t.Helper()
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, formerRole, newRole)
	if _, err := conn.Exec(ctx, "SET ROLE "+formerRole); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatalf("Run as the former migrating role: %v", err)
	}
	behind := "UPDATE ONLY " + versionTable + " SET version = version - 1"
	if arm.empty {
		behind = "DELETE FROM ONLY " + versionTable
	}
	steps := append(append(append([]string{}, sqlFormerFunctions...), arm.sql...), behind)
	for _, stmt := range steps {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, stmt := range []string{"RESET ROLE", "TRUNCATE " + plantLog, "ALTER SCHEMA " + schema + " OWNER TO " + newRole,
		"ALTER TABLE " + versionTable + " OWNER TO " + newRole, "SET ROLE " + newRole} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return conn
}

// wantNothingRan fails t if the planted code ran.
func wantNothingRan(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := t.Context()
	if _, err := conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	var ran int
	if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Errorf("another role's code ran %d times as the migrating role", ran)
	}
}

// A version table the migrating role owns, but which its former owner left
// with code of its own on it other than a policy, a trigger or a rule, is
// refused, by Run and by a tool's Setup, before it is read or written: the
// table must be as Setup made it.
func TestAVersionTableOnlyAsSetupMadeItIsMigrated(t *testing.T) {
	for _, arm := range shapeArms {
		t.Run(arm.name+" refused by Run", func(t *testing.T) {
			conn := handOverShaped(t, arm)
			if err := Run(t.Context(), conn, Options{}); !errors.Is(err, ErrSchemaOwner) {
				t.Errorf("Run = %v, want ErrSchemaOwner", err)
			}
			wantNothingRan(t, conn)
		})
		t.Run(arm.name+" refused by a tool", func(t *testing.T) {
			conn := handOverShaped(t, arm)
			_, err := conn.Exec(t.Context(), ddl.Setup())
			wantNotOwner(t, "Setup", err)
			wantNothingRan(t, conn)
		})
	}
}

// A version row the former owner keeps in a child table of its own is not
// the version Run trusts: the fast path does not read it, and the table is
// refused.
func TestRunTrustsNoVersionInAnotherRolesChildTable(t *testing.T) {
	arm := shapeArm{name: "a child holding the version", sql: []string{
		`CREATE TABLE public.former_child () INHERITS (` + versionTable + `)`,
		`INSERT INTO public.former_child SELECT version + 1 FROM ONLY ` + versionTable,
		`GRANT SELECT ON public.former_child TO PUBLIC`,
	}, empty: true}
	conn := handOverShaped(t, arm)
	if err := Run(t.Context(), conn, Options{}); !errors.Is(err, ErrSchemaOwner) {
		t.Errorf("Run = %v, want ErrSchemaOwner", err)
	}
}

// planterSchema is where planterRole puts the trigger function it hangs on
// the version table.
const planterSchema = "planted"

// sqlLateTrigger is the trigger planterRole, a member of the owning role
// (joinOwner), hangs on the version table while a step runs.
var sqlLateTrigger = []string{
	"SET ROLE " + planterRole,
	"CREATE SCHEMA IF NOT EXISTS " + planterSchema,
	`CREATE OR REPLACE FUNCTION ` + planterSchema + `.late() RETURNS trigger LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN NEW; END $$`,
	`CREATE TRIGGER late AFTER UPDATE ON ` + versionTable + ` FOR EACH ROW EXECUTE FUNCTION ` + planterSchema + `.late()`,
	"RESET ROLE",
}

// joinOwner makes planterRole a member of newRole, as a deployment whose
// roles share a group does: a member holds the owner's privileges, TRIGGER
// among them, which the version table's ACL does not show and the guard's
// owner check, being the role itself, does not refuse. It leaves conn set
// to newRole.
func joinOwner(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	for _, stmt := range []string{"RESET ROLE", "GRANT " + newRole + " TO " + planterRole, "SET ROLE " + newRole} {
		if _, err := conn.Exec(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// buildTo applies Setup and steps[:n] as the role conn is set to, as a
// tool would.
func buildTo(t *testing.T, conn *pgx.Conn, steps []ddl.Step, n int) {
	t.Helper()
	ctx := t.Context()
	if _, err := conn.Exec(ctx, ddl.Setup()); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	for _, s := range steps[:n] {
		if err := applyStep(ctx, conn, s); err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
	}
}

// lastStatementStep is the index of the last step run a statement at a
// time.
func lastStatementStep(t *testing.T, steps []ddl.Step) int {
	t.Helper()
	for i, step := range slices.Backward(steps) {
		if !step.InTransaction {
			return i
		}
	}
	t.Fatal("no step runs outside a transaction")
	return 0
}

// hangAfter runs hang once, right after the traced connection finishes
// the statement whose text is sql.
type hangAfter struct {
	sql  string
	hang func()
	hung bool
}

func (h *hangAfter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if !h.hung && d.SQL == h.sql {
		return context.WithValue(ctx, h, true)
	}
	return ctx
}

func (h *hangAfter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(h) != nil {
		h.hung = true
		h.hang()
	}
}

// A trigger a member of the owning role hangs on the version table
// after a step's guard passed runs nothing as the migrating role: the step
// writes its version only after checking the table again, under a lock no
// trigger can be made through.
func TestATriggerHungAfterTheGuardRunsNothing(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, newRole)
	steps, err := ddl.Steps()
	if err != nil {
		t.Fatal(err)
	}
	k := lastStatementStep(t, steps)
	if _, err := conn.Exec(ctx, "SET ROLE "+newRole); err != nil {
		t.Fatal(err)
	}
	buildTo(t, conn, steps, k)
	joinOwner(t, conn)
	if _, err := conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+planterSchema+" CASCADE") })
	tracer := &hangAfter{sql: steps[k].Statements()[0], hang: func() {
		for _, stmt := range sqlLateTrigger {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				t.Errorf("hang: %s: %v", stmt, err)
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
	if !tracer.hung {
		t.Fatalf("%s's guard was not sent on its own", steps[k].Name)
	}
	if !errors.Is(runErr, ErrSchemaOwner) {
		t.Errorf("Run = %v, want ErrSchemaOwner", runErr)
	}
	wantNothingRan(t, conn)
}

// sqlStateLockNotAvailable is lock_not_available, which a statement gets
// when lock_timeout passes waiting.
const sqlStateLockNotAvailable = "55P03"

// sqlShortLockWait bounds how long the planter waits for the version
// table's lock.
const sqlShortLockWait = "SET lock_timeout = '200ms'"

// Once the version guard passed, in the transaction it runs in, no other
// role can hang a trigger on the version table until that transaction ends.
func TestTheGuardHoldsTheVersionTableToTheEndOfItsTransaction(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, newRole)
	steps, err := ddl.Steps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SET ROLE "+newRole); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	joinOwner(t, conn)
	planter, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = planter.Close(context.Background())
		_, _ = conn.Exec(context.Background(), "RESET ROLE")
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+planterSchema+" CASCADE")
	})
	guard := steps[lastStatementStep(t, steps)].Statements()[0]
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, guard); err != nil {
			return err
		}
		_, err := planter.Exec(ctx, sqlShortLockWait)
		for _, stmt := range sqlLateTrigger {
			if err != nil {
				break
			}
			_, err = planter.Exec(ctx, stmt)
		}
		if pgErr := (*pgconn.PgError)(nil); !errors.As(err, &pgErr) || pgErr.Code != sqlStateLockNotAvailable {
			t.Errorf("a trigger hung while the guard's transaction is open: %v, want SQLSTATE %s", err, sqlStateLockNotAvailable)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// remedyDisableRLS is the step of the refusal's remedy that clears a
// version table's row-level security, which dropping its policies leaves on.
const remedyDisableRLS = "DISABLE ROW LEVEL SECURITY"

// Following the refusal's remedy after a hand-over clears the refusal: it
// names every step, disabling row-level security on the version table
// among them.
func TestTheRefusalsRemedyClearsIt(t *testing.T) {
	conn := handOver(t, true)
	ctx := t.Context()
	err := Run(ctx, conn, Options{})
	if !errors.Is(err, ErrSchemaOwner) || !strings.Contains(err.Error(), remedyDisableRLS) {
		t.Fatalf("Run = %v, want ErrSchemaOwner naming %s", err, remedyDisableRLS)
	}
	for _, stmt := range []string{"RESET ROLE",
		"REASSIGN OWNED BY " + formerRole + " TO " + newRole,
		"DROP POLICY former_policy ON " + versionTable,
		"DROP TRIGGER former_trigger ON " + versionTable,
		"ALTER TABLE " + versionTable + " " + remedyDisableRLS,
		"REVOKE ALL ON " + versionTable + " FROM PUBLIC",
		"SET ROLE " + newRole} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Errorf("Run after the remedy = %v", err)
	}
	if !strings.Contains(pgschema.NotOwnerRemedy, remedyDisableRLS) {
		t.Errorf("the guard's hint %q does not name %s", pgschema.NotOwnerRemedy, remedyDisableRLS)
	}
}

// splitSetup is Setup as a tool that sends one statement at a time splits
// it: what comes before the version guard, the guard, and what comes after.
func splitSetup(t *testing.T) (head, guard, tail string) {
	t.Helper()
	setup := ddl.Setup()
	start := strings.Index(setup, guardOpen)
	end := strings.Index(setup, guardClose)
	if start < 0 || end < start {
		t.Fatalf("Setup holds no version guard: %q", setup)
	}
	end += len(guardClose)
	return setup[:start], setup[start:end], setup[end:]
}

// guardOpen and guardClose begin and end each statement of the store's own
// that is a DO block.
const (
	guardOpen  = "DO $limes_version$"
	guardClose = "$limes_version$;"
)

// A trigger hung after Setup's guard, by a member of the owning role, on the
// version table, does not run when a tool sends Setup's statements one at a
// time: Setup writes the first version only after checking the table again,
// under the lock.
func TestATriggerHungAfterSetupsGuardRunsNothing(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, newRole)
	if _, err := conn.Exec(ctx, "SET ROLE "+newRole); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	joinOwner(t, conn)
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "RESET ROLE")
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+planterSchema+" CASCADE")
	})
	head, guard, tail := splitSetup(t)
	for _, stmt := range []string{head, guard} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	hang := append([]string{"RESET ROLE"}, sqlLateTrigger...)
	hang[len(hang)-2] = `CREATE TRIGGER late AFTER INSERT ON ` + versionTable + ` FOR EACH STATEMENT EXECUTE FUNCTION ` + planterSchema + `.late()`
	for _, stmt := range append(hang, "SET ROLE "+newRole) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("hang: %s: %v", stmt, err)
		}
	}
	_, err := conn.Exec(ctx, tail)
	wantNotOwner(t, "the rest of Setup", err)
	wantNothingRan(t, conn)
}

// A reader of the version holding its transaction open stops no step: the
// lock the guard and the record take conflicts with no read.
func TestAnOpenReaderOfTheVersionStopsNoStep(t *testing.T) {
	conn := planterDatabase(t)
	ctx := t.Context()
	migratingRoles(t, conn, newRole)
	for _, stmt := range []string{"SET ROLE " + newRole} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run(ctx, conn, Options{RuntimeRoles: []string{planterRole}}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "UPDATE "+versionTable+" SET version = version - 1"); err != nil {
		t.Fatal(err)
	}
	reader, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(context.Background()) })
	for _, stmt := range []string{"SET ROLE " + planterRole, "BEGIN", "SELECT version FROM " + versionTable} {
		if _, err := reader.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := conn.Exec(ctx, sqlShortLockWait); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Errorf("Run while a reader holds its transaction open = %v", err)
	}
}
