package api_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/api"
)

func TestSpec_IsValid(t *testing.T) {
	t.Parallel()

	spec, err := api.Spec()

	require.NoError(t, err)
	require.NoError(t, spec.Validate(t.Context()))
	require.NotNil(t, spec.Paths.Find("/v1/transfers"))
}
