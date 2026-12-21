package transfer

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
)

// rejections are final answers: they are stored with the key, and a retry gets them again.
var rejections = []struct {
	err  error
	code string
}{
	{ledger.ErrInsufficientFunds, "insufficient_funds"},
	{ErrLimitExceeded, "limit_exceeded"},
	{ErrSameWallet, "same_wallet"},
	{ErrWalletFrozen, "wallet_frozen"},
	{identity.ErrWalletNotFound, "recipient_not_found"},
}

func rejectionCode(err error) (string, bool) {
	for _, r := range rejections {
		if errors.Is(err, r.err) {
			return r.code, true
		}
	}
	return "", false
}

func rejectionError(code string) error {
	for _, r := range rejections {
		if r.code == code {
			return r.err
		}
	}
	return fmt.Errorf("stored rejection %q is unknown", code)
}

// reject records the attempt and its code under the key, so a retry gets the same answer.
func (s *Service) reject(ctx context.Context, lease idempotency.Lease, draft Transfer, code string) error {
	ctx = context.WithoutCancel(ctx)
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if draft.ID != uuid.Nil {
			rejected := draft
			rejected.Status, rejected.FailureCode, rejected.EntryID = Rejected, code, uuid.Nil
			if err := s.repo.WithTx(tx).insert(ctx, rejected); err != nil {
				return err
			}
		}
		return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ErrorCode: code})
	})
	if err != nil {
		return errors.Join(fmt.Errorf("record rejected transfer: %w", err), s.deps.Keys.Release(ctx, lease))
	}
	return nil
}

func (s *Service) replay(ctx context.Context, outcome idempotency.Outcome) (Result, error) {
	if outcome.ErrorCode != "" {
		return Result{}, rejectionError(outcome.ErrorCode)
	}
	t, err := s.repo.get(ctx, outcome.ResultID)
	if err != nil {
		return Result{}, err
	}
	return Result{Transfer: t, Replayed: true}, nil
}
