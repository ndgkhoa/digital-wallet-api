package webhook_test

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/webhook"
)

var (
	// secret is made here rather than written out, so it is plainly not a real one.
	secret = "whsec_" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	at     = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
)

func tlsServer(tb testing.TB, handler http.HandlerFunc) (*httptest.Server, *x509.CertPool) {
	tb.Helper()
	server := httptest.NewTLSServer(handler)
	tb.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return server, roots
}

func TestSender_RefusesPrivateAddresses(t *testing.T) {
	t.Parallel()
	server, roots := tlsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	sender := webhook.NewSender(webhook.SenderConfig{RootCAs: roots})

	_, err := sender.Send(t.Context(), server.URL, secret, "msg_1", []byte(`{}`), at)

	require.ErrorIs(t, err, webhook.ErrBlockedAddress, "127.0.0.1 is refused after resolution")
	require.ErrorIs(t, err, webhook.ErrNotDelivered)
}

func TestSender_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	server, roots := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://169.254.169.254/latest/meta-data", http.StatusFound)
	})
	sender := webhook.NewSender(webhook.SenderConfig{AllowPrivateNetworks: true, RootCAs: roots})

	code, err := sender.Send(t.Context(), server.URL, secret, "msg_1", []byte(`{}`), at)

	require.ErrorIs(t, err, webhook.ErrNotDelivered)
	require.Equal(t, http.StatusFound, code, "the redirect is the answer, not a hop")
}

func TestSender_SignsAndSendsTheHeaders(t *testing.T) {
	t.Parallel()
	got := make(chan http.Header, 1)
	server, roots := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Clone()
		w.WriteHeader(http.StatusAccepted)
	})
	sender := webhook.NewSender(webhook.SenderConfig{AllowPrivateNetworks: true, RootCAs: roots})

	code, err := sender.Send(t.Context(), server.URL, secret, "msg_1", []byte(`{"a":1}`), at)

	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, code)
	header := <-got
	require.Equal(t, "msg_1", header.Get("webhook-id"))
	require.Equal(t, "1797822000", header.Get("webhook-timestamp"))
	require.Regexp(t, `^v1,[A-Za-z0-9+/]+=*$`, header.Get("webhook-signature"))
	require.Equal(t, "application/json", header.Get("Content-Type"))
}

func TestSender_RefusesABadSecret(t *testing.T) {
	t.Parallel()
	sender := webhook.NewSender(webhook.SenderConfig{})

	_, err := sender.Send(t.Context(), "https://shop.example", "whsec_!!!", "msg_1", []byte(`{}`), at)

	require.ErrorContains(t, err, "read webhook secret")
}
