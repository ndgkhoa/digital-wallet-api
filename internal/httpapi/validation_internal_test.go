package httpapi

import (
	"errors"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

// kin-openapi does not send these shapes today; the fallbacks keep them safe.
func TestViolation_UnknownShapesAreInvalid(t *testing.T) {
	t.Parallel()
	parameter := &openapi3.Parameter{In: "query", Name: "limit"}
	errs := openapi3.MultiError{
		errors.New("not a request error"),
		&openapi3filter.RequestError{Parameter: parameter, Err: errors.New("cannot parse")},
		&openapi3filter.RequestError{Err: errors.New("cannot decode")},
		&openapi3filter.RequestError{Err: &openapi3.SchemaError{}},
	}

	got := violation(errs).fields

	require.Equal(t, []httpserver.FieldError{
		{Field: "request", Code: fieldInvalid},
		{Field: "query.limit", Code: fieldInvalid},
		{Field: "body", Code: fieldInvalid},
		{Field: "body", Code: fieldInvalid},
	}, got)
}
