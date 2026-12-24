-- +goose Up
-- The default grant gave the app INSERT and UPDATE on this view too; it only reads it.
REVOKE INSERT, UPDATE ON wallet_outgoing FROM wallet_app;
