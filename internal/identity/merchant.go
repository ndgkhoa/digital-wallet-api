package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

var ErrMerchantNotFound = errors.New("no active merchant has this client identity")

// Merchant takes payments over gRPC; its wallet is the ledger account captures pay into.
type Merchant struct {
	UserID uuid.UUID
	Wallet Wallet
}

// ReceiptAccounts are the accounts a merchant's wallet is paid into, one per ledger shard, so that
// payments from many customers do not queue on one row; a customer's wallet has none.
type ReceiptAccounts []uuid.UUID

// For picks the account a payment with this key credits: a receipt account, or the wallet's own.
func (r ReceiptAccounts) For(walletAccount, key uuid.UUID) uuid.UUID {
	if len(r) == 0 {
		return walletAccount
	}
	return r[ledger.ShardOf(key)%len(r)]
}

// RegisterMerchant creates a merchant user and binds the client certificate identity it calls with.
func (s *Service) RegisterMerchant(ctx context.Context, cmd RegisterCommand, clientIdentity string) (Profile, error) {
	if err := validClientIdentity(clientIdentity); err != nil {
		return Profile{}, err
	}
	profile, err := s.CreateUser(ctx, cmd, RoleMerchant)
	if err != nil {
		return Profile{}, err
	}
	return profile, s.BindMerchant(ctx, profile.UserID, clientIdentity)
}

// BindMerchant names the client certificate a merchant user calls with; binding again changes nothing.
func (s *Service) BindMerchant(ctx context.Context, userID uuid.UUID, clientIdentity string) error {
	if err := validClientIdentity(clientIdentity); err != nil {
		return err
	}
	return s.repo.insertMerchant(ctx, userID, clientIdentity, s.deps.Clock.Now())
}

// Merchant finds the merchant a verified client certificate names; a closed one is not found.
func (w *Wallets) Merchant(ctx context.Context, clientIdentity string) (Merchant, error) {
	wallet, err := w.repo.merchantWallet(ctx, clientIdentity)
	if err != nil {
		return Merchant{}, err
	}
	return Merchant{UserID: wallet.UserID, Wallet: wallet}, nil
}

// ReceiptAccounts lists the receipt accounts of the wallet that owns accountID, in shard order.
func (s *Service) ReceiptAccounts(ctx context.Context, accountID uuid.UUID) (ReceiptAccounts, error) {
	return s.repo.receiptAccounts(ctx, accountID)
}

// ReceiptAccounts lists the receipt accounts of the wallet that owns accountID, in shard order.
func (w *Wallets) ReceiptAccounts(ctx context.Context, accountID uuid.UUID) (ReceiptAccounts, error) {
	return w.repo.receiptAccounts(ctx, accountID)
}

func (s *Service) openReceiptAccounts(ctx context.Context, tx pgx.Tx, walletID uuid.UUID, currency money.Currency) error {
	repo := s.repo.WithTx(tx)
	for shard := range ledger.Shards {
		account, err := s.deps.Ledger.OpenAccount(ctx, tx, ledger.OpenAccountCommand{Type: ledger.Liability, Currency: currency})
		if err != nil {
			return err
		}
		if err := repo.insertReceiptAccount(ctx, walletID, shard, account.ID(), currency); err != nil {
			return err
		}
	}
	return nil
}

// maxClientIdentity is the column's limit; a SPIFFE ID fits well within it.
const maxClientIdentity = 255

func validClientIdentity(id string) error {
	if id == "" || len(id) > maxClientIdentity {
		return fmt.Errorf("%w: client identity must be 1 to %d characters", ErrInvalidRegistration, maxClientIdentity)
	}
	return nil
}
