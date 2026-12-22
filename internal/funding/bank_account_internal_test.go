package funding

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func newTestCipher(tb testing.TB, keys map[string][]byte, active string) *AccountCipher {
	tb.Helper()
	c, err := NewAccountCipher(keys, active, bytes.Repeat([]byte{9}, accountKeySize))
	require.NoError(tb, err)
	return c
}

func TestAccountCipher_OpensWhatItSealedAfterARotation(t *testing.T) {
	t.Parallel()
	old := newTestCipher(t, map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32)}, "k1")
	sealed, err := old.seal("0123456789", "WDR-AAAAAAAAAA")
	require.NoError(t, err)
	rotated := newTestCipher(t, map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32), "k2": bytes.Repeat([]byte{2}, 32)}, "k2")

	number, err := rotated.open(sealed, "WDR-AAAAAAAAAA")
	require.NoError(t, err)
	resealed, err := rotated.seal("0123456789", "WDR-AAAAAAAAAA")
	require.NoError(t, err)

	require.Equal(t, "0123456789", number)
	require.Equal(t, "6789", sealed.last4)
	require.Equal(t, "k2", resealed.keyID)
	require.Equal(t, sealed.lookup, resealed.lookup, "the lookup hash survives a key rotation")
	require.NotContains(t, string(sealed.ciphertext), "0123456789")
}

func TestAccountCipher_RefusesWhatItCannotOpen(t *testing.T) {
	t.Parallel()
	c := newTestCipher(t, map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32)}, "k1")
	sealed, err := c.seal("0123456789", "WDR-AAAAAAAAAA")
	require.NoError(t, err)
	tests := []struct {
		name    string
		sealed  sealedAccount
		owner   string
		wantErr string
	}{
		{name: "copied to another withdrawal", sealed: sealed, owner: "WDR-BBBBBBBBBB", wantErr: "open bank account"},
		{name: "unknown key", sealed: sealedAccount{keyID: "k9", ciphertext: sealed.ciphertext}, owner: "WDR-AAAAAAAAAA", wantErr: "unknown key"},
		{name: "truncated", sealed: sealedAccount{keyID: "k1", ciphertext: sealed.ciphertext[:4]}, owner: "WDR-AAAAAAAAAA", wantErr: "too short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := c.open(tt.sealed, tt.owner)

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestNewAccountCipher_Rejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		keys   map[string][]byte
		active string
		lookup []byte
	}{
		{name: "active key missing", keys: map[string][]byte{"k1": make([]byte, 32)}, active: "k2", lookup: make([]byte, 32)},
		{name: "short lookup key", keys: map[string][]byte{"k1": make([]byte, 32)}, active: "k1", lookup: make([]byte, 16)},
		{name: "short account key", keys: map[string][]byte{"k1": make([]byte, 16)}, active: "k1", lookup: make([]byte, 32)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := NewAccountCipher(tt.keys, tt.active, tt.lookup)

			require.ErrorContains(t, err, "account")
		})
	}
}

func TestWithdrawal_TransitionFollowsTheTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		from, to WithdrawalStatus
		allowed  bool
	}{
		{Pending, Processing, true},
		{Pending, Succeeded, true},
		{Pending, Failed, true},
		{Processing, Succeeded, true},
		{Processing, Failed, true},
		{Processing, Pending, false},
		{Succeeded, Failed, false},
		{Failed, Succeeded, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.from)+" to "+string(tt.to), func(t *testing.T) {
			t.Parallel()
			w := Withdrawal{status: tt.from}

			err := w.transition(tt.to, w.createdAt)

			require.Equal(t, tt.allowed, err == nil, "%v", err)
		})
	}
}
