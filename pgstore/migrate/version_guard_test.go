package migrate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// planterRole is a role with CREATE on the database and nothing of the
// store's, and plantLog the table the code it plants writes to when it runs,
// as whoever runs it.
const (
	planterRole = "limes_planter"
	plantLog    = "public.plant_log"
)

// sqlPlantLogged is how many times the planted code ran.
const sqlPlantLogged = `SELECT count(*) FROM ` + plantLog

// sqlLockStatement marks the statement Run takes the migration lock with:
// nothing it sends from there on reads a schema another role could plant.
const sqlLockStatement = "advisory_lock"

// planterDatabase is a fresh database, a connection to it as its owner,
// planterRole with CREATE on it, and plantLog, which every role may write.
func planterDatabase(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := freshConn(t)
	ctx := t.Context()
	role := pgx.Identifier{planterRole}.Sanitize()
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
	})
	for _, stmt := range []string{
		"DROP ROLE IF EXISTS " + role,
		"CREATE ROLE " + role,
		"GRANT CREATE ON DATABASE " + freshDatabase + " TO " + role,
		"CREATE TABLE " + plantLog + " (who text)",
		"GRANT INSERT ON " + plantLog + " TO PUBLIC",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return conn
}

// sqlPlantSchema is the store's schema as planterRole makes it: a view in
// place of the version table, reporting version, over a function that logs
// each time it runs.
func sqlPlantSchema(version int) []string {
	return []string{
		"SET ROLE " + planterRole,
		"CREATE SCHEMA " + schema,
		"GRANT USAGE ON SCHEMA " + schema + " TO PUBLIC",
		fmt.Sprintf(`CREATE FUNCTION %s.planted() RETURNS pg_catalog.int4 LANGUAGE sql AS
  'INSERT INTO %s VALUES (current_user) RETURNING %d'`, schema, plantLog, version),
		"CREATE VIEW " + versionTable + " AS SELECT " + schema + ".planted() AS version",
		"GRANT SELECT ON " + versionTable + " TO PUBLIC",
		"RESET ROLE",
	}
}

// plantAfter plants the schema once, right after the nth statement the
// traced connection finishes, unless that statement took the migration
// lock; planted says whether it did, and passed whether the lock came first.
type plantAfter struct {
	n, seen         int
	plant           func()
	planted, passed bool
}

func (p *plantAfter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	p.seen++
	if p.seen == p.n && strings.Contains(d.SQL, sqlLockStatement) {
		p.passed = true
	}
	return ctx
}

func (p *plantAfter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	if p.seen == p.n && !p.passed && !p.planted {
		p.planted = true
		p.plant()
	}
}

// A schema of the store's name another role creates while Run runs, with a
// view in place of the version table, runs nothing of that role's: Run
// reads no table of a schema before it holds the lock and owns the schema,
// wherever between its statements the other role's schema lands, and it
// refuses the schema as another role's.
func TestRunReadsNothingOfASchemaAnotherRoleCreatesWhileItRuns(t *testing.T) {
	for name, version := range map[string]int{"at the last version": pgschema.Version, "behind": 1} {
		t.Run(name, func(t *testing.T) {
			for n, planted := 1, true; planted; n++ {
				t.Run(fmt.Sprintf("after statement %d", n), func(t *testing.T) {
					planted = plantAndRun(t, n, version)
				})
			}
		})
	}
}

// plantAndRun runs Run on a fresh database while planterRole plants the
// store's schema right after Run's nth statement, and fails t if the planted
// code ran or Run took the schema; it reports whether it planted, false once
// the lock comes first.
func plantAndRun(t *testing.T, n, version int) bool {
	t.Helper()
	conn := planterDatabase(t)
	ctx := t.Context()
	planter, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = planter.Close(context.Background()) })
	tracer := &plantAfter{n: n, plant: func() {
		for _, stmt := range sqlPlantSchema(version) {
			if _, err := planter.Exec(ctx, stmt); err != nil {
				t.Errorf("plant: %s: %v", stmt, err)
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
	runErr := Run(ctx, migrator, Options{})
	if !tracer.planted {
		return false
	}
	var ran int
	if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Errorf("the other role's code ran %d times as the migrator", ran)
	}
	if !errors.Is(runErr, ErrSchemaOwner) {
		t.Errorf("Run = %v, want ErrSchemaOwner", runErr)
	}
	return true
}

// probeStepsAfter are a transactional and a non-transactional step past
// steps, as a later release adds them.
func probeStepsAfter(steps []ddl.Step) []ddl.Step {
	next := len(steps) + 1
	return append(steps,
		ddl.Step{Version: next, Name: "probe_in_a_transaction", Migration: "SELECT 1;", InTransaction: true},
		ddl.Step{Version: next + 1, Name: "probe_outside_one", Migration: "SELECT 1;"},
	)
}

// sqlRuntimeView is a view the runtime role makes of the version it may
// read, for its own session alone: it needs no CREATE anywhere.
const sqlRuntimeView = `CREATE TEMP VIEW seen_version AS SELECT version FROM ` + versionTable

// A view a runtime role makes of the version column stops no later step:
// a step records its version with the migrator's rights on the table alone,
// whatever reads it.
func TestARuntimeRolesViewOfTheVersionStopsNoLaterStep(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	role := pgx.Identifier{runtimeRole}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP ROLE IF EXISTS "+role); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE ROLE "+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
	})
	if err := Run(ctx, conn, Options{RuntimeRoles: []string{runtimeRole}}); err != nil {
		t.Fatal(err)
	}
	reader, err := pgx.ConnectConfig(ctx, conn.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(context.Background()) })
	for _, stmt := range []string{"SET ROLE " + role, sqlRuntimeView} {
		if _, err := reader.Exec(ctx, stmt); err != nil {
			t.Fatalf("as the runtime role: %s: %v", stmt, err)
		}
	}
	steps, err := ddl.Steps()
	if err != nil {
		t.Fatal(err)
	}
	later := probeStepsAfter(steps)
	if err := runAll(ctx, conn, later); err != nil {
		t.Fatalf("steps past a runtime role's view of the version: %v", err)
	}
	if v, ok, err := schemaVersion(ctx, conn); err != nil || !ok || v != len(later) {
		t.Errorf("version = %d (read %v, %v), want %d", v, ok, err, len(later))
	}
}

