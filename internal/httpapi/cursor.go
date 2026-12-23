package httpapi

import (
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
)

const defaultPageSize = 20

var errInvalidCursor = errors.New("cursor is not one this API returned")

// encodeCursor hides the last row's ID, so clients treat the cursor as opaque.
func encodeCursor(id uuid.UUID) *string {
	cursor := base64.RawURLEncoding.EncodeToString(id[:])
	return &cursor
}

func decodeCursor(cursor *string) (*uuid.UUID, error) {
	if cursor == nil {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(*cursor)
	if err != nil {
		return nil, errInvalidCursor
	}
	id, err := uuid.FromBytes(raw)
	if err != nil || id.Version() != 7 {
		return nil, errInvalidCursor
	}
	return &id, nil
}

func pageSize(limit *int32) int {
	if limit == nil {
		return defaultPageSize
	}
	return int(*limit)
}
