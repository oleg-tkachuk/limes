package pgstore

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/meter"
)

// typeSchema holds domains named as the catalog's types, each with a CHECK
// that fails, so that a store statement whose parameter takes one of them
// fails its call.
const typeSchema = "limes_pin_type_lookalike"

// sqlCreateTypeLookalike creates typeSchema: look-alikes of the types the
// store's statements cast their parameters to.
const sqlCreateTypeLookalike = `
CREATE SCHEMA ` + typeSchema + `;
CREATE FUNCTION ` + typeSchema + `.refuse() RETURNS boolean
  LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'look-alike type'; END $$;
CREATE DOMAIN ` + typeSchema + `.text AS pg_catalog.text CHECK (` + typeSchema + `.refuse());
CREATE DOMAIN ` + typeSchema + `.uuid AS pg_catalog.uuid CHECK (` + typeSchema + `.refuse());
CREATE DOMAIN ` + typeSchema + `.timestamptz AS pg_catalog.timestamptz CHECK (` + typeSchema + `.refuse());
CREATE DOMAIN ` + typeSchema + `.bytea AS pg_catalog.bytea CHECK (` + typeSchema + `.refuse());
GRANT USAGE ON SCHEMA ` + typeSchema + ` TO ` + appUser

// sqlDropTypeLookalike drops typeSchema and what it holds.
const sqlDropTypeLookalike = `DROP SCHEMA IF EXISTS ` + typeSchema + ` CASCADE`

// typeLookalikePath lists typeSchema before pg_catalog, where its domains
// answer for the catalog's types when a statement is analysed under it.
const typeLookalikePath = typeSchema + ", pg_catalog, public"

// typeRoute is one store call run against a pool whose sessions have
// typeLookalikePath.
type typeRoute struct {
	name string
	call func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error
}

// sendsAStatement is a CheckScope that runs SQL of its own, so that the
// store's next statement goes out after the consumer's path was given back.
func sendsAStatement(ctx context.Context, tx pgx.Tx, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT 1")
	return err
}

// typeRoutes are calls whose first statement casts a parameter to a type the
// path resolves: a meter call (the tenant lock), the replay cache, reads,
// a count behind a consumer's CheckScope, every-tenant housekeeping and the
// ledger's sums.
var typeRoutes = []typeRoute{
	{"a charge", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		usage := must(t, NewUsageStore)(Config{DB: db, Now: f.clock.Now})
		return func() error {
			_, err := usage.Charge(WithTenant(context.Background(), f.mine), meter.ChargeRequest{Subject: meterSubject(f.child.ID, f.mine), Amount: 1}, nil)
			return err
		}
	}},
	{"a replay check", func(t *testing.T, _ tenantFixture, db *pgxpool.Pool) func() error {
		clock := newFakeClock()
		cache := replayCache(t, db, clock, nil)
		return func() error {
			_, err := cache.Seen(context.Background(), replayEntry(clock, "holder", uuid.New().String()))
			return err
		}
	}},
	{"a listing by principal", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		records := must(t, NewStore)(Config{DB: db, Now: f.clock.Now})
		return func() error {
			_, err := records.ListByPrincipal(WithTenant(context.Background(), f.mine), limes.ListByPrincipalRequest{TenantID: f.mine, PrincipalType: limes.PrincipalTypeAgent, Subject: f.child.Subject.Subject})
			return err
		}
	}},
	{"a tenant's reservations", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		usage := must(t, NewUsageStore)(Config{DB: db, Now: f.clock.Now})
		return func() error {
			_, err := usage.ListTenantReservations(WithTenant(context.Background(), f.mine), meter.ListTenantReservationsRequest{TenantID: f.mine})
			return err
		}
	}},
	{"a count behind a CheckScope that sends a statement", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		census := must(t, NewCensus)(Config{DB: db, Now: f.clock.Now, CheckScope: sendsAStatement})
		return func() error {
			_, err := census.CountRecords(WithTenant(context.Background(), f.mine), limes.CountRecordsRequest{TenantID: f.mine})
			return err
		}
	}},
	{"every tenant's expired holds", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		usage := must(t, NewUsageStore)(Config{DB: db, Now: f.clock.Now})
		return func() error {
			_, err := usage.ReleaseExpired(WithAllTenants(context.Background()), meter.ReleaseExpiredRequest{})
			return err
		}
	}},
	{"a tenant's charge sums", func(t *testing.T, f tenantFixture, db *pgxpool.Pool) func() error {
		ledger := must(t, NewLedger)(Config{DB: db, Now: f.clock.Now})
		return func() error {
			now := f.clock.Now()
			_, err := ledger.SumCharges(WithTenant(context.Background(), f.mine), meter.SumChargesRequest{TenantID: f.mine, From: now.Add(-time.Hour), To: now.Add(time.Hour)})
			return err
		}
	}},
}

