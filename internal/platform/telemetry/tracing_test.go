package telemetry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetupTracing_ExportsWithAnEndpoint(t *testing.T) {
	shutdown, err := SetupTracing(t.Context(), TracingConfig{Endpoint: "localhost:4317", Service: "wallet", Version: "v1", Env: "test"})

	require.NoError(t, err)
	require.NoError(t, shutdown(t.Context()))
}
