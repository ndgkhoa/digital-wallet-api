package hold

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// Payers finds a customer's own wallet and checks the PIN they approve payments with; it also names the
// merchant who asks.
type Payers interface {
	WalletOf(ctx context.Context, userID uuid.UUID) (identity.Wallet, error)
	VerifyPIN(ctx context.Context, userID uuid.UUID, pin string) error
	FullName(ctx context.Context, userID uuid.UUID) (string, error)
}

// Approvals is the customer's side of a payment: seeing what a merchant asks for and agreeing to it.
type Approvals struct {
	holds  *Service
	payers Payers
}

func NewApprovals(holds *Service, payers Payers) (*Approvals, error) {
	if holds == nil || payers == nil {
		return nil, errors.New("approvals need the hold service and payers")
	}
	return &Approvals{holds: holds, payers: payers}, nil
}

// Get shows a customer a pending payment, so they can decide, or one they approved; any other is not found.
func (a *Approvals) Get(ctx context.Context, userID, id uuid.UUID) (Hold, error) {
	wallet, err := a.payers.WalletOf(ctx, userID)
	if err != nil {
		return Hold{}, err
	}
	h, err := a.holds.repo.get(ctx, id)
	if err != nil {
		return Hold{}, err
	}
	if !h.visibleTo(wallet.ID) {
		return Hold{}, ErrHoldNotFound
	}
	return a.withMerchantName(ctx, h)
}

// Approve checks the PIN, then holds the payment in the customer's wallet after the checks of a transfer.
func (a *Approvals) Approve(ctx context.Context, cmd ApproveCommand) (Result, error) {
	if err := idempotency.ValidKey(cmd.IdempotencyKey); err != nil {
		return Result{}, err
	}
	if err := a.payers.VerifyPIN(ctx, cmd.UserID, cmd.PIN); err != nil {
		return Result{}, err
	}
	result, err := a.holds.keyed(ctx, cmd.UserID, cmd.IdempotencyKey, "payment_approve", cmd.fingerprint(), func(lease idempotency.Lease) (Hold, error) {
		return a.approve(ctx, lease, cmd)
	})
	if err != nil {
		return Result{}, err
	}
	result.Hold, err = a.withMerchantName(ctx, result.Hold)
	return result, err
}

func (a *Approvals) approve(ctx context.Context, lease idempotency.Lease, cmd ApproveCommand) (Hold, error) {
	s := a.holds
	wallet, err := a.payers.WalletOf(ctx, cmd.UserID)
	if err != nil {
		return Hold{}, err
	}
	loaded, err := s.repo.get(ctx, cmd.PaymentID)
	if err != nil {
		return Hold{}, err
	}
	if !loaded.visibleTo(wallet.ID) {
		return Hold{}, ErrHoldNotFound
	}
	if err := s.cfg.Limits.CheckAmount(loaded.amount.Minor()); err != nil {
		return Hold{}, err
	}
	held, err := s.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.Holds, wallet.AccountID), loaded.amount.Currency())
	if err != nil {
		return Hold{}, err
	}
	h, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (Hold, error) {
		return a.approveLocked(ctx, tx, lease, loaded.id, wallet, held)
	})
	if err != nil {
		return Hold{}, fmt.Errorf("approve payment: %w", err)
	}
	return h, nil
}

// approveLocked locks the payment before the accounts, in the order captures take them.
func (a *Approvals) approveLocked(ctx context.Context, tx pgx.Tx, lease idempotency.Lease, id uuid.UUID, wallet identity.Wallet, held uuid.UUID) (Hold, error) {
	s := a.holds
	repo := s.repo.WithTx(tx)
	h, err := repo.lock(ctx, id)
	if err != nil {
		return Hold{}, err
	}
	// Another customer may have paid since the read; they must not learn it was paid.
	if !h.visibleTo(wallet.ID) {
		return Hold{}, ErrHoldNotFound
	}
	if _, err := s.deps.Ledger.LockAccounts(ctx, tx, wallet.AccountID, held); err != nil {
		return Hold{}, err
	}
	if err := s.checkWallet(ctx, tx, wallet.ID); err != nil {
		return Hold{}, err
	}
	now := s.deps.Clock.Now()
	if err := h.approve(wallet, now); err != nil {
		return Hold{}, err
	}
	if err := s.cfg.Limits.Check(ctx, tx, wallet.ID, h.amount.Minor(), now); err != nil {
		return Hold{}, err
	}
	m, err := h.operate(opAuthorize, 0, held, now)
	if err != nil {
		return Hold{}, err
	}
	if err := s.post(ctx, tx, h, opAuthorize, m, h.reference, now); err != nil {
		return Hold{}, err
	}
	if err := repo.update(ctx, h); err != nil {
		return Hold{}, err
	}
	if err := s.publish(ctx, tx, h, opAuthorize, m.amount, now); err != nil {
		return Hold{}, err
	}
	return h, s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: h.id})
}

// withMerchantName adds the merchant's name for the customer deciding on the payment.
func (a *Approvals) withMerchantName(ctx context.Context, h Hold) (Hold, error) {
	name, err := a.payers.FullName(ctx, h.merchantID)
	if err != nil {
		return Hold{}, fmt.Errorf("read merchant name: %w", err)
	}
	h.merchantName = name
	return h, nil
}
