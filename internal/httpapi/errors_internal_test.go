package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHandlerError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "deadline exceeded is retryable", err: fmt.Errorf("post entry: %w", context.DeadlineExceeded), want: http.StatusServiceUnavailable},
		{name: "any other error is internal", err: errors.New("broken invariant"), want: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/anything", nil)

			handlerError(c, tt.err)

			require.Equal(t, tt.want, response.Code)
		})
	}
}
