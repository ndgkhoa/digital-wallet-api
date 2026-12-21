package identity_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func testPINHasher(tb testing.TB) *identity.PINHasher {
	tb.Helper()
	hasher, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1", fastParams)
	require.NoError(tb, err)
	return hasher
}

func hashPIN(tb testing.TB, hasher *identity.PINHasher, user uuid.UUID, pin string) string {
	tb.Helper()
	stored, err := hasher.Hash(tb.Context(), user, pin)
	require.NoError(tb, err)
	return stored
}

func TestPINHasher_PeppersThenHashesWithArgon2id(t *testing.T) {
	t.Parallel()
	hasher, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1", identity.PINParams)
	require.NoError(t, err)

	stored := hashPIN(t, hasher, ids.New(), "482917")

	require.True(t, strings.HasPrefix(stored, "p1$argon2id$v=19$m=8192,t=1,p=1$"), stored)
	require.NotContains(t, stored, "482917")
}

func TestPINHasher_VerifiesOnlyTheSameUserAndPIN(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	alice, bob := ids.New(), ids.New()
	stored := hashPIN(t, hasher, alice, "482917")

	require.NotEqual(t, stored, hashPIN(t, hasher, alice, "482917"), "each hash has its own salt")
	tests := []struct {
		name string
		user uuid.UUID
		pin  string
		want bool
	}{
		{name: "same user and PIN", user: alice, pin: "482917", want: true},
		{name: "other PIN", user: alice, pin: "482918"},
		{name: "other user", user: bob, pin: "482917"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := hasher.Verify(t.Context(), tt.user, tt.pin, stored)

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestPINHasher_VerifiesHashesOfOlderKeys(t *testing.T) {
	t.Parallel()
	user := ids.New()
	stored := hashPIN(t, testPINHasher(t), user, "482917")
	rotated, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32), "p2": bytes.Repeat([]byte{2}, 32)}, "p2", fastParams)
	require.NoError(t, err)

	ok, err := rotated.Verify(t.Context(), user, "482917", stored)

	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(hashPIN(t, rotated, user, "482917"), "p2$argon2id$"))
}

func TestPINHasher_Rejects(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	tests := []struct {
		name   string
		stored string
	}{
		{name: "empty", stored: ""},
		{name: "replaced on closure", stored: "!"},
		{name: "unknown key", stored: "p9$argon2id$v=19$m=8192,t=1,p=1$AAAA$AAAA"},
		{name: "not a hash", stored: "p1$not-a-hash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := hasher.Verify(t.Context(), ids.New(), "482917", tt.stored)

			require.ErrorIs(t, err, identity.ErrMalformedPINHash)
		})
	}
	_, err := identity.NewPINHasher(map[string][]byte{"p1": {1}}, "p1", fastParams)
	require.ErrorContains(t, err, "must be 32 bytes")
	_, err = identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p2", fastParams)
	require.ErrorContains(t, err, "must contain the active key")
	_, err = identity.ParsePINKey("short")
	require.ErrorContains(t, err, "PIN key must be 32 bytes")
}
