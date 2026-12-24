package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const (
	RoleCustomer Role = "customer"
	RoleMerchant Role = "merchant"
	RoleSupport  Role = "support"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

// Actor is the authenticated caller every use case checks ownership against.
type Actor struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Role      Role
}

type actorKey struct{}

type Role string

func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}

func (r Role) Valid() bool {
	switch r {
	case RoleCustomer, RoleMerchant, RoleSupport, RoleOperator, RoleAdmin:
		return true
	}
	return false
}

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
	return s.repo.activeRole(ctx, userID)
}
