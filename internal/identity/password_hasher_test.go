package identity_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

var fastParams = identity.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

func TestPasswordHasher_VerifiesOnlyTheSameSecret(t *testing.T) {
	t.Parallel()
	hasher, err := identity.NewPasswordHasher(fastParams, 1)
	require.NoError(t, err)

	hash, err := hasher.Hash(t.Context(), "correct horse")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(hash, "$argon2id$v=19$m=64,t=1,p=1$"))

	ok, err := hasher.Verify(t.Context(), "correct horse", hash)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = hasher.Verify(t.Context(), "correct horse ", hash)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestPasswordHasher_SaltsEveryHash(t *testing.T) {
	t.Parallel()
	hasher, err := identity.NewPasswordHasher(fastParams, 1)
	require.NoError(t, err)
	first, err := hasher.Hash(t.Context(), "same")
	require.NoError(t, err)
	second, err := hasher.Hash(t.Context(), "same")
	require.NoError(t, err)
	require.NotEqual(t, first, second)
}

func TestPasswordHasher_VerifiesHashesMadeWithOtherParameters(t *testing.T) {
	t.Parallel()
	old, err := identity.NewPasswordHasher(fastParams, 1)
	require.NoError(t, err)
	hash, err := old.Hash(t.Context(), "secret")
	require.NoError(t, err)

	stronger := fastParams
	stronger.Iterations = 2
	current, err := identity.NewPasswordHasher(stronger, 1)
	require.NoError(t, err)
	ok, err := current.Verify(t.Context(), "secret", hash)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestPasswordHasher_RejectsMalformedHashes(t *testing.T) {
	t.Parallel()
	hasher, err := identity.NewPasswordHasher(fastParams, 1)
	require.NoError(t, err)
	tests := []struct {
		name    string
		encoded string
	}{
		{name: "empty", encoded: ""},
		{name: "plain text", encoded: "plain"},
		{name: "other algorithm", encoded: "$argon2i$v=19$m=64,t=1,p=1$c2FsdA$a2V5"},
		{name: "bad parameters", encoded: "$argon2id$v=19$m=x$c2FsdA$a2V5"},
		{name: "bad salt", encoded: "$argon2id$v=19$m=64,t=1,p=1$!!$a2V5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := hasher.Verify(t.Context(), "secret", tt.encoded)

			require.ErrorIs(t, err, identity.ErrMalformedPasswordHash)
		})
	}
}

func TestNewPasswordHasher_RejectsWeakParameters(t *testing.T) {
	t.Parallel()
	weak := fastParams
	weak.SaltLength = 8
	_, err := identity.NewPasswordHasher(weak, 1)
	require.ErrorContains(t, err, "below the minimum")
	_, err = identity.NewPasswordHasher(fastParams, 0)
	require.ErrorContains(t, err, "at least one slot")
}
