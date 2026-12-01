-- Setup created the version column as int4, which a tool's session path
-- resolved: a type a role created on it named int4 became the column's, its
-- code run on every version written as the role writing it. This step gives
-- the column the catalog's type for a tool that applies these files as
-- they are; it is the version guard every step and Setup begin with
-- (ddl.Step.SQL), which leaves a column of the catalog's int4 as it is,
-- rebinds a domain over it, which converts no value, and refuses any other
-- type unread, since reading or converting it runs that type's own code.

DO $limes_version$
BEGIN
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
