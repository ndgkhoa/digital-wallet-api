package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// Staff answers who may work on what, for services that run without the rest of identity, as workers do.
type Staff struct {
	repo *repository
}

func NewStaff(db *postgres.DB) (*Staff, error) {
	if db == nil {
		return nil, errors.New("staff needs a database")
	}
	return &Staff{repo: newRepository(db.Pool())}, nil
}

// ActiveRole is the role of an active user; a closed or unknown one is ErrUserNotFound.
func (s *Staff) ActiveRole(ctx context.Context, userID uuid.UUID) (Role, error) {
	return s.repo.ActiveRole(ctx, userID)
}
