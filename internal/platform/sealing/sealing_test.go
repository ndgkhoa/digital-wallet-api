package sealing_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
)

func keyring(tb testing.TB, active string, ids ...string) *sealing.Keyring {
	tb.Helper()
	keys := map[string][]byte{}
	for i, id := range ids {
		keys[id] = bytes.Repeat([]byte{byte(i + 1)}, sealing.KeySize)
	}
	k, err := sealing.NewKeyring(keys, active)
	require.NoError(tb, err)
	return k
}

func TestKeyring_OpensWhatItSealedAfterARotation(t *testing.T) {
	t.Parallel()
	sealed, err := keyring(t, "k1", "k1").Seal([]byte("whsec_secret"), "owner-1")
	require.NoError(t, err)

	plain, err := keyring(t, "k2", "k1", "k2").Open(sealed, "owner-1")

	require.NoError(t, err)
	require.Equal(t, "whsec_secret", string(plain))
	require.Equal(t, "k1", sealed.KeyID)
}

func TestKeyring_RefusesWhatItCannotOpen(t *testing.T) {
	t.Parallel()
	k := keyring(t, "k1", "k1")
	sealed, err := k.Seal([]byte("whsec_secret"), "owner-1")
	require.NoError(t, err)
	tests := []struct {
		name    string
		sealed  sealing.Sealed
		owner   string
		wantErr string
	}{
		{name: "another owner", sealed: sealed, owner: "owner-2", wantErr: "message authentication failed"},
		{name: "an unknown key", sealed: sealing.Sealed{KeyID: "k9", Ciphertext: sealed.Ciphertext}, owner: "owner-1", wantErr: "unknown key"},
		{name: "a cut ciphertext", sealed: sealing.Sealed{KeyID: "k1", Ciphertext: sealed.Ciphertext[:4]}, owner: "owner-1", wantErr: "too short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := k.Open(tt.sealed, tt.owner)

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestNewKeyring_Rejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		keys    map[string][]byte
		wantErr string
	}{
		{name: "no active key", keys: map[string][]byte{"k2": bytes.Repeat([]byte{1}, sealing.KeySize)}, wantErr: "active key"},
		{name: "a short key", keys: map[string][]byte{"k1": {1, 2}}, wantErr: "32 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := sealing.NewKeyring(tt.keys, "k1")

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
	_, err := sealing.ParseKey("c2hvcnQ=")
	require.ErrorContains(t, err, "32 bytes")
}
