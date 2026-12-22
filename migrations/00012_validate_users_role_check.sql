-- +goose Up
-- Its own transaction, so validating the widened check does not hold the lock of its change.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE users VALIDATE CONSTRAINT users_role_check;
