package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
)

var ErrBalanceNotZero = errors.New("wallet balance must be zero to close the account")

// Export is every piece of personal data held about a user, for the right of access.
type Export struct {
	Profile              Profile
	PrivacyPolicyVersion string
	ConsentedAt          time.Time
	Wallet               ExportedWallet
	Sessions             []ExportedSession
}

type ExportedWallet struct {
	ID        uuid.UUID
	Currency  string
	Status    string
	CreatedAt time.Time
}

type ExportedSession struct {
	ID           uuid.UUID
	CreatedAt    time.Time
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	RevokeReason string
}

type CloseCommand struct {
	Password string
}

func (s *Service) Export(ctx context.Context, actor Actor) (Export, error) {
	var export Export
	err := s.deps.DB.InSnapshot(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		var err error
		if export.Profile, err = repo.profile(ctx, actor.UserID); err != nil {
			return err
		}
		if export.PrivacyPolicyVersion, export.ConsentedAt, err = repo.consent(ctx, actor.UserID); err != nil {
			return err
		}
		if export.Wallet, err = repo.wallet(ctx, actor.UserID); err != nil {
			return err
		}
		export.Sessions, err = repo.sessions(ctx, actor.UserID)
		return err
	})
	if err != nil {
		return Export{}, fmt.Errorf("export user data: %w", err)
	}
	return export, nil
}

// Close pseudonymises the user and ends sessions; the ledger keeps only IDs.
func (s *Service) Close(ctx context.Context, actor Actor, cmd CloseCommand) error {
	hash, err := s.repo.passwordHash(ctx, actor.UserID)
	if err != nil {
		return err
	}
	ok, err := s.deps.Hasher.Verify(ctx, cmd.Password, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPasswordIncorrect
	}
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error { return s.closeLocked(ctx, tx, actor) })
	if err != nil {
		return fmt.Errorf("close account: %w", err)
	}
	return nil
}

// closeLocked closes a wallet whose account and receipt accounts are empty, and ends every session.
func (s *Service) closeLocked(ctx context.Context, tx pgx.Tx, actor Actor) error {
	repo := s.repo.WithTx(tx)
	walletID, accountID, status, err := repo.lockWallet(ctx, actor.UserID)
	if err != nil {
		return err
	}
	// A frozen wallet is under review; its owner cannot close it until an operator lifts the freeze.
	if status == WalletFrozen {
		return ErrWalletFrozen
	}
	receipts, err := repo.receiptAccounts(ctx, accountID)
	if err != nil {
		return err
	}
	accounts, err := s.deps.Ledger.LockAccounts(ctx, tx, append(receipts, accountID)...)
	if err != nil {
		return err
	}
	for _, account := range accounts {
		balance, err := account.Balance()
		if err != nil {
			return err
		}
		if !balance.IsZero() {
			return ErrBalanceNotZero
		}
	}
	if err := repo.closeUser(ctx, actor.UserID, walletID); err != nil {
		return err
	}
	if err := repo.revokeUserSessions(ctx, actor.UserID, s.deps.Clock.Now()); err != nil {
		return err
	}
	return s.deps.Audit.Write(ctx, tx, audit.Record{ActorID: actor.UserID, Action: "user.closed", SubjectID: actor.UserID})
}
