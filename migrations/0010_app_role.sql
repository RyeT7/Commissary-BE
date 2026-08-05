-- Privileges only. This migration never creates a LOGIN role and never sets a
-- password: commissary_app is a NOLOGIN group role that holds the application's
-- rights, and whatever login role the app actually connects as is granted
-- membership out of band (see deployments/postgres-init/, or your DBA).

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'commissary_app') THEN
        CREATE ROLE commissary_app NOLOGIN;
    END IF;
END
$$;

-- Postgres 15+ already withholds CREATE on public from PUBLIC; this makes the
-- intent explicit and covers older servers. The migration role keeps CREATE
-- through schema ownership, so only the app role is affected.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;

GRANT USAGE ON SCHEMA public TO commissary_app;

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO commissary_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO commissary_app;

-- Without these, every table added by a future migration would be inaccessible
-- to the app until someone remembered to grant it by hand. They bind to the
-- role running this statement, so migrations must always run as that same role.
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO commissary_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO commissary_app;
