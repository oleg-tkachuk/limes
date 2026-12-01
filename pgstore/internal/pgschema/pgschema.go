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

// SQLStateNotOwner is the SQLSTATE the version guard raises when the role
// running it does not own the store's schema and version table, or the
// table carries a policy, trigger or rule, each of which runs its code as
// that role.
const SQLStateNotOwner = "LM003"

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

// VersionTableOwn is the condition, on the version table as pg_class c,
// that reading or writing it runs nothing of another role's: an ordinary
// table the role running it owns, with no row-level policy, trigger or
// rule, each of which runs its code as the role that reads or writes the
// table, whoever made it. A schema given to another role with ALTER
// SCHEMA ... OWNER TO keeps its tables' owners, and whatever they put on
// them. Every name is the catalog's, in full.
const VersionTableOwn = `pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) '` + RelkindTable + `'
   AND NOT c.relrowsecurity
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_trigger g
     WHERE g.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT g.tgisinternal)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_rewrite r
     WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)`

// RelkindTable is pg_class.relkind of an ordinary table.
const RelkindTable = "r"

// NotOwnerRemedy is what a role refused as not the store's owner is told
// to do: a member of the owning role is refused too, since the owner check
// is the role itself, not its groups.
const NotOwnerRemedy = "migrate as the owning role (SET ROLE), or give the schema and its tables to the role migrating " +
	"(ALTER SCHEMA ... OWNER TO, ALTER TABLE ... OWNER TO, REASSIGN OWNED BY) and drop the policies, triggers and rules the version table carries"
