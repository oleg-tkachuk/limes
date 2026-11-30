-- The policy functions of 007_pin_catalog_names.sql compared the tenant
-- setting with '' through nullif, whose equality is the one the session's
-- search path finds: a look-alike = (text, text) in a schema ahead of
-- pg_catalog ran in every statement a policy checks, as whatever role ran
-- it. A CASE on the catalog's operator, named in full, compares the same,
-- and the functions stay plain SQL the planner inlines.

CREATE OR REPLACE FUNCTION limes.tenant_visible(tenant pg_catalog.uuid) RETURNS pg_catalog.bool
LANGUAGE sql STABLE AS $$
    SELECT coalesce(pg_catalog.current_setting('limes.all_tenants', true) OPERATOR(pg_catalog.=) ANY (ARRAY['on', 'read']::pg_catalog.text[]), false)
        OR tenant OPERATOR(pg_catalog.=) (CASE WHEN pg_catalog.current_setting('limes.tenant_id', true) OPERATOR(pg_catalog.=) ''::pg_catalog.text THEN NULL
            ELSE pg_catalog.current_setting('limes.tenant_id', true) END)::pg_catalog.uuid
$$;

CREATE OR REPLACE FUNCTION limes.tenant_writable(tenant pg_catalog.uuid) RETURNS pg_catalog.bool
LANGUAGE sql STABLE AS $$
    SELECT coalesce(pg_catalog.current_setting('limes.all_tenants', true) OPERATOR(pg_catalog.=) 'on', false)
        OR tenant OPERATOR(pg_catalog.=) (CASE WHEN pg_catalog.current_setting('limes.tenant_id', true) OPERATOR(pg_catalog.=) ''::pg_catalog.text THEN NULL
            ELSE pg_catalog.current_setting('limes.tenant_id', true) END)::pg_catalog.uuid
$$;
