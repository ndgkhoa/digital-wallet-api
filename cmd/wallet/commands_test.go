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
	for _, tt := range []struct {
		command func() *cobra.Command
		args    []string
		want    string
	}{
		{newServeCommand, nil, "WALLET_DB_URL"},
		{newWorkerCommand, nil, "WALLET_DB_URL"},
		{newSeedCommand, []string{"--customers", "1"}, "WALLET_DB_URL"},
		{newMigrateCommand, nil, "WALLET_DB_MIGRATE_URL"},
	} {
		command := tt.command()
		command.SetArgs(tt.args)
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)
		require.ErrorContains(t, command.ExecuteContext(t.Context()), tt.want, command.Use)
	}
	t.Setenv("WALLET_ENV", "nowhere")
	require.ErrorContains(t, newWorkerCommand().ExecuteContext(t.Context()), "WALLET_ENV")
}
