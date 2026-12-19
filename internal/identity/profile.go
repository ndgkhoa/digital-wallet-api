package identity

import (
	"time"

	"github.com/google/uuid"
)

type UserStatus string

const (
	UserActive UserStatus = "active"
	UserClosed UserStatus = "closed"
)

// Profile is what a user sees about themselves.
type Profile struct {
	UserID      uuid.UUID
	PhoneNumber PhoneNumber
	FullName    string
	Role        Role
	Status      UserStatus
	WalletID    uuid.UUID
	CreatedAt   time.Time
}
