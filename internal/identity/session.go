package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

const refreshTokenBytes = 32

const (
	signingMethod = "EdDSA"
	clockLeeway   = 30 * time.Second
)

// Session is the pair of tokens a login or a refresh returns.
type Session struct {
	ID           uuid.UUID
	AccessToken  AccessToken
	RefreshToken string
	ExpiresAt    time.Time
}

type TokenConfig struct {
	Issuer   string
	Audience string
	TTL      time.Duration
	// Keys maps a key ID to its Ed25519 seed; every key verifies, only ActiveKeyID signs.
	Keys        map[string]ed25519.PrivateKey
	ActiveKeyID string
}

type AccessToken struct {
	Value     string
	ExpiresIn time.Duration
	ExpiresAt time.Time
}

type accessClaims struct {
	SessionID string `json:"sid"`
	Role      Role   `json:"role"`
	jwt.RegisteredClaims
}

// AccessTokens issues and checks short-lived EdDSA JWTs.
type AccessTokens struct {
	cfg    TokenConfig
	clock  clock.Clock
	parser *jwt.Parser
}

func NewAccessTokens(cfg TokenConfig, clk clock.Clock) (*AccessTokens, error) {
	if cfg.Issuer == "" || cfg.Audience == "" || cfg.TTL <= 0 {
		return nil, errors.New("access tokens need an issuer, an audience and a TTL")
	}
	if _, ok := cfg.Keys[cfg.ActiveKeyID]; !ok {
		return nil, fmt.Errorf("active signing key %q is not among the keys", cfg.ActiveKeyID)
	}
	if clk == nil {
		return nil, errors.New("access tokens need a clock")
	}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{signingMethod}),
		jwt.WithIssuer(cfg.Issuer),
		jwt.WithAudience(cfg.Audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(clockLeeway),
		jwt.WithTimeFunc(clk.Now),
	)
	return &AccessTokens{cfg: cfg, clock: clk, parser: parser}, nil
}

// ParseSigningKey reads a base64 Ed25519 seed, as `wallet keygen` prints it.
func ParseSigningKey(seed string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(seed)
	if err != nil || len(raw) != ed25519.SeedSize {
		return nil, fmt.Errorf("signing key must be %d bytes of base64", ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

func (t *AccessTokens) Issue(a Actor) (AccessToken, error) {
	now := t.clock.Now()
	expiresAt := now.Add(t.cfg.TTL)
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, accessClaims{
		SessionID: a.SessionID.String(),
		Role:      a.Role,
		ID:        ids.New().String(),
		Issuer:    t.cfg.Issuer,
		Subject:   a.UserID.String(),
		Audience:  jwt.ClaimStrings{t.cfg.Audience},
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
	})
	token.Header["kid"] = t.cfg.ActiveKeyID
	value, err := token.SignedString(t.cfg.Keys[t.cfg.ActiveKeyID])
	if err != nil {
		return AccessToken{}, fmt.Errorf("sign access token: %w", err)
	}
	return AccessToken{Value: value, ExpiresIn: t.cfg.TTL, ExpiresAt: expiresAt}, nil
}

func (t *AccessTokens) Verify(raw string) (Actor, error) {
	var claims accessClaims
	if _, err := t.parser.ParseWithClaims(raw, &claims, t.key); err != nil {
		return Actor{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	userID, userErr := uuid.Parse(claims.Subject)
	sessionID, sessionErr := uuid.Parse(claims.SessionID)
	if userErr != nil || sessionErr != nil || !claims.Role.Valid() {
		return Actor{}, fmt.Errorf("%w: unexpected claims", ErrInvalidToken)
	}
	return Actor{UserID: userID, SessionID: sessionID, Role: claims.Role}, nil
}

// newRefreshToken returns an opaque token and the SHA-256 digest stored in its place.
func newRefreshToken() (string, []byte) {
	raw := make([]byte, refreshTokenBytes)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, refreshTokenDigest(token)
}

// refreshTokenDigest needs no salt or slow hash: the token carries 256 random bits.
func refreshTokenDigest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (t *AccessTokens) key(token *jwt.Token) (any, error) {
	kid, _ := token.Header["kid"].(string)
	key, ok := t.cfg.Keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown key ID %q", kid)
	}
	return key.Public(), nil
}
