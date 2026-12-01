-- Setup created the version column as int4, which a tool's session path
-- resolved: a type a role created on it named int4 became the column's, its
-- check run on every version written as the role writing it. The column
-- takes the catalog's type, named in full; on a column that has it already
-- this changes nothing and rewrites nothing.

ALTER TABLE limes.schema_version ALTER COLUMN version TYPE pg_catalog.int4;
