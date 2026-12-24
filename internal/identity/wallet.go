package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const (
	WalletActive WalletStatus = "active"
	WalletFrozen WalletStatus = "frozen"
	WalletClosed WalletStatus = "closed"
)

var ErrWalletNotFound = errors.New("wallet not found")

type WalletStatus string

// Wallet ties a user to the ledger account that holds their money.
type Wallet struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	AccountID uuid.UUID
	Currency  money.Currency
	Status    WalletStatus
}

// WalletRef holds exactly one of a phone number or a wallet ID.
type WalletRef struct {
	PhoneNumber string
	ID          uuid.UUID
}

func (s *Service) WalletOf(ctx context.Context, userID uuid.UUID) (Wallet, error) {
	return s.repo.walletByUser(ctx, userID)
}

// FindWallet treats a closed wallet as missing.
func (s *Service) FindWallet(ctx context.Context, ref WalletRef) (Wallet, error) {
	var (
		wallet Wallet
		err    error
	)
	switch {
	case (ref.PhoneNumber == "") == (ref.ID == uuid.Nil):
		return Wallet{}, errors.New("find a wallet by phone number or by ID, not both")
	case ref.ID != uuid.Nil:
		return openWallet(ctx, s.repo, ref.ID)
	default:
		phone, parseErr := ParsePhoneNumber(ref.PhoneNumber)
		if parseErr != nil {
			return Wallet{}, parseErr
		}
		wallet, err = s.repo.walletByPhone(ctx, phone)
	}
	if err != nil {
		return Wallet{}, err
	}
	if wallet.Status == WalletClosed {
		return Wallet{}, ErrWalletNotFound
	}
	return wallet, nil
}

// FullName is the name a sender sees to check they picked the right recipient.
func (s *Service) FullName(ctx context.Context, userID uuid.UUID) (string, error) {
	profile, err := s.repo.profile(ctx, userID)
	if err != nil {
		return "", err
	}
	return profile.FullName, nil
}

// WalletStatuses reads in the caller's transaction, after its ledger locks.
func (s *Service) WalletStatuses(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) (map[uuid.UUID]WalletStatus, error) {
	return s.repo.WithTx(tx).walletStatuses(ctx, ids)
}

// Wallets reads wallets without sign-in machinery, for the worker.
type Wallets struct {
	repo *repository
}

func NewWallets(db *postgres.DB) (*Wallets, error) {
	if db == nil {
		return nil, errors.New("wallets need a database")
	}
	return &Wallets{repo: newRepository(db.Pool())}, nil
}

// Find treats a closed wallet as missing.
func (w *Wallets) Find(ctx context.Context, id uuid.UUID) (Wallet, error) {
	return openWallet(ctx, w.repo, id)
}

// Statuses reads in the caller's transaction, after its ledger locks.
func (w *Wallets) Statuses(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) (map[uuid.UUID]WalletStatus, error) {
	return w.repo.WithTx(tx).walletStatuses(ctx, ids)
}

func openWallet(ctx context.Context, repo *repository, id uuid.UUID) (Wallet, error) {
	wallet, err := repo.walletByID(ctx, id)
	if err != nil {
		return Wallet{}, err
	}
	if wallet.Status == WalletClosed {
		return Wallet{}, ErrWalletNotFound
	}
	return wallet, nil
}
