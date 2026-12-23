package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

func TestHealthcheckCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		wantErr string
	}{
		{name: "alive service exits zero", status: http.StatusOK},
		{name: "failing service is an error", status: http.StatusServiceUnavailable, wantErr: "503 Service Unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) }))
			t.Cleanup(server.Close)
			command := newHealthcheckCommand()
			command.SetArgs([]string{"--url", server.URL + "/livez"})
			command.SetContext(t.Context())

			err := command.Execute()

			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestKeygenCommand_PrintsAKeyTheServiceAccepts(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	command := newKeygenCommand()
	command.SetArgs([]string{"--id", "k1"})
	command.SetOut(&out)

	require.NoError(t, command.Execute())

	id, seed, ok := strings.Cut(strings.TrimSpace(out.String()), ":")
	require.True(t, ok)
	require.Equal(t, "k1", id)
	_, err := identity.ParseSigningKey(seed)
	require.NoError(t, err)
}

func TestCommands_StopOnMissingConfiguration(t *testing.T) {
	t.Setenv("WALLET_ENV", "test")
	t.Setenv("WALLET_DB_URL", "")
	tests := []struct {
		name    string
		command func() *cobra.Command
		args    []string
		wantErr string
	}{
		{name: "serve", command: newServeCommand, wantErr: "WALLET_DB_URL"},
		{name: "worker", command: newWorkerCommand, wantErr: "WALLET_DB_URL"},
		{name: "seed", command: newSeedCommand, args: []string{"--customers", "1"}, wantErr: "WALLET_DB_URL"},
		{name: "migrate", command: newMigrateCommand, wantErr: "WALLET_DB_MIGRATE_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command := tt.command()
			command.SetArgs(tt.args)
			command.SetOut(io.Discard)
			command.SetErr(io.Discard)

			err := command.ExecuteContext(t.Context())

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
	t.Setenv("WALLET_ENV", "nowhere")
	require.ErrorContains(t, newWorkerCommand().ExecuteContext(t.Context()), "WALLET_ENV")
}

func TestReconcileCommand_Refuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "no date", args: []string{}, wantErr: `required flag(s) "date" not set`},
		{name: "a file that is not there", args: []string{"--date", "2026-12-01", "--file", "/nonexistent/settlement.csv"}, wantErr: "read settlement file"},
		{name: "no database", args: []string{"--date", "2026-12-01", "--file", "commands_test.go"}, wantErr: "WALLET_DB_URL and WALLET_BANK_URL are required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			command := newReconcileCommand()
			command.SetArgs(tt.args)
			command.SetContext(t.Context())
			command.SetOut(io.Discard)
			command.SetErr(io.Discard)

			err := command.Execute()

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestVerifyCommand_PassesOnANewDatabase(t *testing.T) {
	t.Setenv("WALLET_DB_URL", testkit.Postgres(t).AppURL)
	command := newVerifyCommand()
	command.SetArgs(nil)
	command.SetContext(t.Context())

	require.NoError(t, command.Execute())
}

func TestVerifyCommand_NeedsTheDatabase(t *testing.T) {
	command := newVerifyCommand()
	command.SetArgs(nil)
	command.SetContext(t.Context())
	t.Setenv("WALLET_DB_URL", "")

	err := command.Execute()

	require.ErrorContains(t, err, "WALLET_DB_URL is required")
}
