package certs_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/certs"
)

var now = time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)

func parse(tb testing.TB, raw []byte) *x509.Certificate {
	tb.Helper()
	block, _ := pem.Decode(raw)
	require.NotNil(tb, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(tb, err)
	return cert
}

func TestAuthority_IssuesCertificatesItsPoolVerifies(t *testing.T) {
	t.Parallel()
	ca, err := certs.NewAuthority("test CA", now, time.Hour)
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(ca.PEM))

	server, err := ca.Server([]string{"localhost", "127.0.0.1"}, now, time.Hour)
	require.NoError(t, err)
	client, err := ca.Client("spiffe://wallet/merchant/shop", now, time.Hour)
	require.NoError(t, err)

	serverCert, clientCert := parse(t, server.Cert), parse(t, client.Cert)
	_, err = serverCert.Verify(x509.VerifyOptions{Roots: pool, DNSName: "localhost", CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	require.NoError(t, err)
	_, err = clientCert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.NoError(t, err)
	require.Equal(t, "spiffe://wallet/merchant/shop", clientCert.URIs[0].String())
	require.Equal(t, "127.0.0.1", serverCert.IPAddresses[0].String())
	_, err = tls.X509KeyPair(client.Cert, client.Key)
	require.NoError(t, err, "the key matches the certificate")
	_, err = clientCert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now.Add(2 * time.Hour), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.ErrorContains(t, err, "expired")
}

func TestAuthority_ClientNeedsAURI(t *testing.T) {
	t.Parallel()
	ca, err := certs.NewAuthority("test CA", now, time.Hour)
	require.NoError(t, err)

	_, err = ca.Client("just a name", now, time.Hour)

	require.ErrorContains(t, err, "not a URI")
}
