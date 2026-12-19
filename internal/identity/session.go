package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/google/uuid"
)

const refreshTokenBytes = 32

// Session is the pair of tokens a login or a refresh returns.
type Session struct {
	ID           uuid.UUID
	AccessToken  AccessToken
	RefreshToken string
	ExpiresAt    time.Time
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