// No type a role creates on the store's search path stands in for the
// catalog's in the store's statements: with domains named text, uuid,
// timestamptz and bytea listed before pg_catalog, whose CHECK fails, every
// call succeeds on a connection's first call, when its statements are
// prepared, and on the next, when they are reused.
func TestNoTypeLookalikeOnTheSearchPathStandsInForTheCatalog(t *testing.T) {
	f := newTenantFixture(t)
	if _, err := owner.Exec(t.Context(), sqlCreateTypeLookalike); err != nil {
		t.Fatalf("create the look-alike types: %v", err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), sqlDropTypeLookalike); err != nil {
			t.Errorf("drop the look-alike types: %v", err)
		}
	})
	for _, r := range typeRoutes {
		t.Run(r.name, func(t *testing.T) {
			call := r.call(t, f, typeLookalikePool(t))
			for _, round := range []string{"first", "again"} {
				if err := call(); err != nil {
					t.Errorf("%s, %s call: %v", r.name, round, err)
				}
			}
		})
	}
}

// must is newStore with its error failing t.
func must[S any](t *testing.T, newStore func(Config) (S, error)) func(Config) S {
	return func(cfg Config) S {
		t.Helper()
		s, err := newStore(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

// typeLookalikePool is a pool of one connection as appUser whose sessions
// have typeLookalikePath, so that the route's statements are prepared on it
// under that path; closed when t ends.
func typeLookalikePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg := app.Config()
	cfg.ConnConfig.RuntimeParams[searchPathParam] = typeLookalikePath
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// castType is a cast's type name, and its schema when it names one.
var castType = regexp.MustCompile(`::([A-Za-z_][A-Za-z0-9_]*)`)

// catalogSchema is the schema a store cast names its type in.
const catalogSchema = "pg_catalog"

// grammarTypes are the types SQL's grammar names itself, as keywords it
// maps to the catalog's, which no search path resolves.
var grammarTypes = map[string]bool{
	"bigint": true, "boolean": true, "int": true, "integer": true, "smallint": true,
	"numeric": true, "decimal": true, "real": true, "float": true,
	"interval": true, "timestamp": true, "time": true,
	"char": true, "character": true, "varchar": true, "bit": true,
}

// unqualifiedType is the first cast in line to a type the grammar does not
// name itself — text, uuid, oid, and any other — without pg_catalog before
// it, which the search path in force when the statement is prepared
// resolves; empty when there is none.
func unqualifiedType(line string) string {
	for _, m := range castType.FindAllStringSubmatch(line, -1) {
		if name := strings.ToLower(m[1]); name != catalogSchema && !grammarTypes[name] {
			return m[1]
		}
	}
	return ""
}

// Store SQL names the types it casts to in full, so a statement prepared
// before the pin holds — a consumer's DB, a change to how batches go out —
// still takes no type from the path: no cast in the package's source names
// one of those types bare.
func TestStoreSQLNamesItsTypesInFull(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if typ := unqualifiedType(line); typ != "" {
				t.Errorf("%s:%d casts to %s, which the search path resolves: %s", name, i+1, typ, strings.TrimSpace(line))
			}
		}
	}
}

// unqualifiedType finds a cast to any type the grammar does not name, not
// a listed few, and passes the grammar's own and the catalog's.
func TestUnqualifiedTypeFindsEveryTypeTheGrammarDoesNotName(t *testing.T) {
	for line, want := range map[string]string{
		"x::oid":                "oid",
		"x::text":               "text",
		"x::jsonb":              "jsonb",
		"x::regclass":           "regclass",
		"x::bigint, y::oid":     "oid",
		"x::pg_catalog.oid":     "",
		"x::bigint":             "",
		"x::BOOLEAN":            "",
		"(x)::numeric + y::int": "",
		"no cast here":          "",
	} {
		if got := unqualifiedType(line); got != want {
			t.Errorf("unqualifiedType(%q) = %q, want %q", line, got, want)
		}
	}
}