// compositeSchema holds a type named int4 that is no domain, with casts to
// and from the catalog's int4 that log each time they run.
const compositeSchema = "migrate_composite"

// sqlCreateComposite creates compositeSchema; fromBody is what its cast to
// the catalog's int4 returns.
func sqlCreateComposite(fromBody string) string {
	return `
CREATE SCHEMA ` + compositeSchema + `;
CREATE TYPE ` + compositeSchema + `.int4 AS (v pg_catalog.int4);
CREATE FUNCTION ` + compositeSchema + `.to_composite(pg_catalog.int4) RETURNS ` + compositeSchema + `.int4
  LANGUAGE plpgsql AS $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN ROW($1); END $$;
CREATE FUNCTION ` + compositeSchema + `.from_composite(` + compositeSchema + `.int4) RETURNS pg_catalog.int4
  LANGUAGE plpgsql AS $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN ` + fromBody + `; END $$;
CREATE CAST (pg_catalog.int4 AS ` + compositeSchema + `.int4) WITH FUNCTION ` + compositeSchema + `.to_composite(pg_catalog.int4) AS ASSIGNMENT;
CREATE CAST (` + compositeSchema + `.int4 AS pg_catalog.int4) WITH FUNCTION ` + compositeSchema + `.from_composite(` + compositeSchema + `.int4) AS ASSIGNMENT;`
}

// sqlBindVersionToComposite gives the version column the composite int4, as
// Setup did before it named the catalog's type on a path that listed
// compositeSchema first, without running its casts.
const sqlBindVersionToComposite = `ALTER TABLE ` + versionTable + ` ALTER COLUMN version TYPE ` +
	compositeSchema + `.int4 USING ROW(version)::` + compositeSchema + `.int4; TRUNCATE ` + plantLog

// applyUntilRefused applies steps as a tool does, and returns the first
// step's error.
func applyUntilRefused(ctx context.Context, conn *pgx.Conn, steps []Step) error {
	for _, s := range steps {
		if !s.InTransaction {
			for _, stmt := range s.Statements() {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					return err
				}
			}
			continue
		}
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, s.SQL())
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// A version column bound to a type named int4 that is no domain over the
// catalog's is refused unread, on the way up through Run and through a
// tool: none of that type's casts runs, whatever they would report, and
// Run does not take the column's word that the schema is current.
func TestAVersionColumnOfAnotherTypeIsRefusedUnread(t *testing.T) {
	for castName, fromBody := range map[string]string{
		"a cast that passes the value":         "($1).v",
		"a cast that reports the last version": fmt.Sprint(pgschema.Version),
	} {
		for upgrade, run := range map[string]func(context.Context, *pgx.Conn, []Step) error{
			"Run":    func(ctx context.Context, conn *pgx.Conn, _ []Step) error { return Run(ctx, conn, Options{}) },
			"a tool": applyUntilRefused,
		} {
			t.Run(castName+"/"+upgrade, func(t *testing.T) {
				conn := planterDatabase(t)
				ctx := t.Context()
				t.Cleanup(func() {
					_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+compositeSchema+" CASCADE")
				})
				steps, err := Steps()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(ctx, Setup()); err != nil {
					t.Fatal(err)
				}
				applySteps(t, conn, steps[:halfway])
				for _, stmt := range []string{sqlCreateComposite(fromBody), sqlBindVersionToComposite} {
					if _, err := conn.Exec(ctx, stmt); err != nil {
						t.Fatalf("bind the version column to the composite: %v", err)
					}
				}
				err = run(ctx, conn, steps[halfway:])
				if err == nil {
					t.Error("an upgrade past a version column of another type succeeded")
				}
				if upgrade == "Run" && !errors.Is(err, limes.ErrInvalidConfig) {
					t.Errorf("Run = %v, want ErrInvalidConfig", err)
				}
				var ran int
				if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
					t.Fatal(err)
				}
				if ran != 0 {
					t.Errorf("the composite's casts ran %d times", ran)
				}
			})
		}
	}
}

