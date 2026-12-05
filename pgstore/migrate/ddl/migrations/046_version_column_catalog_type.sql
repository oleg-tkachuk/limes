-- Setup created the version column as int4, which a tool's session path
-- resolved: a type a role created on it named int4 became the column's, its
-- code run on every version written as the role writing it. This step gives
-- the column the catalog's type for a tool that applies these files as
-- they are; it is the version guard every step and Setup begin with
-- (ddl.Step.SQL), which leaves a column of the catalog's int4 as it is,
-- rebinds a domain over it, which converts no value, and refuses any other
-- type unread, since reading or converting it runs that type's own code.
-- First it refuses a schema or version table the role applying it does not
-- own, or a version table that is not as Setup made it, whose code would
-- run as that role; it checks again after locking the table against any
-- change until the step commits.

DO $limes_version$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
    WHERE c.oid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass
      AND pg_catalog.pg_get_userbyid(n.nspowner) OPERATOR(pg_catalog.=) current_user
      AND pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) 'r'
   AND NOT c.relrowsecurity
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_inherits i
     WHERE i.inhrelid OPERATOR(pg_catalog.=) c.oid OR i.inhparent OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_trigger g
     WHERE g.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT g.tgisinternal)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_rewrite r
     WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint k
     WHERE k.conrelid OPERATOR(pg_catalog.=) c.oid
       AND k.contype OPERATOR(pg_catalog.<>) 'p'
       AND k.contype OPERATOR(pg_catalog.<>) 'n')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_index x
     WHERE x.indrelid OPERATOR(pg_catalog.=) c.oid
       AND NOT x.indisprimary)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND a.attnum OPERATOR(pg_catalog.>) 0 AND NOT a.attisdropped
       AND (a.attname OPERATOR(pg_catalog.<>) 'version' OR a.atthasdef
         OR a.attgenerated OPERATOR(pg_catalog.<>) '' OR a.attidentity OPERATOR(pg_catalog.<>) ''))
   AND c.relpersistence OPERATOR(pg_catalog.=) 'p'
   AND c.relreplident OPERATOR(pg_catalog.=) 'd'
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_type ty
     WHERE ty.oid OPERATOR(pg_catalog.=) c.reloftype)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint f
     WHERE f.confrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_statistic_ext s
     WHERE s.stxrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(c.relacl) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) p
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_roles w
     WHERE w.oid OPERATOR(pg_catalog.<>) c.relowner AND NOT w.rolsuper
       AND w.oid OPERATOR(pg_catalog.<>) pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid
       AND EXISTS (SELECT FROM (SELECT wx.grantee FROM pg_catalog.aclexplode(c.relacl) wx
              UNION SELECT wy.grantee FROM pg_catalog.pg_attribute wa, pg_catalog.aclexplode(wa.attacl) wy
               WHERE wa.attrelid OPERATOR(pg_catalog.=) c.oid) wg
            WHERE wg.grantee OPERATOR(pg_catalog.<>) 0::pg_catalog.oid
              AND wg.grantee OPERATOR(pg_catalog.<>) c.relowner
              AND pg_catalog.pg_has_role(w.oid, wg.grantee, 'USAGE'))
       AND pg_catalog.pg_has_role(w.oid, pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid, 'MEMBER'))) THEN
    RAISE EXCEPTION USING ERRCODE = 'LM003',
      MESSAGE = 'limes or limes.schema_version is not owned by the role migrating, or is not as Setup made it',
      HINT = 'migrate as the owning role (SET ROLE), or give the schema and every object in it to the role migrating (REASSIGN OWNED BY, or ALTER ... OWNER TO on each); then on the version table DISABLE ROW LEVEL SECURITY, SET LOGGED, REPLICA IDENTITY DEFAULT, NOT OF if it is a typed table, ALTER COLUMN version DROP IDENTITY if it is an identity column, drop every policy, trigger, rule, constraint, default, column, index, statistics object and child table Setup did not make, drop the foreign keys of other tables that reference it (DROP CONSTRAINT on its primary key CASCADE, then ADD PRIMARY KEY (version) again), and revoke what other roles hold on it (REVOKE ALL ... FROM PUBLIC and each role named, CASCADE for one that granted it onward, then grant the runtime roles SELECT again), and take back from each role named a membership of pg_write_all_data (REVOKE pg_write_all_data FROM the role, or from the role it is a member through), which writes every table' OPERATOR(pg_catalog.||) COALESCE('; the roles holding more than SELECT on it: ' OPERATOR(pg_catalog.||)
        (SELECT (SELECT pg_catalog.string_agg(e.name, ', ' ORDER BY e.name) FROM (
  SELECT (SELECT pg_catalog.string_agg(
      CASE WHEN s.c IS NULL
        THEN pg_catalog.regexp_replace(
          pg_catalog.encode(pg_catalog.convert_to(s.ch, pg_catalog.getdatabaseencoding()), 'hex'),
          '(..)', pg_catalog.chr(92) OPERATOR(pg_catalog.||) pg_catalog.chr(92)
            OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||) pg_catalog.chr(92) OPERATOR(pg_catalog.||) '1', 'g')
        WHEN s.c OPERATOR(pg_catalog.<=) 31
             OR (s.c OPERATOR(pg_catalog.>=) 127 AND s.c OPERATOR(pg_catalog.<=) 159)
             OR s.c OPERATOR(pg_catalog.=) 92
             OR (s.c OPERATOR(pg_catalog.>=) 8206 AND s.c OPERATOR(pg_catalog.<=) 8207)
             OR (s.c OPERATOR(pg_catalog.>=) 8232 AND s.c OPERATOR(pg_catalog.<=) 8238)
             OR (s.c OPERATOR(pg_catalog.>=) 8294 AND s.c OPERATOR(pg_catalog.<=) 8297)
             OR s.c OPERATOR(pg_catalog.=) 65279
        THEN CASE WHEN s.c OPERATOR(pg_catalog.<=) 255
          THEN pg_catalog.chr(92) OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), 2, '0')
          ELSE pg_catalog.chr(92) OPERATOR(pg_catalog.||) 'u' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), 4, '0') END
        ELSE s.ch END, '' ORDER BY s.i)
    FROM (SELECT n.i, pg_catalog.substr(g.name, n.i, 1) AS ch,
            CASE WHEN pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.=) 'UTF8'
                   OR (pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.<>) 'SQL_ASCII'
                     AND pg_catalog.pg_encoding_max_length(pg_catalog.pg_char_to_encoding(pg_catalog.getdatabaseencoding())) OPERATOR(pg_catalog.=) 1)
                 THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1))
                 WHEN pg_catalog.octet_length(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.=) 1
                 THEN CASE WHEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.<=) 127
                   THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) END END AS c
            FROM pg_catalog.generate_series(1, pg_catalog.length(g.name)) AS n (i)) s) AS name FROM (SELECT DISTINCT d.name FROM (
    SELECT CASE WHEN p.grantee OPERATOR(pg_catalog.=) 0::pg_catalog.oid THEN 'PUBLIC'
      ELSE pg_catalog.quote_ident(pg_catalog.pg_get_userbyid(p.grantee)) END AS name
      FROM (SELECT x.grantee, x.privilege_type FROM pg_catalog.aclexplode(c.relacl) x
            UNION ALL
            SELECT y.grantee, y.privilege_type FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) y
             WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT'
    UNION ALL
    SELECT pg_catalog.quote_ident(w.rolname::pg_catalog.text) FROM pg_catalog.pg_roles w
     WHERE w.oid OPERATOR(pg_catalog.<>) c.relowner AND NOT w.rolsuper
       AND w.oid OPERATOR(pg_catalog.<>) pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid
       AND EXISTS (SELECT FROM (SELECT wx.grantee FROM pg_catalog.aclexplode(c.relacl) wx
              UNION SELECT wy.grantee FROM pg_catalog.pg_attribute wa, pg_catalog.aclexplode(wa.attacl) wy
               WHERE wa.attrelid OPERATOR(pg_catalog.=) c.oid) wg
            WHERE wg.grantee OPERATOR(pg_catalog.<>) 0::pg_catalog.oid
              AND wg.grantee OPERATOR(pg_catalog.<>) c.relowner
              AND pg_catalog.pg_has_role(w.oid, wg.grantee, 'USAGE'))
       AND pg_catalog.pg_has_role(w.oid, pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid, 'MEMBER')) d) g) e) FROM pg_catalog.pg_class c
          WHERE c.oid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass), '');
  END IF;
  DECLARE
    limes_lock_timeout pg_catalog.text := pg_catalog.current_setting('lock_timeout');
  BEGIN
    PERFORM pg_catalog.set_config('lock_timeout', '5s', true);
    LOCK TABLE ONLY limes.schema_version IN SHARE ROW EXCLUSIVE MODE;
    PERFORM pg_catalog.set_config('lock_timeout', limes_lock_timeout, true);
  EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION USING ERRCODE = 'LM005',
      MESSAGE = 'limes.schema_version is locked by another session',
      HINT = 'end the session holding a lock on it, or waiting for one (pg_locks): a vacuum waiting on wait_event BufferPin is held up by the sessions reading the table, which pg_blocking_pids does not show, and ending a session of another role takes a superuser or pg_signal_backend; then migrate again';
  END;
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
    WHERE c.oid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass
      AND pg_catalog.pg_get_userbyid(n.nspowner) OPERATOR(pg_catalog.=) current_user
      AND pg_catalog.pg_get_userbyid(c.relowner) OPERATOR(pg_catalog.=) current_user
   AND c.relkind OPERATOR(pg_catalog.=) 'r'
   AND NOT c.relrowsecurity
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_inherits i
     WHERE i.inhrelid OPERATOR(pg_catalog.=) c.oid OR i.inhparent OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_trigger g
     WHERE g.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT g.tgisinternal)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_rewrite r
     WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint k
     WHERE k.conrelid OPERATOR(pg_catalog.=) c.oid
       AND k.contype OPERATOR(pg_catalog.<>) 'p'
       AND k.contype OPERATOR(pg_catalog.<>) 'n')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_index x
     WHERE x.indrelid OPERATOR(pg_catalog.=) c.oid
       AND NOT x.indisprimary)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND a.attnum OPERATOR(pg_catalog.>) 0 AND NOT a.attisdropped
       AND (a.attname OPERATOR(pg_catalog.<>) 'version' OR a.atthasdef
         OR a.attgenerated OPERATOR(pg_catalog.<>) '' OR a.attidentity OPERATOR(pg_catalog.<>) ''))
   AND c.relpersistence OPERATOR(pg_catalog.=) 'p'
   AND c.relreplident OPERATOR(pg_catalog.=) 'd'
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_type ty
     WHERE ty.oid OPERATOR(pg_catalog.=) c.reloftype)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint f
     WHERE f.confrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_statistic_ext s
     WHERE s.stxrelid OPERATOR(pg_catalog.=) c.oid)
   AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(c.relacl) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) p
     WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid
       AND p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT')
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_roles w
     WHERE w.oid OPERATOR(pg_catalog.<>) c.relowner AND NOT w.rolsuper
       AND w.oid OPERATOR(pg_catalog.<>) pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid
       AND EXISTS (SELECT FROM (SELECT wx.grantee FROM pg_catalog.aclexplode(c.relacl) wx
              UNION SELECT wy.grantee FROM pg_catalog.pg_attribute wa, pg_catalog.aclexplode(wa.attacl) wy
               WHERE wa.attrelid OPERATOR(pg_catalog.=) c.oid) wg
            WHERE wg.grantee OPERATOR(pg_catalog.<>) 0::pg_catalog.oid
              AND wg.grantee OPERATOR(pg_catalog.<>) c.relowner
              AND pg_catalog.pg_has_role(w.oid, wg.grantee, 'USAGE'))
       AND pg_catalog.pg_has_role(w.oid, pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid, 'MEMBER'))) THEN
    RAISE EXCEPTION USING ERRCODE = 'LM003',
      MESSAGE = 'limes or limes.schema_version is not owned by the role migrating, or is not as Setup made it',
      HINT = 'migrate as the owning role (SET ROLE), or give the schema and every object in it to the role migrating (REASSIGN OWNED BY, or ALTER ... OWNER TO on each); then on the version table DISABLE ROW LEVEL SECURITY, SET LOGGED, REPLICA IDENTITY DEFAULT, NOT OF if it is a typed table, ALTER COLUMN version DROP IDENTITY if it is an identity column, drop every policy, trigger, rule, constraint, default, column, index, statistics object and child table Setup did not make, drop the foreign keys of other tables that reference it (DROP CONSTRAINT on its primary key CASCADE, then ADD PRIMARY KEY (version) again), and revoke what other roles hold on it (REVOKE ALL ... FROM PUBLIC and each role named, CASCADE for one that granted it onward, then grant the runtime roles SELECT again), and take back from each role named a membership of pg_write_all_data (REVOKE pg_write_all_data FROM the role, or from the role it is a member through), which writes every table' OPERATOR(pg_catalog.||) COALESCE('; the roles holding more than SELECT on it: ' OPERATOR(pg_catalog.||)
        (SELECT (SELECT pg_catalog.string_agg(e.name, ', ' ORDER BY e.name) FROM (
  SELECT (SELECT pg_catalog.string_agg(
      CASE WHEN s.c IS NULL
        THEN pg_catalog.regexp_replace(
          pg_catalog.encode(pg_catalog.convert_to(s.ch, pg_catalog.getdatabaseencoding()), 'hex'),
          '(..)', pg_catalog.chr(92) OPERATOR(pg_catalog.||) pg_catalog.chr(92)
            OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||) pg_catalog.chr(92) OPERATOR(pg_catalog.||) '1', 'g')
        WHEN s.c OPERATOR(pg_catalog.<=) 31
             OR (s.c OPERATOR(pg_catalog.>=) 127 AND s.c OPERATOR(pg_catalog.<=) 159)
             OR s.c OPERATOR(pg_catalog.=) 92
             OR (s.c OPERATOR(pg_catalog.>=) 8206 AND s.c OPERATOR(pg_catalog.<=) 8207)
             OR (s.c OPERATOR(pg_catalog.>=) 8232 AND s.c OPERATOR(pg_catalog.<=) 8238)
             OR (s.c OPERATOR(pg_catalog.>=) 8294 AND s.c OPERATOR(pg_catalog.<=) 8297)
             OR s.c OPERATOR(pg_catalog.=) 65279
        THEN CASE WHEN s.c OPERATOR(pg_catalog.<=) 255
          THEN pg_catalog.chr(92) OPERATOR(pg_catalog.||) 'x' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), 2, '0')
          ELSE pg_catalog.chr(92) OPERATOR(pg_catalog.||) 'u' OPERATOR(pg_catalog.||)
            pg_catalog.lpad(pg_catalog.to_hex(s.c), 4, '0') END
        ELSE s.ch END, '' ORDER BY s.i)
    FROM (SELECT n.i, pg_catalog.substr(g.name, n.i, 1) AS ch,
            CASE WHEN pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.=) 'UTF8'
                   OR (pg_catalog.getdatabaseencoding() OPERATOR(pg_catalog.<>) 'SQL_ASCII'
                     AND pg_catalog.pg_encoding_max_length(pg_catalog.pg_char_to_encoding(pg_catalog.getdatabaseencoding())) OPERATOR(pg_catalog.=) 1)
                 THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1))
                 WHEN pg_catalog.octet_length(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.=) 1
                 THEN CASE WHEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) OPERATOR(pg_catalog.<=) 127
                   THEN pg_catalog.ascii(pg_catalog.substr(g.name, n.i, 1)) END END AS c
            FROM pg_catalog.generate_series(1, pg_catalog.length(g.name)) AS n (i)) s) AS name FROM (SELECT DISTINCT d.name FROM (
    SELECT CASE WHEN p.grantee OPERATOR(pg_catalog.=) 0::pg_catalog.oid THEN 'PUBLIC'
      ELSE pg_catalog.quote_ident(pg_catalog.pg_get_userbyid(p.grantee)) END AS name
      FROM (SELECT x.grantee, x.privilege_type FROM pg_catalog.aclexplode(c.relacl) x
            UNION ALL
            SELECT y.grantee, y.privilege_type FROM pg_catalog.pg_attribute a, pg_catalog.aclexplode(a.attacl) y
             WHERE a.attrelid OPERATOR(pg_catalog.=) c.oid) p
     WHERE p.grantee OPERATOR(pg_catalog.<>) c.relowner
       AND p.privilege_type OPERATOR(pg_catalog.<>) 'SELECT'
    UNION ALL
    SELECT pg_catalog.quote_ident(w.rolname::pg_catalog.text) FROM pg_catalog.pg_roles w
     WHERE w.oid OPERATOR(pg_catalog.<>) c.relowner AND NOT w.rolsuper
       AND w.oid OPERATOR(pg_catalog.<>) pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid
       AND EXISTS (SELECT FROM (SELECT wx.grantee FROM pg_catalog.aclexplode(c.relacl) wx
              UNION SELECT wy.grantee FROM pg_catalog.pg_attribute wa, pg_catalog.aclexplode(wa.attacl) wy
               WHERE wa.attrelid OPERATOR(pg_catalog.=) c.oid) wg
            WHERE wg.grantee OPERATOR(pg_catalog.<>) 0::pg_catalog.oid
              AND wg.grantee OPERATOR(pg_catalog.<>) c.relowner
              AND pg_catalog.pg_has_role(w.oid, wg.grantee, 'USAGE'))
       AND pg_catalog.pg_has_role(w.oid, pg_catalog.to_regrole('pg_write_all_data')::pg_catalog.oid, 'MEMBER')) d) g) e) FROM pg_catalog.pg_class c
          WHERE c.oid OPERATOR(pg_catalog.=) 'limes.schema_version'::pg_catalog.regclass), '');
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