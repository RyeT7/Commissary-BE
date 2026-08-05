-- Provisioning, not schema. Creates the identities; migration 0010 grants them
-- privileges. Kept separate because a migration must never contain a password,
-- and because in production these roles come from your DBA or cloud provider.
--
-- The official Postgres image only runs this on FIRST init of an empty data
-- directory. If the postgres-data volume already exists, run
-- `docker compose -f docker-compose.dev.yml down -v` to re-provision.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'commissary_app') THEN
        CREATE ROLE commissary_app NOLOGIN;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'commissary_service') THEN
        CREATE ROLE commissary_service LOGIN PASSWORD 'commissary_service';
    END IF;
END
$$;

GRANT commissary_app TO commissary_service;
