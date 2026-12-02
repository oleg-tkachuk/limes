package migrate

import (
	"context"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	tern "github.com/jackc/tern/v2/migrate"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// migrationFiles are the migrations ddl carries, under migrationsDir, for
// a test that loads them into tern to stop at a version of its choosing.
var migrationFiles = ddl.Files()

// migrationsDir is where migrationFiles keeps the migrations.
const migrationsDir = ddl.MigrationsDir

// runAll applies the steps the schema has not had as Run does: its search
// path pinned and scoped to every tenant, under the migration lock.
func runAll(ctx context.Context, conn *pgx.Conn, steps []ddl.Step) error {
	return withSetting(ctx, conn, pgschema.SettingSearchPath, pgschema.PinnedSearchPath, "pin the search path", func() error {
		return migrateAllTenants(ctx, conn, func(ctx context.Context) error { return runSteps(ctx, conn, steps, nil) })
	})
}

// finishMigrations applies every migration the schema has not had, as Run
// does after a test stopped part way.
func finishMigrations(ctx context.Context, conn *pgx.Conn) error {
	steps, err := ddl.Steps()
	if err != nil {
		return err
	}
	return runAll(ctx, conn, steps)
}

// loadMigrations is a migrator holding the migrations as tern renders them,
// for a test that stops at a version of its own or holds Steps to tern's.
// With no conn it only holds them.
func loadMigrations(ctx context.Context, conn *pgx.Conn) (*tern.Migrator, error) {
	m, err := tern.NewMigrator(ctx, conn, versionTable)
	if err != nil {
		return nil, err
	}
	dir, err := fs.Sub(migrationFiles, migrationsDir)
	if err != nil {
		return nil, err
	}
	if err := m.LoadMigrations(dir); err != nil {
		return nil, fmt.Errorf("load: %w", err)
	}
	return m, nil
}