// Every statement a tool sends of a step outside a transaction is one
// statement, which a tool that prepares each one, over the extended
// protocol, runs as well: the version guard, each of the migration's, and
// the version record.
func TestStepsRunAStatementAtATimeOverTheExtendedProtocol(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, Setup()); err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if s.InTransaction {
			applySteps(t, conn, []Step{s})
			continue
		}
		for _, stmt := range s.Statements() {
			if _, err := conn.PgConn().ExecParams(ctx, stmt, nil, nil, nil, nil).Close(); err != nil {
				t.Fatalf("%s over the extended protocol: %v: %q", s.Name, err, stmt)
			}
		}
	}
	if v, ok, err := schemaVersion(ctx, conn); err != nil || !ok || v != len(steps) {
		t.Errorf("version = %d (read %v, %v), want %d", v, ok, err, len(steps))
	}
}

// The roles of a hand-over of the store's schema: formerRole migrated it
// first and keeps its tables, newRole is given the schema with ALTER
// SCHEMA ... OWNER TO and migrates after.
const (
	formerRole = "limes_former_migrator"
	newRole    = "limes_new_migrator"
)

// sqlArmVersionTable is what formerRole leaves on the version table it
// still owns: a row-level policy and a trigger, each logging the role it
// runs as to plantLog, and the table open to every role.
var sqlArmVersionTable = []string{
	`CREATE FUNCTION public.former_logs() RETURNS boolean LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN true; END $$`,
	`CREATE FUNCTION public.former_trigger() RETURNS trigger LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO ` + plantLog + ` VALUES (current_user); RETURN NEW; END $$`,
	`ALTER TABLE ` + versionTable + ` ENABLE ROW LEVEL SECURITY`,
	`CREATE POLICY former_policy ON ` + versionTable + ` USING (public.former_logs())`,
	`CREATE TRIGGER former_trigger BEFORE INSERT OR UPDATE ON ` + versionTable + ` FOR EACH ROW EXECUTE FUNCTION public.former_trigger()`,
	`GRANT SELECT, INSERT, UPDATE ON ` + versionTable + ` TO PUBLIC`,
}

// migratingRoles creates roles on conn's database, each NOSUPERUSER
// NOBYPASSRLS with CREATE on the database and on public, as a role that
// migrates the store has, and drops them and what they own after t.
func migratingRoles(t *testing.T, conn *pgx.Conn, roles ...string) {
	t.Helper()
	ctx := t.Context()
	for _, r := range roles {
		role := pgx.Identifier{r}.Sanitize()
		t.Cleanup(func() {
			_, _ = conn.Exec(context.Background(), "RESET ROLE")
			_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
			_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
		})
		for _, stmt := range []string{"DROP ROLE IF EXISTS " + role, "CREATE ROLE " + role + " NOSUPERUSER NOBYPASSRLS", "GRANT CREATE ON DATABASE " + freshDatabase + " TO " + role, "GRANT CREATE ON SCHEMA public TO " + role} {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
}

// handOver builds the store as formerRole, arms the version table, and
// gives the schema to newRole, as an operator changing the migrating role
// does; behind leaves one step to apply. It returns the database's owner
// connection, set to newRole.
func handOver(t *testing.T, behind bool) *pgx.Conn {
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
	for _, stmt := range sqlArmVersionTable {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if behind {
		if _, err := conn.Exec(ctx, "UPDATE "+versionTable+" SET version = version - 1"); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{"RESET ROLE", "TRUNCATE " + plantLog, "ALTER SCHEMA " + schema + " OWNER TO " + newRole, "SET ROLE " + newRole} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return conn
}

// A role that owns the version table inside the migrating role's schema —
// the former migrating role, after the schema alone was handed over — runs
// nothing as the migrating role: Run reads and writes no version table it
// does not own, or that carries a policy or a trigger, and refuses it
// (version_shape_test.go has the rest of what it may carry).
func TestRunRunsNothingOfTheVersionTablesFormerOwner(t *testing.T) {
	for name, behind := range map[string]bool{"at the last version": false, "a step behind": true} {
		t.Run(name, func(t *testing.T) {
			conn := handOver(t, behind)
			ctx := t.Context()
			err := Run(ctx, conn, Options{})
			if !errors.Is(err, ErrSchemaOwner) {
				t.Errorf("Run as the new owner of the schema = %v, want ErrSchemaOwner", err)
			}
			if _, rerr := conn.Exec(ctx, "RESET ROLE"); rerr != nil {
				t.Fatal(rerr)
			}
			var ran int
			if err := conn.QueryRow(ctx, sqlPlantLogged).Scan(&ran); err != nil {
				t.Fatal(err)
			}
			if ran != 0 {
				t.Errorf("the former owner's policy or trigger ran %d times as the migrating role", ran)
			}
		})
	}
}
