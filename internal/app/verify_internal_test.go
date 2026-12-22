package app

import (
	"bytes"
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestVerify_ChecksTheLedger(t *testing.T) {
	database := testkit.Postgres(t)
	t.Setenv("WALLET_DB_URL", database.AppURL)
	cfg, err := LoadConfig()
	require.NoError(t, err)
	var logs bytes.Buffer

	require.NoError(t, Verify(t.Context(), cfg, Info{Stdout: &logs}))
	require.Contains(t, logs.String(), `"msg":"ledger consistent"`)

	owner, err := pgx.Connect(t.Context(), database.OwnerURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	_, err = owner.Exec(t.Context(), "UPDATE ledger_accounts SET credits = credits + 1 WHERE code = 'suspense'")
	require.NoError(t, err, "the owner can break a balance; the app role cannot")

	err = Verify(t.Context(), cfg, Info{Stdout: &logs})
	require.ErrorIs(t, err, ErrLedgerInconsistent)
	require.Contains(t, logs.String(), `"mismatched_accounts":1`)
	require.ErrorContains(t, Verify(t.Context(), Config{}, Info{}), "WALLET_DB_URL")
}

func TestVerify_ReportsADatabaseItCannotReach(t *testing.T) {
	t.Setenv("WALLET_DB_URL", "postgres://wallet_app:x@127.0.0.1:1/wallet?sslmode=disable")
	t.Setenv("WALLET_DB_CONNECT_TIMEOUT", "1s")
	cfg, err := LoadConfig()
	require.NoError(t, err)

	err = Verify(t.Context(), cfg, Info{Stdout: &bytes.Buffer{}})

	require.ErrorContains(t, err, "127.0.0.1:1")
}
