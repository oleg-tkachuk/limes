-- Setup created the version column as int4, which a tool's session path
-- resolved: a type a role created on it named int4 became the column's, its
-- code run on every version written as the role writing it. This step gives
-- the column the catalog's type for a tool that applies these files as
-- they are; it is the version guard every step and Setup begin with
-- (ddl.Step.SQL), which leaves a column of the catalog's int4 as it is,
-- rebinds a domain over it, which converts no value, and refuses any other
-- type unread, since reading or converting it runs that type's own code.
-- First it refuses a schema or version table the role applying it does not
-- own, or a version table carrying a policy, trigger or rule, whose code
-- would run as that role.

DO $limes_version$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
    WHERE c.oid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass
      AND pg_catalog.pg_get_userbyid(n.nspowner) OPERATOR(pg_catalog.=) current_user
      AND pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) 'r'
   AND NOT c.relrowsecurity
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_trigger g
     WHERE g.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT g.tgisinternal)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_rewrite r
     WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)) THEN
    RAISE EXCEPTION USING ERRCODE = 'LM003',
      MESSAGE = 'limes or limes.schema_version is not owned by the role migrating, or the table carries a policy, trigger or rule',
      HINT = 'migrate as the owning role (SET ROLE), or give the schema and its tables to the role migrating (ALTER SCHEMA ... OWNER TO, ALTER TABLE ... OWNER TO, REASSIGN OWNED BY) and drop the policies, triggers and rules the version table carries';
  END IF;
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
    WHERE a.attrelid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass
      AND a.attname OPERATOR(pg_catalog.=) 'version'
      AND a.atttypid OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype) THEN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
      JOIN pg_catalog.pg_type t ON t.oid OPERATOR(pg_catalog.=) a.atttypid
      WHERE a.attrelid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass
        AND a.attname OPERATOR(pg_catalog.=) 'version'
        AND t.typtype OPERATOR(pg_catalog.=) 'd'
        AND t.typbasetype OPERATOR(pg_catalog.=) 'pg_catalog.int4'::pg_catalog.regtype) THEN
      RAISE EXCEPTION USING ERRCODE = 'LM002',
        MESSAGE = 'limes.schema_version.version is of a type other than pg_catalog.int4';
    END IF;
    ALTER TABLE limes.schema_version ALTER COLUMN version TYPE pg_catalog.int4;
  END IF;
END
$limes_version$;
