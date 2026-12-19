package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
