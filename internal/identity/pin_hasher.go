package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	pinKeySize      = 32
	pinHashSchemeID = "hmac-sha256"
)

var ErrMalformedPINHash = errors.New("malformed PIN hash")

// PINHasher keys the PIN hash with a secret held outside the database: six digits are too few for a slow hash to protect.
type PINHasher struct {
	keys     map[string][]byte
	activeID string
}

func NewPINHasher(keys map[string][]byte, activeID string) (*PINHasher, error) {
	if _, ok := keys[activeID]; !ok {
		return nil, fmt.Errorf("PIN keys must contain the active key %q", activeID)
	}
	for id, key := range keys {
		if len(key) != pinKeySize || strings.ContainsAny(id, "$") {
			return nil, fmt.Errorf("PIN key %q must be %d bytes with no $ in its ID", id, pinKeySize)
		}
	}
	return &PINHasher{keys: keys, activeID: activeID}, nil
}

func ParsePINKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != pinKeySize {
		return nil, fmt.Errorf("PIN key must be %d bytes of base64", pinKeySize)
	}
	return key, nil
}

// Hash binds the PIN to the user, so two users with the same PIN store different hashes.
func (h *PINHasher) Hash(userID uuid.UUID, pin string) string {
	return pinHashSchemeID + "$" + h.activeID + "$" + base64.RawStdEncoding.EncodeToString(h.mac(h.keys[h.activeID], userID, pin))
}

func (h *PINHasher) Verify(userID uuid.UUID, pin, stored string) (bool, error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != pinHashSchemeID {
		return false, ErrMalformedPINHash
	}
	key, ok := h.keys[parts[1]]
	if !ok {
		return false, fmt.Errorf("%w: unknown key %q", ErrMalformedPINHash, parts[1])
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false, ErrMalformedPINHash
	}
	return hmac.Equal(h.mac(key, userID, pin), want), nil
}

func (h *PINHasher) mac(key []byte, userID uuid.UUID, pin string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(userID[:])
	m.Write([]byte(pin))
	return m.Sum(nil)
}
