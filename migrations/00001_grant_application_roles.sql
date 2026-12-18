-- +goose Up
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE ON TABLES TO wallet_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO wallet_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO wallet_readonly;
GRANT SELECT ON goose_db_version TO wallet_app, wallet_readonly;

