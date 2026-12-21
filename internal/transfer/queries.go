package transfer

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

const MaxPageSize = 100

// Get shows a transfer to its sender, and to its recipient once it completed; anyone else gets ErrTransferNotFound.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Transfer, error) {
	wallet, err := s.deps.Identity.WalletOf(ctx, userID)
	if err != nil {
		return Transfer{}, err
	}
	t, err := s.repo.get(ctx, id)
	if err != nil {
		return Transfer{}, err
	}
	if t.SenderWalletID != wallet.ID && (t.RecipientWalletID != wallet.ID || t.Status != Completed) {
		return Transfer{}, ErrTransferNotFound
	}
	return t, nil
}

// List pages the user's transfers newest first, with whether older ones remain.
func (s *Service) List(ctx context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]Transfer, bool, error) {
	if limit < 1 || limit > MaxPageSize {
		return nil, false, fmt.Errorf("page size must be 1 to %d", MaxPageSize)
	}
	wallet, err := s.deps.Identity.WalletOf(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	transfers, err := s.repo.list(ctx, wallet.ID, before, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(transfers) > limit {
		return transfers[:limit], true, nil
	}
	return transfers, false, nil
}
