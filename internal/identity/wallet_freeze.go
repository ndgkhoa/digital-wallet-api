package identity

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const maxReasonLength = 500

// FreezeCommand names the wallet and the reason the audit record keeps.
type FreezeCommand struct {
	WalletID uuid.UUID
	Reason   string
}

// WalletState is a wallet's status after an operator changed it.
type WalletState struct {
	WalletID  uuid.UUID
	Status    WalletStatus
	UpdatedAt time.Time
}

// Freeze stops money leaving or reaching a wallet, as for fraud or a dispute.
func (s *Service) Freeze(ctx context.Context, actor Actor, cmd FreezeCommand) (WalletState, error) {
	return s.changeStatus(ctx, actor, cmd, WalletActive, WalletFrozen, "wallet.frozen")
}

// Unfreeze lets the wallet move money again.
func (s *Service) Unfreeze(ctx context.Context, actor Actor, cmd FreezeCommand) (WalletState, error) {
	return s.changeStatus(ctx, actor, cmd, WalletFrozen, WalletActive, "wallet.unfrozen")
}

// changeStatus locks the wallet before its account, as closing does: no deadlock.
func (s *Service) changeStatus(ctx context.Context, actor Actor, cmd FreezeCommand, from, to WalletStatus, action audit.Action) (WalletState, error) {
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxReasonLength {
		return WalletState{}, ErrInvalidReason
	}
	state, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (WalletState, error) {
		repo := s.repo.WithTx(tx)
		wallet, err := repo.lockWalletByID(ctx, cmd.WalletID)
		if err != nil {
			return WalletState{}, err
		}
		if wallet.Status != from {
			return WalletState{}, fmt.Errorf("%w: the wallet is %s", ErrWalletStatus, wallet.Status)
		}
		if _, err := s.deps.Ledger.LockAccounts(ctx, tx, wallet.AccountID); err != nil {
			return WalletState{}, err
		}
		updatedAt, err := repo.setWalletStatus(ctx, wallet.ID, to, s.deps.Clock.Now())
		if err != nil {
			return WalletState{}, err
		}
		return WalletState{WalletID: wallet.ID, Status: to, UpdatedAt: updatedAt}, s.deps.Audit.Write(ctx, tx, audit.Record{
			ActorID: actor.UserID, Action: action, SubjectID: wallet.ID, Details: map[string]string{detailReason: reason},
		})
	})
	if err != nil {
		return WalletState{}, fmt.Errorf("%s wallet: %w", action, err)
	}
	return state, nil
}
