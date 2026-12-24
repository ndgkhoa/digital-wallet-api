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
)

const maxReasonLength = 500

// FreezeCommand names the wallet and why its status changes; the reason goes to the audit record.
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

// Freeze stops money leaving or reaching the wallet, as for fraud, a dispute or an authority's request.
func (s *Service) Freeze(ctx context.Context, actor Actor, cmd FreezeCommand) (WalletState, error) {
	return s.changeStatus(ctx, actor, cmd, WalletActive, WalletFrozen, "wallet.frozen")
}

// Unfreeze lets the wallet move money again.
func (s *Service) Unfreeze(ctx context.Context, actor Actor, cmd FreezeCommand) (WalletState, error) {
	return s.changeStatus(ctx, actor, cmd, WalletFrozen, WalletActive, "wallet.unfrozen")
}

// changeStatus locks the wallet row, then its ledger account, as closing does, so the two cannot deadlock, and a
// transfer that read the status after its ledger lock either finished before or sees the new one.
func (s *Service) changeStatus(ctx context.Context, actor Actor, cmd FreezeCommand, from, to WalletStatus, action audit.Action) (WalletState, error) {
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxReasonLength {
		return WalletState{}, ErrInvalidReason
	}
	var state WalletState
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		wallet, err := repo.lockWalletByID(ctx, cmd.WalletID)
		if err != nil {
			return err
		}
		if wallet.Status != from {
			return fmt.Errorf("%w: the wallet is %s", ErrWalletStatus, wallet.Status)
		}
		if _, err := s.deps.Ledger.LockAccounts(ctx, tx, wallet.AccountID); err != nil {
			return err
		}
		updatedAt, err := repo.setWalletStatus(ctx, wallet.ID, to, s.deps.Clock.Now())
		if err != nil {
			return err
		}
		state = WalletState{WalletID: wallet.ID, Status: to, UpdatedAt: updatedAt}
		return s.deps.Audit.Write(ctx, tx, audit.Record{
			ActorID: actor.UserID, Action: action, SubjectID: wallet.ID, Details: map[string]string{"reason": reason},
		})
	})
	if err != nil {
		return WalletState{}, fmt.Errorf("%s wallet: %w", action, err)
	}
	return state, nil
}
