package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestCertsCommand_WritesCertificatesTheServerAndMerchantAccept(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "certs")
	var out bytes.Buffer
	command := newCertsCommand()
	command.SetArgs([]string{"--out", dir})
	command.SetOut(&out)

	require.NoError(t, command.Execute())

	read := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		return raw
	}
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(read("ca.pem")))
	merchant, err := tls.X509KeyPair(read("merchant.pem"), read("merchant-key.pem"))
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(merchant.Certificate[0])
	require.NoError(t, err)
	_, err = tls.X509KeyPair(read("server.pem"), read("server-key.pem"))
	require.NoError(t, err)
	info, err := os.Stat(dir)
	require.NoError(t, err)

	require.Equal(t, sample.Get().MerchantIdentity, leaf.URIs[0].String(), "the seeded merchant can call with it")
	_, err = leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm(), "the container's user can enter it")
	require.Contains(t, out.String(), "wrote 5 files")
}

func TestCertsCommand_RefusesAMerchantThatIsNotAURI(t *testing.T) {
	t.Parallel()
	command := newCertsCommand()
	command.SetArgs([]string{"--out", t.TempDir(), "--merchant", "just a name"})
	command.SetOut(&bytes.Buffer{})

	require.ErrorContains(t, command.Execute(), "not a URI")
}

func TestCertsCommand_ReportsAnOutputItCannotWrite(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		prepare func(t *testing.T) string
		wantErr error
	}{
		{name: "a file where the directory goes", prepare: func(t *testing.T) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), "certs")
			require.NoError(t, os.WriteFile(path, nil, 0o600))
			return path
		}, wantErr: syscall.ENOTDIR},
		{name: "a directory where a certificate goes", prepare: func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "ca.pem"), 0o750))
			return dir
		}, wantErr: syscall.EISDIR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			command := newCertsCommand()
			command.SetArgs([]string{"--out", tt.prepare(t)})
			command.SetOut(&bytes.Buffer{})

			require.ErrorIs(t, command.Execute(), tt.wantErr)
		})
	}
}
