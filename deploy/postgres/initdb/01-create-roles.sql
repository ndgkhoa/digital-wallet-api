-- Local and test databases only. Passwords here are for development containers.
CREATE ROLE wallet_owner LOGIN PASSWORD 'wallet_owner';
CREATE ROLE wallet_app LOGIN PASSWORD 'wallet_app';
CREATE ROLE wallet_readonly LOGIN PASSWORD 'wallet_readonly';

DO $$
BEGIN
  EXECUTE format('ALTER DATABASE %I OWNER TO wallet_owner', current_database());
END
$$;

ALTER SCHEMA public OWNER TO wallet_owner;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO wallet_app, wallet_readonly;
