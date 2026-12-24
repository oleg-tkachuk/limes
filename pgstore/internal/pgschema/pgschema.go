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

// VersionRowsMessage and VersionRowsRemedy are what a refusal of a version
// table holding more than one version says: its primary key allows several
// rows, which only its owner can write, and no reader can tell which is the
// version.
const (
	VersionRowsMessage = "holds more than one version"
	VersionRowsRemedy  = "as its owner, delete every row but the version of the last migration the store has had, then migrate again"
)

// BuiltMarkerTable is the table the first migration creates and no later
// one drops or renames: an empty version table beside it is a lost version,
// beside any other table of the schema, such as a migration tool's own
// history, a store not built yet.
const BuiltMarkerTable = Name + ".capabilities"

// VersionColumn is the version table's one column.
const VersionColumn = "version"

// SQLStateVersionType is the SQLSTATE the version guard raises for a version
// column of a type other than the catalog's int4 or a domain over it:
// limes's own class, "LM".
const SQLStateVersionType = "LM002"

// VersionTypeMessage and VersionTypeRemedy are what a refusal of a version
// column of a type other than the catalog's int4, or a domain over it, says.
// Nothing of the table is of use to its owner then: what the column shows is
// that type's output, which the type's owner chooses (an enum's labels, by
// ALTER TYPE ... RENAME VALUE), and converting the column runs that type's
// casts, in USING or to check again a constraint or foreign key over it. The
// remedy takes the version from outside the database and replaces the table
// with VersionTypeReplace, which reads no value and converts none.
const (
	VersionTypeMessage = "is of a type other than pg_catalog.int4"
	VersionTypeReplace = "DROP TABLE " + VersionTable + " CASCADE; " +
		"CREATE TABLE " + VersionTable + " (" + VersionColumn + " pg_catalog.int4 NOT NULL PRIMARY KEY); " +
		"INSERT INTO " + VersionTable + " VALUES "
	VersionTypeRemedy = "neither read nor convert the column, whose type's owner chooses what it shows and what a conversion runs: " +
		"take the version of the last migration the store has had from the pgstore release that last migrated it, " +
		"then, as the table's owner and in one transaction, " + VersionTypeReplace + "(that version), " +
		"which also drops the views and foreign keys over the table, then migrate again, granting the runtime roles"
)

// TyptypeDomain is pg_type.typtype of a domain.
const TyptypeDomain = "d"

// SQLStateNotOwner is the SQLSTATE the version guard raises when the role
// running it does not own the store's schema and version table, or the
// table is not as Setup made it (VersionTableOwn): what else is on it runs
// its code as that role.
const SQLStateNotOwner = "LM003"

// SQLStateVersionLost is the SQLSTATE Setup and a step's version record
// raise when the version table holds no row although the store is built,
// or the record has none to write: the version was lost (an unlogged table
// emptied at a crash, a row deleted), and writing 0 over a built store
// would run every migration again.
const SQLStateVersionLost = "LM004"

// VersionLostMessage and VersionLostRemedy are what the refusal of a lost
// version says.
const (
	VersionLostMessage = "holds no version, although the store is built"
	VersionLostRemedy  = "as its owner, insert into it the version of the last migration the store has had, then migrate again"
)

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

// SQLStateVersionBusy is the SQLSTATE the version guard and the version
// record raise when another session holds a lock on the version table past
// VersionLockTimeout, with VersionBusyMessage and VersionBusyRemedy: any
// session holding it could otherwise hold every migration off for as long
// as it lasted. A role with writes on the table can, and so can one that
// only reads it, through a vacuum waiting on its buffer pin, the database's
// owner, and a member of pg_maintain.
const (
	SQLStateVersionBusy = "LM005"
	VersionBusyMessage  = "is locked by another session"
	VersionBusyRemedy   = "end the session holding a lock on it, or waiting for one (pg_locks): a vacuum waiting on wait_event BufferPin is held up by the sessions reading the table, which pg_blocking_pids does not show, and ending a session of another role takes a superuser or pg_signal_backend; then migrate again"
)

