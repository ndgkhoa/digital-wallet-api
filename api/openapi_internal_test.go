package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoad_RejectsBrokenYAML(t *testing.T) {
	t.Parallel()

	_, err := load([]byte("openapi: [unclosed"))

	require.ErrorContains(t, err, "load OpenAPI document")
}
