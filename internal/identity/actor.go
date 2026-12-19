package identity

import (
	"context"

	"github.com/google/uuid"
)

// Actor is the authenticated caller every use case checks ownership against.
type Actor struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Role      Role
}

type actorKey struct{}

func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}