// SettingLockTimeout is the run-time parameter that bounds a wait for a
// lock, and VersionLockTimeout how long the version guard and the version
// record wait for the version table's: no migration or tool holds it that
// long, and nothing else should write the table.
const (
	SettingLockTimeout = "lock_timeout"
	VersionLockTimeout = "5s"
)

// VersionTableOwn is the condition, on the version table as pg_class c,
// that reading or writing it runs nothing of another role's and that no
// other role can change or remove the version it holds: an ordinary,
// logged table the role running it owns, exactly as Setup made it. A
// row-level policy, a trigger, a rule, a constraint other than its primary
// key, a default, a generated or identity column, another column, an index other than
// its primary key, an extended statistics object, a parent or a child
// table, or another table's foreign key referencing it: each runs code as
// the role that reads or writes the table, or as its owner, whoever put it
// there, so any one of them refuses the table. A composite type it is a
// typed table of lets that type's owner drop it, an unlogged table is
// emptied at crash recovery, and a privilege other than SELECT that
// another role holds on it, or on its column, or that a role granted one
// holds through a membership of WriteAllDataRole, lets that role write the
// version or attach code to it. It is an allow-list, not a list of what is
// known to run code. A schema given to another role with ALTER SCHEMA ...
// OWNER TO keeps its tables' owners, and whatever they put on them. Every
// name is the catalog's, in full.
const VersionTableOwn = `pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND ` + VersionTableShape

// VersionTableShape is VersionTableOwn without its owner: the version table
// as pg_class c is exactly as Setup made it, whoever reads it. A runtime
// role, which owns nothing, checks it with an owner of its own
// (pgstore.CheckSchema).
const VersionTableShape = `c.relkind OPERATOR(pg_catalog.=) '` + RelkindTable + `'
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
         OR a.attgenerated OPERATOR(pg_catalog.<>) '' OR a.attidentity OPERATOR(pg_catalog.<>) ''))
   AND c.relpersistence OPERATOR(pg_catalog.=) '` + RelpersistencePermanent + `'
   AND c.relreplident OPERATOR(pg_catalog.=) '` + ReplidentDefault + `'
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_type ty
     WHERE ty.oid OPERATOR(pg_catalog.=) c.reloftype)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint f
     WHERE f.confrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_statistic_ext s
     WHERE s.stxrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(c.relacl) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) '` + PrivilegeSelect + `')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) p
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) '` + PrivilegeSelect + `')
   AND NOT EXISTS (SELECT FROM ` + writeAllDataMembers + `)`

// WriteAllDataRole is the predefined role whose members may INSERT, UPDATE
// and DELETE on every table, the version table included, with no privilege
// on it that the table's ACL shows (PostgreSQL 14 and later).
const WriteAllDataRole = "pg_write_all_data"

// writeAllDataMembers is, for the version table as pg_class c, the roles
// pg_roles w holding a privilege on it, at the table's level or a
// column's, as a grantee or through the privileges of one it inherits
// from — the runtime roles, which read it, and the login roles serving as
// a runtime group role — other than its owner, a superuser and
// WriteAllDataRole itself, that are members of WriteAllDataRole: each may
// write the version as a grant on the table would let it. A privilege given
// to PUBLIC makes no role one, and neither does a membership that only
// administers a grantee (ADMIN OPTION alone, which a CREATEROLE role holds
// on the roles it creates), which carries none of its privileges. A member
// holding no privilege on the table, such as a managed service's
// administrative role, is not one: it is no role the store is served as,
// and its operator may not revoke the membership. It is no row where there
// is no such role.
const writeAllDataMembers = `pg_catalog.pg_roles w
     WHERE w.oid OPERATOR(pg_catalog.<>) c.relowner AND NOT w.rolsuper
       AND w.oid OPERATOR(pg_catalog.<>) pg_catalog.to_regrole('` + WriteAllDataRole + `')::pg_catalog.oid
       AND EXISTS (SELECT FROM (SELECT wx.grantee FROM pg_catalog.aclexplode(c.relacl) wx
              UNION SELECT wy.grantee FROM pg_catalog.pg_attribute wa, pg_catalog.aclexplode(wa.attacl) wy
               WHERE wa.attrelid OPERATOR(pg_catalog.=) c.oid) wg
            WHERE wg.grantee OPERATOR(pg_catalog.<>) ` + ACLPublicGrantee + `::pg_catalog.oid
              AND wg.grantee OPERATOR(pg_catalog.<>) c.relowner
              AND pg_catalog.pg_has_role(w.oid, wg.grantee, 'USAGE'))
       AND pg_catalog.pg_has_role(w.oid, pg_catalog.to_regrole('` + WriteAllDataRole + `')::pg_catalog.oid, 'MEMBER')`

