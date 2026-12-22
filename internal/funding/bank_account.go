package funding

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
)

const accountKeySize = 32

var (
	ErrBankAccountInvalid = errors.New("bank account number must be 6 to 19 digits")
	accountNumberPattern  = regexp.MustCompile(`^[0-9]{6,19}$`)
)

// sealedAccount is an account number as stored, never in clear.
type sealedAccount struct {
	keyID      string
	ciphertext []byte
	last4      string
	lookup     []byte
}

// AccountCipher encrypts account numbers with AES-256-GCM under named keys.
type AccountCipher struct {
	keys     map[string]cipher.AEAD
	activeID string
	lookup   []byte
}

// ParseAccountKey decodes a base64 key of 32 bytes.
func ParseAccountKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != accountKeySize {
		return nil, fmt.Errorf("must be %d bytes in base64", accountKeySize)
	}
	return key, nil
}

// NewAccountCipher keeps old keys for old rows; the lookup key never rotates.
func NewAccountCipher(keys map[string][]byte, activeID string, lookupKey []byte) (*AccountCipher, error) {
	if _, ok := keys[activeID]; !ok || len(lookupKey) != accountKeySize {
		return nil, errors.New("account cipher needs the active key among its keys and a 32-byte lookup key")
	}
	aeads := make(map[string]cipher.AEAD, len(keys))
	for id, key := range keys {
		if len(key) != accountKeySize {
			return nil, fmt.Errorf("account key %q must be %d bytes", id, accountKeySize)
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
	return &AccountCipher{keys: aeads, activeID: activeID, lookup: lookupKey}, nil
}

// seal binds the ciphertext to owner, so a copy in another row fails to open.
func (c *AccountCipher) seal(number, owner string) (sealedAccount, error) {
	if !accountNumberPattern.MatchString(number) {
		return sealedAccount{}, ErrBankAccountInvalid
	}
	aead := c.keys[c.activeID]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return sealedAccount{}, err
	}
	return sealedAccount{
		keyID:      c.activeID,
		ciphertext: aead.Seal(nonce, nonce, []byte(number), []byte(owner)),
		last4:      number[len(number)-4:],
		lookup:     c.lookupOf(number),
	}, nil
}

func (c *AccountCipher) open(s sealedAccount, owner string) (string, error) {
	aead, ok := c.keys[s.keyID]
	if !ok {
		return "", fmt.Errorf("bank account sealed with unknown key %q", s.keyID)
	}
	if len(s.ciphertext) < aead.NonceSize() {
		return "", errors.New("bank account ciphertext is too short")
	}
	nonce, body := s.ciphertext[:aead.NonceSize()], s.ciphertext[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, []byte(owner))
	if err != nil {
		return "", fmt.Errorf("open bank account: %w", err)
	}
	return string(plain), nil
}

// lookupOf is a keyed hash: equal accounts match without the number in clear.
func (c *AccountCipher) lookupOf(number string) []byte {
	mac := hmac.New(sha256.New, c.lookup)
	mac.Write([]byte(number))
	return mac.Sum(nil)
}
