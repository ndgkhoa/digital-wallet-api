package identity_test

import (
	"crypto/ed25519"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

var tokenStart = time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)

func signingKey(tb testing.TB) ed25519.PrivateKey {
	tb.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(tb, err)
	return key
}

func tokenConfig(keys map[string]ed25519.PrivateKey, active string) identity.TokenConfig {
	return identity.TokenConfig{Issuer: "wallet", Audience: "wallet-api", TTL: 15 * time.Minute, Keys: keys, ActiveKeyID: active}
}

func newTokens(tb testing.TB, cfg identity.TokenConfig, clk *testkit.Clock) *identity.AccessTokens {
	tb.Helper()
	tokens, err := identity.NewAccessTokens(cfg, clk)
	require.NoError(tb, err)
	return tokens
}

func TestAccessTokens_RoundTrip(t *testing.T) {
	t.Parallel()
	clk := testkit.NewClock(tokenStart)
	tokens := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k1": signingKey(t)}, "k1"), clk)
	actor := identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleCustomer}

	token, err := tokens.Issue(actor)
	require.NoError(t, err)
	require.Equal(t, tokenStart.Add(15*time.Minute), token.ExpiresAt)
	require.Equal(t, 15*time.Minute, token.ExpiresIn)

	got, err := tokens.Verify(token.Value)
	require.NoError(t, err)
	require.Equal(t, actor, got)
}

func TestAccessTokens_RejectsExpiredTokens(t *testing.T) {
	t.Parallel()
	clk := testkit.NewClock(tokenStart)
	tokens := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k1": signingKey(t)}, "k1"), clk)
	token, err := tokens.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleCustomer})
	require.NoError(t, err)

	clk.Advance(15*time.Minute + 31*time.Second)
	_, err = tokens.Verify(token.Value)
	require.ErrorIs(t, err, identity.ErrInvalidToken)
	require.ErrorIs(t, err, jwt.ErrTokenExpired)
}

func TestAccessTokens_VerifiesTokensSignedWithARotatedKey(t *testing.T) {
	t.Parallel()
	clk := testkit.NewClock(tokenStart)
	oldKey, newKey := signingKey(t), signingKey(t)
	before := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k1": oldKey}, "k1"), clk)
	token, err := before.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleAdmin})
	require.NoError(t, err)

	after := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k1": oldKey, "k2": newKey}, "k2"), clk)
	_, err = after.Verify(token.Value)
	require.NoError(t, err)

	retired := newTokens(t, tokenConfig(map[string]ed25519.PrivateKey{"k2": newKey}, "k2"), clk)
	_, err = retired.Verify(token.Value)
	require.ErrorIs(t, err, identity.ErrInvalidToken)
}

func TestAccessTokens_RejectsForgedTokens(t *testing.T) {
	t.Parallel()
	clk := testkit.NewClock(tokenStart)
	key := signingKey(t)
	cfg := tokenConfig(map[string]ed25519.PrivateKey{"k1": key}, "k1")
	tokens := newTokens(t, cfg, clk)
	valid, err := tokens.Issue(identity.Actor{UserID: ids.New(), SessionID: ids.New(), Role: identity.RoleCustomer})
	require.NoError(t, err)
	claims := jwt.MapClaims{
		"iss": "wallet", "aud": "wallet-api", "sub": ids.New().String(), "sid": ids.New().String(),
		"role": "admin", "iat": tokenStart.Unix(), "exp": tokenStart.Add(time.Hour).Unix(),
	}
	sign := func(method jwt.SigningMethod, key any, kid string, change func(jwt.MapClaims)) string {
		c := jwt.MapClaims{}
		maps.Copy(c, claims)
		change(c)
		token := jwt.NewWithClaims(method, c)
		token.Header["kid"] = kid
		s, err := token.SignedString(key)
		require.NoError(t, err)
		return s
	}
	keep := func(jwt.MapClaims) {}
	parts := strings.Split(valid.Value, ".")

	tests := []struct {
		name  string
		token string
	}{
		{name: "tampered payload", token: parts[0] + "." + strings.Repeat("e", len(parts[1])) + "." + parts[2]},
		{name: "alg none", token: sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "k1", keep)},
		{name: "HMAC with public", token: sign(jwt.SigningMethodHS256, []byte(key.Public().(ed25519.PublicKey)), "k1", keep)},
		{name: "other key", token: sign(jwt.SigningMethodEdDSA, signingKey(t), "k1", keep)},
		{name: "unknown kid", token: sign(jwt.SigningMethodEdDSA, key, "k9", keep)},
		{name: "wrong issuer", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { c["iss"] = "other" })},
		{name: "wrong audience", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { c["aud"] = "other" })},
		{name: "no expiry", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { delete(c, "exp") })},
		{name: "issued in future", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { c["iat"] = tokenStart.Add(time.Hour).Unix() })},
		{name: "unknown role", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { c["role"] = "root" })},
		{name: "subject not UUID", token: sign(jwt.SigningMethodEdDSA, key, "k1", func(c jwt.MapClaims) { c["sub"] = "1" })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := tokens.Verify(tt.token)

			require.ErrorIs(t, err, identity.ErrInvalidToken)
		})
	}
}

func TestNewAccessTokens_RequiresTheActiveKey(t *testing.T) {
	t.Parallel()
	_, err := identity.NewAccessTokens(tokenConfig(map[string]ed25519.PrivateKey{"k1": signingKey(t)}, "k2"), testkit.NewClock(tokenStart))
	require.ErrorContains(t, err, `active signing key "k2"`)
}

func TestParseSigningKey(t *testing.T) {
	t.Parallel()
	key, err := identity.ParseSigningKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	require.NoError(t, err)
	require.Len(t, key, ed25519.PrivateKeySize)
	_, err = identity.ParseSigningKey("c2hvcnQ=")
	require.ErrorContains(t, err, "32 bytes")
}
