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

func testPINHasher(t *testing.T) *identity.PINHasher {
	t.Helper()
	hasher, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p1")
	require.NoError(t, err)
	return hasher
}

func hashPIN(t *testing.T, hasher *identity.PINHasher, user uuid.UUID, pin string) string {
	t.Helper()
	stored, err := hasher.Hash(t.Context(), user, pin)
	require.NoError(t, err)
	return stored
}

func TestPINHasher_PeppersThenHashesWithArgon2id(t *testing.T) {
	t.Parallel()
	stored := hashPIN(t, testPINHasher(t), ids.New(), "482917")

	require.True(t, strings.HasPrefix(stored, "p1$argon2id$v=19$m=8192,t=1,p=1$"), stored)
	require.NotContains(t, stored, "482917")
}

func TestPINHasher_VerifiesOnlyTheSameUserAndPIN(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	alice, bob := ids.New(), ids.New()
	stored := hashPIN(t, hasher, alice, "482917")

	require.NotEqual(t, stored, hashPIN(t, hasher, alice, "482917"), "each hash has its own salt")
	for _, tt := range []struct {
		user uuid.UUID
		pin  string
		want bool
	}{
		{alice, "482917", true},
		{alice, "482918", false},
		{bob, "482917", false},
	} {
		ok, err := hasher.Verify(t.Context(), tt.user, tt.pin, stored)
		require.NoError(t, err)
		require.Equal(t, tt.want, ok)
	}
}

func TestPINHasher_VerifiesHashesOfOlderKeys(t *testing.T) {
	t.Parallel()
	user := ids.New()
	stored := hashPIN(t, testPINHasher(t), user, "482917")
	rotated, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32), "p2": bytes.Repeat([]byte{2}, 32)}, "p2")
	require.NoError(t, err)

	ok, err := rotated.Verify(t.Context(), user, "482917", stored)

	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(hashPIN(t, rotated, user, "482917"), "p2$argon2id$"))
}

func TestPINHasher_Rejects(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	for _, stored := range []string{"", "!", "p9$argon2id$v=19$m=8192,t=1,p=1$AAAA$AAAA", "p1$not-a-hash"} {
		_, err := hasher.Verify(t.Context(), ids.New(), "482917", stored)
		require.ErrorIs(t, err, identity.ErrMalformedPINHash, stored)
	}
	_, err := identity.NewPINHasher(map[string][]byte{"p1": {1}}, "p1")
	require.Error(t, err)
	_, err = identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p2")
	require.Error(t, err)
	_, err = identity.ParsePINKey("short")
	require.Error(t, err)
}
