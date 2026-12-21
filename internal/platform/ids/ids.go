// Package ids creates identifiers.
package ids

import (
	"crypto/rand"

	"github.com/google/uuid"
)

const referenceChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// New returns a UUIDv7, which sorts by time and keeps index inserts local.
func New() uuid.UUID {
	return uuid.Must(uuid.NewV7())
}

// Reference is prefix-XXXXXXXXXX in base32, for codes people read or type.
func Reference(prefix string) string {
	raw := make([]byte, 10)
	_, _ = rand.Read(raw)
	for i, b := range raw {
		raw[i] = referenceChars[b&31]
	}
	return prefix + "-" + string(raw)
}
