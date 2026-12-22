// Package sealing encrypts small secrets at rest with AES-256-GCM under named, rotatable keys.
package sealing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// KeySize is the length of every key, for AES-256.
const KeySize = 32

var ErrUnknownKey = errors.New("sealed with unknown key")

// Keyring seals with its active key and opens with any key it holds, so old rows stay readable after a rotation.
type Keyring struct {
	keys     map[string]cipher.AEAD
	activeID string
}

// Sealed is a ciphertext and the name of the key that made it.
type Sealed struct {
	KeyID      string
	Ciphertext []byte
}

// ParseKey decodes a base64 key of KeySize bytes.
func ParseKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != KeySize {
		return nil, fmt.Errorf("must be %d bytes in base64", KeySize)
	}
	return key, nil
}

func NewKeyring(keys map[string][]byte, activeID string) (*Keyring, error) {
	if _, ok := keys[activeID]; !ok {
		return nil, errors.New("keyring needs the active key among its keys")
	}
	aeads := make(map[string]cipher.AEAD, len(keys))
	for id, key := range keys {
		if len(key) != KeySize {
			return nil, fmt.Errorf("key %q must be %d bytes", id, KeySize)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		aeads[id] = aead
	}
	return &Keyring{keys: aeads, activeID: activeID}, nil
}

// Seal binds the ciphertext to owner, so a copy moved to another row fails to open.
func (k *Keyring) Seal(plaintext []byte, owner string) (Sealed, error) {
	aead := k.keys[k.activeID]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, err
	}
	return Sealed{KeyID: k.activeID, Ciphertext: aead.Seal(nonce, nonce, plaintext, []byte(owner))}, nil
}

func (k *Keyring) Open(s Sealed, owner string) ([]byte, error) {
	aead, ok := k.keys[s.KeyID]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrUnknownKey, s.KeyID)
	}
	if len(s.Ciphertext) < aead.NonceSize() {
		return nil, errors.New("ciphertext is too short")
	}
	nonce, body := s.Ciphertext[:aead.NonceSize()], s.Ciphertext[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, []byte(owner))
	if err != nil {
		return nil, fmt.Errorf("open sealed value: %w", err)
	}
	return plain, nil
}
