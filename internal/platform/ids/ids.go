// Package ids creates identifiers.
package ids

import (
	"crypto/rand"

	"github.com/google/uuid"
)

// referenceLength keeps 50 random bits, short enough to type.
const referenceLength = 10

// New returns a UUIDv7, which sorts by time and keeps index inserts local.
func New() uuid.UUID {
	return uuid.Must(uuid.NewV7())
}

// Reference is prefix-XXXXXXXXXX in base32 (A-Z, 2-7), for codes people read or type.
func Reference(prefix string) string {
	return prefix + "-" + rand.Text()[:referenceLength]
}
