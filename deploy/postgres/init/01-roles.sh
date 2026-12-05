#!/bin/sh
# Local development only: creates the login roles of the API and worker.
# Runs once, when the Postgres data volume is first initialised.
#
# POSTGRES_USER (nexus_owner) owns the schema and runs migrations.
# nexus_api is a LOGIN role in group nexus_app: no DDL, no BYPASSRLS, and no
# UPDATE/DELETE on append-only tables (grants live in the migrations).
# nexus_worker is a LOGIN role in group nexus_platform (maintenance jobs).
#
# An existing local volume won't re-run this script; create the worker role
# by hand once (see README "Upgrading a local database").
set -eu

psql -v ON_ERROR_STOP=1 \
     --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
     -v api_password="$NEXUS_API_DB_PASSWORD" \
     -v worker_password="$NEXUS_WORKER_DB_PASSWORD" <<'SQL'
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_app') THEN
    CREATE ROLE nexus_app NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_platform') THEN
    CREATE ROLE nexus_platform NOLOGIN;
  END IF;
END
$$;

SELECT format('CREATE ROLE nexus_api LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD %L IN ROLE nexus_app', :'api_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_api')
\gexec

-- Worker: background jobs and maintenance (purging expired auth rows,
-- audit partitions). In nexus_platform, not nexus_app.
SELECT format('CREATE ROLE nexus_worker LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD %L IN ROLE nexus_platform', :'worker_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_worker')
\gexec
SQL
