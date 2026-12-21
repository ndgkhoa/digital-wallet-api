package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

const contractUnderTest = `
openapi: 3.0.3
info: {title: test, version: "1"}
paths:
  /v1/things/{id}:
    post:
      operationId: createThing
      parameters:
        - {name: id, in: path, required: true, schema: {type: string, format: uuid, pattern: '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'}}
        - {name: limit, in: query, required: false, schema: {type: integer, maximum: 100}}
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              required: [amount]
              properties:
                amount: {type: string, pattern: '^[0-9]+$'}
                note: {type: string, maxLength: 5}
      responses:
        "204": {description: created}
`

func TestValidateRequests(t *testing.T) {
	t.Parallel()
	const path = "/v1/things/0193f2c4-7b1e-7cc2-9a51-3b0e8f1d2a77"
	tests := []struct {
		name        string
		target      string
		contentType string
		body        string
		wantStatus  int
		wantCode    string
		wantFields  []httpserver.FieldError
	}{
		{
			name:        "valid request reaches the handler",
			target:      path,
			contentType: "application/json",
			body:        `{"amount":"100"}`,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "each broken field is reported",
			target:      path,
			contentType: "application/json",
			body:        `{"amount":"1.5","note":"too long"}`,
			wantStatus:  http.StatusBadRequest,
			wantCode:    "validation_failed",
			wantFields:  []httpserver.FieldError{{Field: "amount", Code: "pattern"}, {Field: "note", Code: "max_length"}},
		},
		{
			name:        "unknown field is rejected",
			target:      path,
			contentType: "application/json",
			body:        `{"amount":"1","role":"admin"}`,
			wantStatus:  http.StatusBadRequest,
			wantCode:    "validation_failed",
			wantFields:  []httpserver.FieldError{{Field: "role", Code: "unknown"}},
		},
		{
			name:        "bad path and query parameters are named",
			target:      "/v1/things/not-a-uuid?limit=500",
			contentType: "application/json",
			body:        `{"amount":"1"}`,
			wantStatus:  http.StatusBadRequest,
			wantCode:    "validation_failed",
			wantFields:  []httpserver.FieldError{{Field: "path.id", Code: "pattern"}, {Field: "query.limit", Code: "maximum"}},
		},
		{
			name:        "missing body is required",
			target:      path,
			contentType: "application/json",
			wantStatus:  http.StatusBadRequest,
			wantCode:    "validation_failed",
			wantFields:  []httpserver.FieldError{{Field: "body", Code: "required"}},
		},
		{
			name:        "other media types are refused",
			target:      path,
			contentType: "text/plain",
			body:        "amount=1",
			wantStatus:  http.StatusUnsupportedMediaType,
			wantCode:    "unsupported_media_type",
		},
		{
			name:        "unknown path is not found",
			target:      "/v1/unknown",
			contentType: "application/json",
			body:        `{}`,
			wantStatus:  http.StatusNotFound,
			wantCode:    "not_found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			router := contractRouter(t)
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tt.target, strings.NewReader(tt.body))
			request.Header.Set("Content-Type", tt.contentType)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode == "" {
				return
			}
			var problem httpserver.Problem
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &problem))
			require.Equal(t, tt.wantCode, problem.Code)
			require.ElementsMatch(t, tt.wantFields, problem.Errors)
		})
	}
}

func contractRouter(tb testing.TB) *gin.Engine {
	tb.Helper()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(contractUnderTest))
	require.NoError(tb, err)
	validate, err := httpapi.ValidateRequests(spec, openapi3filter.NoopAuthenticationFunc)
	require.NoError(tb, err)
	router := gin.New()
	router.Use(validate)
	router.POST("/v1/things/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return router
}