// ACLPublicGrantee is aclexplode's grantee of a privilege given to PUBLIC,
// every role.
const ACLPublicGrantee = "0"

// VersionTableGrantees is, for the version table as pg_class c, the roles
// other than its owner holding a privilege on it other than SELECT, at the
// table's level or a column's, or, granted one, through a membership of
// WriteAllDataRole, comma-separated and quoted as REVOKE takes them, PUBLIC
// as itself, each told apart by its name in the catalog and written with
// the characters that could disguise it escaped (escapedName); NULL when
// there is none. Every name is the catalog's, in
// full.
const VersionTableGrantees = `(SELECT pg_catalog.string_agg(e.name, ', ' ORDER BY e.name) FROM (
  SELECT ` + escapedName + ` AS name FROM (SELECT DISTINCT d.name FROM (
    SELECT CASE WHEN p.grantee OPERATOR(pg_catalog.=) ` + ACLPublicGrantee + `::pg_catalog.oid THEN 'PUBLIC'
      ELSE pg_catalog.quote_ident(pg_catalog.pg_get_userbyid(p.grantee)) END AS name
      FROM (SELECT x.grantee, x.privilege_type FROM pg_catalog.aclexplode(c.relacl) x
            UNION ALL
            SELECT y.grantee, y.privilege_type FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) y
             WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) '` + PrivilegeSelect + `'
    UNION ALL
    SELECT pg_catalog.quote_ident(w.rolname::pg_catalog.text) FROM ` + writeAllDataMembers + `) d) g) e)`

// The code points escapedName writes as escapes: the control characters
// C0 up to controlC0Last, DEL from controlDelete and C1 up to
// controlC1Last; the backslash, backslashCode, which begins an escape, so
// that no name renders as another's; and the format and separator
// characters that reorder or break the text around them — the left-to-right
// and right-to-left marks (formatMarksFirst to formatMarksLast), the line
// and paragraph separators and the bidirectional embeddings and overrides
// (separatorsFirst to separatorsLast), the bidirectional isolates
// (isolatesFirst to isolatesLast), and the byte order mark (byteOrderMark).
// A code point up to latin1Last is written \x and two hexadecimal digits
// (byteHexWidth), any other \u and four (wideHexWidth). The backslash is
// chr(backslashCode), so no string literal depends on
// standard_conforming_strings.
const (
	controlC0Last    = "31"
	controlDelete    = "127"
	controlC1Last    = "159"
	backslashCode    = "92"
	formatMarksFirst = "8206"
	formatMarksLast  = "8207"
	separatorsFirst  = "8232"
	separatorsLast   = "8238"
	isolatesFirst    = "8294"
	isolatesLast     = "8297"
	byteOrderMark    = "65279"
	latin1Last       = "255"
	byteHexWidth     = "2"
	wideHexWidth     = "4"
)

// encodingUTF8 and encodingSQLASCII are getdatabaseencoding() of a
// database in UTF8, and of one that declares no encoding, whose characters
// are bytes; asciiLast is the last code point of ASCII. encodingHex is the
// format encode() writes bytes in, two hexadecimal digits each, which
// hexBytePattern matches one at a time.
const (
	encodingUTF8     = "UTF8"
	encodingSQLASCII = "SQL_ASCII"
	asciiLast        = "127"
	encodingHex      = "hex"
	hexBytePattern   = "(..)"
)

