package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var ErrMerchantNotFound = errors.New("no active merchant has this client identity")

// Merchant takes payments over gRPC; its wallet is the ledger account captures pay into.
type Merchant struct {
	UserID uuid.UUID
	Wallet Wallet
}

// RegisterMerchant creates a merchant user and binds the client certificate identity it calls with.
func (s *Service) RegisterMerchant(ctx context.Context, cmd RegisterCommand, clientIdentity string) (Profile, error) {
	if clientIdentity == "" || len(clientIdentity) > 255 {
		return Profile{}, fmt.Errorf("%w: client identity must be 1 to 255 characters", ErrInvalidRegistration)
	}
	profile, err := s.CreateUser(ctx, cmd, RoleMerchant)
	if err != nil {
		return Profile{}, err
	}
	return profile, s.BindMerchant(ctx, profile.UserID, clientIdentity)
}

// BindMerchant names the client certificate a merchant user calls with; binding again changes nothing.
func (s *Service) BindMerchant(ctx context.Context, userID uuid.UUID, clientIdentity string) error {
	if clientIdentity == "" || len(clientIdentity) > 255 {
		return fmt.Errorf("%w: client identity must be 1 to 255 characters", ErrInvalidRegistration)
	}
	return s.repo.InsertMerchant(ctx, userID, clientIdentity, s.deps.Clock.Now())
}

// Merchant finds the merchant a verified client certificate names; a closed one is not found.
func (w *Wallets) Merchant(ctx context.Context, clientIdentity string) (Merchant, error) {
	wallet, err := w.repo.MerchantWallet(ctx, clientIdentity)
	if err != nil {
		return Merchant{}, err
	}
	return Merchant{UserID: wallet.UserID, Wallet: wallet}, nil
}
