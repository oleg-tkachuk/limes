// Package pgschema holds what pgstore and pgstore/migrate must spell alike:
// the schema's name, its version table, the version the migrations reach,
// the setting a migration is scoped by, and the search path both pin. It imports nothing, so either
// can import it without importing the other.
package pgschema

// Name is the PostgreSQL schema every table of the store lives in. The
// migrations and every query spell it so; a mismatch fails each of them.
const Name = "limes"

// VersionTableName is the table that records which migrations have run, and
// VersionTable its name in the schema.
const (
	VersionTableName = "schema_version"
	VersionTable     = Name + "." + VersionTableName
)

// VersionColumn is the version table's one column.
const VersionColumn = "version"

// SQLStateVersionType is the SQLSTATE the version guard raises for a version
// column of a type other than the catalog's int4 or a domain over it:
// limes's own class, "LM".
const SQLStateVersionType = "LM002"

// Version is the last migration pgstore/migrate carries, and so the version
// the stores query: tern numbers the migrations from one without a gap.
// pgstore/migrate's tests hold it to the migrations it embeds.
const Version = 46

// SettingAllTenants is the setting the row-level security policies read as
// "every tenant is in scope" when it holds SettingAllTenantsOn.
const (
	SettingAllTenants   = "limes.all_tenants"
	SettingAllTenantsOn = "on"
)

// SettingSearchPath is the run-time parameter the search path is, and
// PinnedSearchPath the one the store's statements and the migrations run
// under: the catalog, and the session's temporary schema last, so that no
// function, operator, type or table a role creates on the deployment's own
// path stands in for the catalog's.
const (
	SettingSearchPath = "search_path"
	PinnedSearchPath  = "pg_catalog, pg_temp"
)
