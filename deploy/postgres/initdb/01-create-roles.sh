#!/bin/sh
set -eu

psql --no-psqlrc -v ON_ERROR_STOP=1 \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  --set owner_password="${WALLET_OWNER_PASSWORD:?}" \
  --set app_password="${WALLET_APP_PASSWORD:?}" \
  --set readonly_password="${WALLET_READONLY_PASSWORD:?}" <<'SQL'
CREATE ROLE wallet_owner LOGIN PASSWORD :'owner_password';
CREATE ROLE wallet_app LOGIN PASSWORD :'app_password';
CREATE ROLE wallet_readonly LOGIN PASSWORD :'readonly_password';

SELECT format('ALTER DATABASE %I OWNER TO wallet_owner', current_database()) \gexec

ALTER SCHEMA public OWNER TO wallet_owner;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO wallet_app, wallet_readonly;
SQL
