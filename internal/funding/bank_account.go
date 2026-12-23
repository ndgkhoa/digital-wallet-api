package funding

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/sealing"
)

const accountKeySize = sealing.KeySize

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
	keys   *sealing.Keyring
	lookup []byte
}

// ParseAccountKey decodes a base64 key of 32 bytes.
func ParseAccountKey(encoded string) ([]byte, error) {
	return sealing.ParseKey(encoded)
}

// NewAccountCipher keeps old keys for old rows; the lookup key never rotates.
func NewAccountCipher(keys map[string][]byte, activeID string, lookupKey []byte) (*AccountCipher, error) {
	if len(lookupKey) != accountKeySize {
		return nil, errors.New("account cipher needs the active key among its keys and a 32-byte lookup key")
	}
	keyring, err := sealing.NewKeyring(keys, activeID)
	if err != nil {
		return nil, fmt.Errorf("account cipher: %w", err)
	}
	return &AccountCipher{keys: keyring, lookup: lookupKey}, nil
}

// seal binds the ciphertext to owner, so a copy in another row fails to open.
func (c *AccountCipher) seal(number, owner string) (sealedAccount, error) {
	if !accountNumberPattern.MatchString(number) {
		return sealedAccount{}, ErrBankAccountInvalid
	}
	sealed, err := c.keys.Seal([]byte(number), owner)
	if err != nil {
		return sealedAccount{}, err
	}
	return sealedAccount{
		keyID:      sealed.KeyID,
		ciphertext: sealed.Ciphertext,
		last4:      number[len(number)-4:],
		lookup:     c.lookupOf(number),
	}, nil
}

func (c *AccountCipher) open(s sealedAccount, owner string) (string, error) {
	plain, err := c.keys.Open(sealing.Sealed{KeyID: s.keyID, Ciphertext: s.ciphertext}, owner)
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