// escapedName is the grantee name g.name with each character escapedName's
// code points name written as an escape of its code in hexadecimal, so a
// name a role chose carries no line break, terminal escape or reordering
// into a refusal, the guard's hint and Run's and CheckSchema's errors alike,
// and no two names render alike. ascii() gives a character's code point only
// in UTF8 and in a single-byte encoding: in another multibyte one it fails
// on any character past ASCII, and in SQL_ASCII it gives a byte, whose
// escape alone would split a character in two. There, every character past
// ASCII is written as its bytes in the database's encoding, each \x and two
// hexadecimal digits, so the name reaches the client in ASCII alone, and an
// ASCII character is escaped as anywhere else. Every name is the catalog's,
// in full.
const escapedName = `(SELECT pg_catalog.string_agg(
      CASE WHEN s.c IS NULL
        THEN pg_catalog.regexp_replace(
          pg_catalog.encode(pg_catalog.convert_to(s.ch, pg_catalog.getdatabaseencoding()), '` + encodingHex + `'),
          '` + hexBytePattern + `', pg_catalog.chr(` + backslashCode + `) OPERATOR(pg_catalog.||) pg_catalog.chr(` + backslashCode + `)
            OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||) pg_catalog.chr(` + backslashCode + `) OPERATOR(pg_catalog.||) '1', 'g')
        WHEN s.c OPERATOR(pg_catalog.<=) ` + controlC0Last + `
             OR (s.c OPERATOR(pg_catalog.>=) ` + controlDelete + ` AND s.c OPERATOR(pg_catalog.<=) ` + controlC1Last + `)
             OR s.c OPERATOR(pg_catalog.=) ` + backslashCode + `
             OR (s.c OPERATOR(pg_catalog.>=) ` + formatMarksFirst + ` AND s.c OPERATOR(pg_catalog.<=) ` + formatMarksLast + `)
             OR (s.c OPERATOR(pg_catalog.>=) ` + separatorsFirst + ` AND s.c OPERATOR(pg_catalog.<=) ` + separatorsLast + `)
             OR (s.c OPERATOR(pg_catalog.>=) ` + isolatesFirst + ` AND s.c OPERATOR(pg_catalog.<=) ` + isolatesLast + `)
             OR s.c OPERATOR(pg_catalog.=) ` + byteOrderMark + `
        THEN CASE WHEN s.c OPERATOR(pg_catalog.<=) ` + latin1Last + `
          THEN pg_catalog.chr(` + backslashCode + `) OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), ` + byteHexWidth + `, '0')
          ELSE pg_catalog.chr(` + backslashCode + `) OPERATOR(pg_catalog.||) 'u' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), ` + wideHexWidth + `, '0') END
        ELSE s.ch END, '' ORDER BY s.i)
    FROM (SELECT n.i, pg_catalog.substr(g.name, n.i, 1) AS ch,
            CASE WHEN pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.=) '` + encodingUTF8 + `'
                   OR (pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.<>) '` + encodingSQLASCII + `'
                     AND pg_catalog.pg_encoding_max_length(pg_catalog.pg_char_to_encoding(pg_catalog.getdatabaseencoding())) OPERATOR(pg_catalog.=) 1)
                 THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1))
                 WHEN pg_catalog.octet_length(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.=) 1
                 THEN CASE WHEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.<=) ` + asciiLast + `
                   THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) END END AS c
            FROM pg_catalog.generate_series(1, pg_catalog.length(g.name)) AS n (i)) s)`

// SQLVersionTableGrantees is VersionTableGrantees of the table named $1,
// in one row: NULL when there is no such table either.
const SQLVersionTableGrantees = `SELECT (SELECT ` + VersionTableGrantees + ` FROM pg_catalog.pg_class c
 WHERE c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1::pg_catalog.text)::pg_catalog.oid)`

// GranteesNamed begins the list of VersionTableGrantees a refusal of the
// version table names after NotOwnerRemedy.
const GranteesNamed = "the roles holding more than SELECT on it: "

// MaintainRole is the predefined role whose members may VACUUM, ANALYZE,
// CLUSTER, REINDEX and LOCK every relation, a store table included, with no
// grant on it (PostgreSQL 17 and later).
const MaintainRole = "pg_maintain"

// Grantees is what a refusal of the version table appends to
// NotOwnerRemedy for names, VersionTableGrantees read: nothing when it is
// nil.
func Grantees(names *string) string {
	if names == nil {
		return ""
	}
	return "; " + GranteesNamed + *names
}

