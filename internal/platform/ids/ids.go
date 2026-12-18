// Package ids creates identifiers.
package ids

import "github.com/google/uuid"

// New returns a UUIDv7, which sorts by time and keeps index inserts local.
func New() uuid.UUID {
	return uuid.Must(uuid.NewV7())
}
