package identity

import (
	"context"

	"github.com/google/uuid"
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
