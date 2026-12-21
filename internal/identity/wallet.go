package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

var ErrWalletNotFound = errors.New("wallet not found")

type WalletStatus string

const (
	WalletActive WalletStatus = "active"
	WalletFrozen WalletStatus = "frozen"
	WalletClosed WalletStatus = "closed"
)

// Wallet ties a user to the ledger account that holds their money.
type Wallet struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	AccountID uuid.UUID
	Currency  money.Currency
	Status    WalletStatus
}

// WalletRef finds a wallet by its owner's phone number or by its ID; exactly one is set.
type WalletRef struct {
	PhoneNumber string
	ID          uuid.UUID
}

func (s *Service) WalletOf(ctx context.Context, userID uuid.UUID) (Wallet, error) {
	return s.repo.WalletByUser(ctx, userID)
}

// FindWallet treats a closed wallet as missing, so closing an account hides it from senders.
func (s *Service) FindWallet(ctx context.Context, ref WalletRef) (Wallet, error) {
	var (
		wallet Wallet
		err    error
	)
	switch {
	case (ref.PhoneNumber == "") == (ref.ID == uuid.Nil):
		return Wallet{}, errors.New("find a wallet by phone number or by ID, not both")
	case ref.ID != uuid.Nil:
		wallet, err = s.repo.WalletByID(ctx, ref.ID)
	default:
		phone, parseErr := ParsePhoneNumber(ref.PhoneNumber)
		if parseErr != nil {
			return Wallet{}, parseErr
		}
		wallet, err = s.repo.WalletByPhone(ctx, phone)
	}
	if err != nil {
		return Wallet{}, err
	}
	if wallet.Status == WalletClosed {
		return Wallet{}, ErrWalletNotFound
	}
	return wallet, nil
}

// WalletStatuses reads in the caller's transaction, after it locked the ledger accounts, so a closure that committed first is seen.
func (s *Service) WalletStatuses(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) (map[uuid.UUID]WalletStatus, error) {
	return s.repo.WithTx(tx).WalletStatuses(ctx, ids)
}
