package telemetry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
)

func TestSetupTracing_ExportsWithAnEndpoint(t *testing.T) {
	shutdown, err := telemetry.SetupTracing(t.Context(), telemetry.TracingConfig{Endpoint: "localhost:4317", Service: "wallet", Version: "v1", Env: "test"})

	require.NoError(t, err)
	require.NoError(t, shutdown(t.Context()))
}
