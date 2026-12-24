package bank

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// newTransport is unexported, and what it sets is only visible on the transport itself.
func TestNewTransport_KeepsTheDefaultLimits(t *testing.T) {
	t.Parallel()
	defaults := http.DefaultTransport.(*http.Transport)

	got := newTransport(3 * time.Second)

	require.Equal(t, defaults.IdleConnTimeout, got.IdleConnTimeout, "idle connections are closed")
	require.Equal(t, defaults.TLSHandshakeTimeout, got.TLSHandshakeTimeout)
	require.Equal(t, defaults.MaxIdleConns, got.MaxIdleConns)
	require.True(t, got.ForceAttemptHTTP2, "a custom dialer turns HTTP/2 off unless forced")
	require.NotNil(t, got.DialContext)
}
