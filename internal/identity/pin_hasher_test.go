package identity_test

import (
	"bytes"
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

func TestPINHasher_VerifiesOnlyTheSameUserAndPIN(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	alice, bob := ids.New(), ids.New()
	stored := hasher.Hash(alice, "482917")

	require.NotEqual(t, stored, hasher.Hash(bob, "482917"))
	for _, tt := range []struct {
		user uuid.UUID
		pin  string
		want bool
	}{
		{alice, "482917", true},
		{alice, "482918", false},
		{bob, "482917", false},
	} {
		ok, err := hasher.Verify(tt.user, tt.pin, stored)
		require.NoError(t, err)
		require.Equal(t, tt.want, ok)
	}
}

func TestPINHasher_VerifiesHashesOfOlderKeys(t *testing.T) {
	t.Parallel()
	user := ids.New()
	old := testPINHasher(t)
	stored := old.Hash(user, "482917")
	rotated, err := identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32), "p2": bytes.Repeat([]byte{2}, 32)}, "p2")
	require.NoError(t, err)

	ok, err := rotated.Verify(user, "482917", stored)

	require.NoError(t, err)
	require.True(t, ok)
	require.Contains(t, rotated.Hash(user, "482917"), "$p2$")
}

func TestPINHasher_Rejects(t *testing.T) {
	t.Parallel()
	hasher := testPINHasher(t)
	for _, stored := range []string{"", "!", "argon2id$p1$x", "hmac-sha256$p9$AAAA", "hmac-sha256$p1$%%%"} {
		_, err := hasher.Verify(ids.New(), "482917", stored)
		require.ErrorIs(t, err, identity.ErrMalformedPINHash, stored)
	}
	_, err := identity.NewPINHasher(map[string][]byte{"p1": {1}}, "p1")
	require.Error(t, err)
	_, err = identity.NewPINHasher(map[string][]byte{"p1": bytes.Repeat([]byte{1}, 32)}, "p2")
	require.Error(t, err)
	_, err = identity.ParsePINKey("short")
	require.Error(t, err)
}
