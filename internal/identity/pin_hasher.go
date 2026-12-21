package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/google/uuid"
)

const pinKeySize = 32

var ErrMalformedPINHash = errors.New("malformed PIN hash")

// PINParams is light because a PIN is checked on every transfer; the pepper does the heavy lifting.
var PINParams = Argon2Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

// PINHasher peppers the PIN with an HMAC key kept outside the database, then hashes it with argon2id.
type PINHasher struct {
	keys     map[string][]byte
	activeID string
	kdf      *PasswordHasher
}

func NewPINHasher(keys map[string][]byte, activeID string, params Argon2Params) (*PINHasher, error) {
	if _, ok := keys[activeID]; !ok {
		return nil, fmt.Errorf("PIN keys must contain the active key %q", activeID)
	}
	for id, key := range keys {
		if len(key) != pinKeySize || strings.Contains(id, "$") {
			return nil, fmt.Errorf("PIN key %q must be %d bytes with no $ in its ID", id, pinKeySize)
		}
	}
	kdf, err := NewPasswordHasher(params, runtime.GOMAXPROCS(0))
	if err != nil {
		return nil, err
	}
	return &PINHasher{keys: keys, activeID: activeID, kdf: kdf}, nil
}

func ParsePINKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != pinKeySize {
		return nil, fmt.Errorf("PIN key must be %d bytes of base64", pinKeySize)
	}
	return key, nil
}

// Hash stores the key ID before the argon2id hash, so rotated keys still verify.
func (h *PINHasher) Hash(ctx context.Context, userID uuid.UUID, pin string) (string, error) {
	hash, err := h.kdf.Hash(ctx, h.pepper(h.keys[h.activeID], userID, pin))
	if err != nil {
		return "", err
	}
	return h.activeID + hash, nil
}

func (h *PINHasher) Verify(ctx context.Context, userID uuid.UUID, pin, stored string) (bool, error) {
	keyID, hash, ok := strings.Cut(stored, "$")
	if !ok {
		return false, ErrMalformedPINHash
	}
	key, ok := h.keys[keyID]
	if !ok {
		return false, fmt.Errorf("%w: unknown key %q", ErrMalformedPINHash, keyID)
	}
	matched, err := h.kdf.Verify(ctx, h.pepper(key, userID, pin), "$"+hash)
	if errors.Is(err, ErrMalformedPasswordHash) {
		return false, ErrMalformedPINHash
	}
	return matched, err
}

// pepper binds the PIN to the user, so equal PINs give different inputs.
func (h *PINHasher) pepper(key []byte, userID uuid.UUID, pin string) string {
	m := hmac.New(sha256.New, key)
	m.Write(userID[:])
	m.Write([]byte(pin))
	return base64.RawStdEncoding.EncodeToString(m.Sum(nil))
}