// SQLUnlogged names, comma-separated, each table and sequence of the schema
// $1 that is not logged; NULL when there is none, or no schema yet. It
// leaves out the table $2, the version table, which VersionTableOwn refuses
// unlogged with the rest of what the owner must undo on it. It reads only
// the catalog, and names every relation of it in full.
const SQLUnlogged = `SELECT pg_catalog.string_agg(c.oid::pg_catalog.regclass::pg_catalog.text, ', ' ORDER BY c.relname)
  FROM pg_catalog.pg_class c
  JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
 WHERE n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.name
   AND c.relname OPERATOR(pg_catalog.<>) $2::pg_catalog.name
   AND c.relkind OPERATOR(pg_catalog.=) ANY (ARRAY['` + RelkindTable + `', '` + RelkindPartitioned + `', '` + RelkindSequence + `']::pg_catalog."char"[])
   AND c.relpersistence OPERATOR(pg_catalog.<>) '` + RelpersistencePermanent + `'`

// NotLoggedRemedy is what a refusal of unlogged relations tells the owner
// to do. A logged table may not reference an unlogged one, so the tables
// others reference go first.
const NotLoggedRemedy = "as their owner, ALTER TABLE ... SET LOGGED on each table, the tables others reference first, " +
	"and ALTER SEQUENCE ... SET LOGGED on each sequence, then migrate again"

// ReplidentDefault is pg_class.relreplident of a table whose primary key
// identifies its rows to a publication, as Setup makes the version table:
// with none, a publication holding it refuses every version written.
const ReplidentDefault = "d"

// RelpersistencePermanent is pg_class.relpersistence of a logged table,
// one PostgreSQL keeps through a crash and sends to its standbys.
const RelpersistencePermanent = "p"

// PrivilegeSelect is aclexplode's privilege_type of SELECT, the one
// privilege a role other than the version table's owner may hold on it: a
// runtime role reads the version.
const PrivilegeSelect = "SELECT"

// ContypePrimaryKey and ContypeNotNull are pg_constraint.contype of the
// two constraints Setup gives the version table: its primary key, and the
// NOT NULL PostgreSQL 18 records as a constraint of its own.
const (
	ContypePrimaryKey = "p"
	ContypeNotNull    = "n"
)

// RelkindTable, RelkindPartitioned and RelkindSequence are pg_class.relkind
// of an ordinary table, a partitioned table and a sequence: the relations
// that hold what a store keeps, and so must be logged.
const (
	RelkindTable       = "r"
	RelkindPartitioned = "p"
	RelkindSequence    = "S"
)

// NotOwnerMessage is what a refusal of the version table, or of the
// schema it lives in, says is wrong.
const NotOwnerMessage = "is not owned by the role migrating, or is not as Setup made it"

// NotOwnerRemedy is what a role refused as not the store's owner is told
// to do: a member of the owning role is refused too, since the owner check
// is the role itself, not its groups. Dropping a table's policies leaves its
// row-level security on, and an ownership change keeps the grants other
// roles hold, TRIGGER among them, the table's persistence and the type it
// is a typed table of, so the remedy names each. Another role's foreign key
// sits on that role's table, which the owner drops with its primary key. A
// membership of WriteAllDataRole is no grant on the table, so it is taken
// back from the role instead.
const NotOwnerRemedy = "migrate as the owning role (SET ROLE), or give the schema and every object in it to the role migrating " +
	"(REASSIGN OWNED BY, or ALTER ... OWNER TO on each); then on the version table DISABLE ROW LEVEL SECURITY, " +
	"SET LOGGED, REPLICA IDENTITY DEFAULT, NOT OF if it is a typed table, ALTER COLUMN version DROP IDENTITY if it is an identity column, " +
	"drop every policy, trigger, rule, constraint, default, column, index, statistics object and child table Setup did not make, " +
	"drop the foreign keys of other tables that reference it (DROP CONSTRAINT on its primary key CASCADE, then ADD PRIMARY KEY (version) again), " +
	"and revoke what other roles hold on it (REVOKE ALL ... FROM PUBLIC and each role named, CASCADE for one that granted it onward, " +
	"then grant the runtime roles SELECT again), and take back from each role named a membership of " + WriteAllDataRole +
	" (REVOKE " + WriteAllDataRole + " FROM the role, or from the role it is a member through), which writes every table"
