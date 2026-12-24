package webhook

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// newTransport is unexported, and its limits are only visible on the transport itself.
func TestNewTransport_ClosesIdleConnectionsAndRefusesProxies(t *testing.T) {
	t.Parallel()

	got := newTransport(SenderConfig{})

	require.Equal(t, http.DefaultTransport.(*http.Transport).IdleConnTimeout, got.IdleConnTimeout)
	require.Equal(t, 2, got.MaxIdleConnsPerHost)
	require.Nil(t, got.Proxy, "a proxy would hide the address the guard checks")
}
