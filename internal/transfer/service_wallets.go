package transfer

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

// checkStatuses treats a closed sender as a stale token, not a rejection stored with the key.
func checkStatuses(statuses map[uuid.UUID]identity.WalletStatus, sender, recipient uuid.UUID) error {
	for _, w := range []struct {
		id      uuid.UUID
		missing error
	}{{sender, identity.ErrUserNotFound}, {recipient, identity.ErrWalletNotFound}} {
		switch statuses[w.id] {
		case identity.WalletActive:
		case identity.WalletFrozen:
			return ErrWalletFrozen
		default:
			return w.missing
		}
	}
	return nil
}

// wallets reports a missing sender wallet as a stale token, and a missing recipient as a rejection.
func (s *Service) wallets(ctx context.Context, cmd SendCommand) (sender, recipient identity.Wallet, err error) {
	sender, err = s.deps.Identity.WalletOf(ctx, cmd.SenderID)
	if errors.Is(err, identity.ErrWalletNotFound) {
		return sender, recipient, identity.ErrUserNotFound
	}
	if err != nil {
		return sender, recipient, err
	}
	if recipient, err = s.deps.Identity.FindWallet(ctx, cmd.Recipient); err != nil {
		return sender, recipient, err
	}
	if sender.ID == recipient.ID {
		return sender, recipient, ErrSameWallet
	}
	return sender, recipient, nil
}
