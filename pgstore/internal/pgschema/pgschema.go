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
// table is not as Setup made it (VersionTableOwn): what else is on it runs
// its code as that role.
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
// table the role running it owns, exactly as Setup made it. A row-level
// policy, a trigger, a rule, a constraint other than its primary key, a
// default, a generated column, another column, an index other than its
// primary key, a parent or a child table: each runs code as
// the role that reads or writes the table, whoever put it there, so any one
// of them refuses the table. It is an allow-list, not a list of what is
// known to run code. A schema given to another role with ALTER SCHEMA ...
// OWNER TO keeps its tables' owners, and whatever they put on them. Every
// name is the catalog's, in full.
const VersionTableOwn = `pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) '` + RelkindTable + `'
   AND NOT c.relrowsecurity
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_inherits i
     WHERE i.inhrelid OPERATOR(pg_catalog.=) c.oid OR i.inhparent OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_trigger g
     WHERE g.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT g.tgisinternal)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_rewrite r
     WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint k
     WHERE k.conrelid OPERATOR(pg_catalog.=) c.oid
       AND k.contype OPERATOR(pg_catalog.<>) '` + ContypePrimaryKey + `'
       AND k.contype OPERATOR(pg_catalog.<>) '` + ContypeNotNull + `')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_index x
     WHERE x.indrelid OPERATOR(pg_catalog.=) c.oid
       AND NOT x.indisprimary)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND a.attnum OPERATOR(pg_catalog.>) 0 AND NOT a.attisdropped
       AND (a.attname OPERATOR(pg_catalog.<>) '` + VersionColumn + `' OR a.atthasdef
         OR a.attgenerated OPERATOR(pg_catalog.<>) ''))`

// ContypePrimaryKey and ContypeNotNull are pg_constraint.contype of the
// two constraints Setup gives the version table: its primary key, and the
// NOT NULL PostgreSQL 18 records as a constraint of its own.
const (
	ContypePrimaryKey = "p"
	ContypeNotNull    = "n"
)

// RelkindTable is pg_class.relkind of an ordinary table.
const RelkindTable = "r"

// NotOwnerMessage is what a refusal of the version table, or of the
// schema it lives in, says is wrong.
const NotOwnerMessage = "is not owned by the role migrating, or is not as Setup made it"

// NotOwnerRemedy is what a role refused as not the store's owner is told
// to do: a member of the owning role is refused too, since the owner check
// is the role itself, not its groups. Dropping a table's policies leaves its
// row-level security on, and an ownership change keeps the grants other
// roles hold, TRIGGER among them, so the remedy names both.
const NotOwnerRemedy = "migrate as the owning role (SET ROLE), or give the schema and every object in it to the role migrating " +
	"(REASSIGN OWNED BY, or ALTER ... OWNER TO on each); then on the version table DISABLE ROW LEVEL SECURITY, " +
	"drop every policy, trigger, rule, constraint, default, column, index and child table Setup did not make, " +
	"and revoke what other roles hold on it (REVOKE ALL ... FROM PUBLIC and the roles named)"
