package hold

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// rejections are final: stored with the key and replayed on retry.
var rejections = []struct {
	err  error
	code string
}{
	{ledger.ErrInsufficientFunds, "insufficient_funds"},
	{limits.ErrExceeded, "limit_exceeded"},
	{ErrWalletFrozen, "wallet_frozen"},
	{identity.ErrWalletNotFound, "wallet_not_found"},
	{ErrHoldNotFound, "not_found"},
	{ErrInvalidState, "invalid_state"},
	{ErrCaptureExceedsHold, "capture_exceeds_hold"},
	{ErrRefundExceedsCapture, "refund_exceeds_capture"},
}

type Config struct {
	MaxAmount int64
	Limits    *limits.Checker
}

type Deps struct {
	DB      *postgres.DB
	Ledger  *ledger.Service
	Wallets *identity.Wallets
	Keys    *idempotency.Keys
	Events  Events
	Clock   clock.Clock
}

type Service struct {
	cfg  Config
	deps Deps
	repo *repository
}

// Result says whether the call was replayed from an earlier request with the same key.
type Result struct {
	Hold     Hold
	Replayed bool
}

func NewService(cfg Config, deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Wallets == nil || deps.Keys == nil || deps.Events == nil || deps.Clock == nil {
		return nil, errors.New("hold service needs a database, the ledger, wallets, idempotency keys, events and a clock")
	}
	if cfg.MaxAmount <= 0 || cfg.Limits == nil {
		return nil, errors.New("hold service needs a maximum amount and limits")
	}
	return &Service{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Create asks for a payment; no money moves until a customer approves it within ApprovalWindow.
func (s *Service) Create(ctx context.Context, cmd CreateCommand) (Result, error) {
	if err := cmd.validate(s.cfg.MaxAmount); err != nil {
		return Result{}, err
	}
	return s.keyed(ctx, cmd.Merchant.UserID, cmd.IdempotencyKey, "payment_create", cmd.fingerprint(), func(lease idempotency.Lease) (Hold, error) {
		return s.create(ctx, lease, cmd)
	})
}

// Capture moves part or all of what is still held to the merchant.
func (s *Service) Capture(ctx context.Context, cmd ChangeCommand) (Result, error) {
	if err := errors.Join(idempotency.ValidKey(cmd.IdempotencyKey), validAmount(cmd.Amount, s.cfg.MaxAmount)); err != nil {
		return Result{}, err
	}
	return s.keyed(ctx, cmd.Merchant.UserID, cmd.IdempotencyKey, "payment_capture", cmd.fingerprint(), func(lease idempotency.Lease) (Hold, error) {
		return s.change(ctx, lease, cmd, opCapture)
	})
}

// Release returns what is still held to the customer.
func (s *Service) Release(ctx context.Context, cmd ChangeCommand) (Result, error) {
	if err := idempotency.ValidKey(cmd.IdempotencyKey); err != nil {
		return Result{}, err
	}
	return s.keyed(ctx, cmd.Merchant.UserID, cmd.IdempotencyKey, "payment_release", cmd.fingerprint(), func(lease idempotency.Lease) (Hold, error) {
		return s.change(ctx, lease, cmd, opRelease)
	})
}

// Refund returns captured money from the merchant to the customer, never more than was captured.
func (s *Service) Refund(ctx context.Context, cmd ChangeCommand) (Result, error) {
	if err := errors.Join(idempotency.ValidKey(cmd.IdempotencyKey), validAmount(cmd.Amount, s.cfg.MaxAmount)); err != nil {
		return Result{}, err
	}
	return s.keyed(ctx, cmd.Merchant.UserID, cmd.IdempotencyKey, "payment_refund", cmd.fingerprint(), func(lease idempotency.Lease) (Hold, error) {
		return s.change(ctx, lease, cmd, opRefund)
	})
}

// Get shows a hold to the merchant that made it; any other gets not found.
func (s *Service) Get(ctx context.Context, merchant identity.Merchant, id uuid.UUID) (Hold, error) {
	h, err := s.repo.get(ctx, id)
	if err != nil {
		return Hold{}, err
	}
	if !h.ownedBy(merchant.UserID) {
		return Hold{}, ErrHoldNotFound
	}
	return h, nil
}

// ReleaseExpired ends up to limit payments past their deadline, unapproved or held, and reports how many.
func (s *Service) ReleaseExpired(ctx context.Context, limit int) (int, error) {
	now := s.deps.Clock.Now()
	due, err := s.repo.due(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	released := 0
	for _, id := range due {
		h, err := s.repo.get(ctx, id)
		if err != nil {
			return released, err
		}
		_, err = s.apply(ctx, h, opExpire, 0, nil)
		if errors.Is(err, ErrInvalidState) {
			continue
		}
		if err != nil {
			return released, fmt.Errorf("expire hold %s: %w", id, err)
		}
		released++
	}
	return released, nil
}

// keyed claims the key, replays a stored result, and stores a final rejection or frees the key otherwise.
func (s *Service) keyed(ctx context.Context, merchantID uuid.UUID, key, op string, fp [32]byte, run func(idempotency.Lease) (Hold, error)) (Result, error) {
	claim, err := s.deps.Keys.Claim(ctx, idempotency.Request{UserID: merchantID, Key: key, Operation: op, Fingerprint: fp})
	if err != nil {
		return Result{}, err
	}
	if claim.Replay != nil {
		return s.replay(ctx, *claim.Replay)
	}
	h, err := run(*claim.Lease)
	if err == nil {
		return Result{Hold: h}, nil
	}
	if code, ok := rejectionCode(err); ok {
		return Result{}, errors.Join(err, s.finish(ctx, *claim.Lease, idempotency.Outcome{ErrorCode: code}))
	}
	return Result{}, errors.Join(err, s.deps.Keys.Release(context.WithoutCancel(ctx), *claim.Lease))
}

func (s *Service) create(ctx context.Context, lease idempotency.Lease, cmd CreateCommand) (Hold, error) {
	now := s.deps.Clock.Now()
	h := Hold{
		id: ids.New(), reference: ids.Reference("PAY"), merchantID: cmd.Merchant.UserID, merchantAccountID: cmd.Merchant.Wallet.AccountID,
		amount: cmd.Amount, description: cmd.Description, status: Pending, holdFor: cmd.ttl(),
		expiresAt: now.Add(ApprovalWindow), createdAt: now, updatedAt: now,
	}
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.WithTx(tx).insert(ctx, h); err != nil {
			return err
		}
		return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: h.id})
	})
	if err != nil {
		return Hold{}, fmt.Errorf("create payment: %w", err)
	}
	return h, nil
}

// change loads the merchant's own hold and applies one operation to it under its row lock.
func (s *Service) change(ctx context.Context, lease idempotency.Lease, cmd ChangeCommand, op operation) (Hold, error) {
	h, err := s.Get(ctx, cmd.Merchant, cmd.HoldID)
	if err != nil {
		return Hold{}, err
	}
	return s.apply(ctx, h, op, cmd.Amount.Minor(), &lease)
}

// apply reads the system account before the transaction, so it never needs a second connection inside one.
func (s *Service) apply(ctx context.Context, loaded Hold, op operation, amount int64, lease *idempotency.Lease) (Hold, error) {
	held, err := s.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.Holds, loaded.accountID), loaded.amount.Currency())
	if err != nil {
		return Hold{}, err
	}
	var receipts identity.ReceiptAccounts
	if op == opCapture || op == opRefund {
		if receipts, err = s.deps.Wallets.ReceiptAccounts(ctx, loaded.merchantAccountID); err != nil {
			return Hold{}, err
		}
	}
	done, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (Hold, error) {
		return s.applyLocked(ctx, tx, holdChange{id: loaded.id, op: op, amount: amount, held: held, receipts: receipts, lease: lease})
	})
	if err != nil {
		return Hold{}, fmt.Errorf("%s payment: %w", op, err)
	}
	return done, nil
}

// holdChange is one operation on a hold and the accounts it may move money between.
type holdChange struct {
	id       uuid.UUID
	op       operation
	amount   int64
	held     uuid.UUID
	receipts identity.ReceiptAccounts
	lease    *idempotency.Lease
}

// applyLocked runs the change on the hold under its row lock and posts what moved.
// A capture pays into one of the merchant's receipt accounts; a refund first sweeps them all back.
func (s *Service) applyLocked(ctx context.Context, tx pgx.Tx, c holdChange) (Hold, error) {
	repo := s.repo.WithTx(tx)
	h, err := repo.lock(ctx, c.id)
	if err != nil {
		return Hold{}, err
	}
	now := s.deps.Clock.Now()
	m, err := h.operate(c.op, c.amount, c.held, now)
	if err != nil {
		return Hold{}, err
	}
	if c.op == opCapture {
		m.credit = c.receipts.For(m.credit, h.id)
	}
	if c.op == opRefund {
		m.sweep = c.receipts
	}
	if m.amount > 0 {
		if err := s.post(ctx, tx, h, c.op, m, "", now); err != nil {
			return Hold{}, err
		}
	}
	// Read after the posting has locked the payer's account, so a closure cannot slip in between.
	if c.op == opRefund {
		if err := s.refundable(ctx, tx, h.walletID); err != nil {
			return Hold{}, err
		}
	}
	if err := repo.update(ctx, h); err != nil {
		return Hold{}, err
	}
	if err := s.publish(ctx, tx, h, c.op, m.amount, now); err != nil {
		return Hold{}, err
	}
	if c.lease != nil {
		err = s.deps.Keys.Finish(ctx, tx, *c.lease, idempotency.Outcome{ResultID: h.id})
	}
	return h, err
}

// publish records the change for the merchant, in the transaction that made it.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, h Hold, op operation, amount int64, at time.Time) error {
	return s.deps.Events.PaymentChanged(ctx, tx, Event{ID: ids.New(), Type: eventOf[op], Payment: h, Amount: amount, At: at})
}

// post records what an operation moved as a journal entry and an operation row.
func (s *Service) post(ctx context.Context, tx pgx.Tx, h Hold, op operation, m movement, reference string, at time.Time) error {
	amt, err := m.money(h.amount.Currency())
	if err != nil {
		return err
	}
	opID := ids.New()
	if reference == "" {
		reference = opID.String()
	}
	entry, err := ledger.NewEntry(ids.New(), m.kind, reference, ledger.Debit(m.debit, amt), ledger.Credit(m.credit, amt))
	if err != nil {
		return err
	}
	posted, err := s.deps.Ledger.PostSwept(ctx, tx, entry, ledger.Sweep{Into: m.debit, From: m.sweep})
	if err != nil {
		return err
	}
	return s.repo.WithTx(tx).insertOperation(ctx, operationRow{id: opID, holdID: h.id, entryID: posted.ID(), kind: op, amount: m.amount, at: at})
}

// refundable refuses a refund to a closed wallet; a frozen one still gets its money back.
func (s *Service) refundable(ctx context.Context, tx pgx.Tx, walletID uuid.UUID) error {
	statuses, err := s.deps.Wallets.Statuses(ctx, tx, walletID)
	if err != nil {
		return err
	}
	if statuses[walletID] == identity.WalletClosed {
		return ErrPayerClosed
	}
	return nil
}

// checkWallet reads the status after the ledger lock, so a freeze cannot slip in between.
func (s *Service) checkWallet(ctx context.Context, tx pgx.Tx, walletID uuid.UUID) error {
	statuses, err := s.deps.Wallets.Statuses(ctx, tx, walletID)
	if err != nil {
		return err
	}
	switch statuses[walletID] {
	case identity.WalletActive:
		return nil
	case identity.WalletFrozen:
		return ErrWalletFrozen
	case identity.WalletClosed:
		return identity.ErrWalletNotFound
	}
	return identity.ErrWalletNotFound
}

func (s *Service) finish(ctx context.Context, lease idempotency.Lease, outcome idempotency.Outcome) error {
	ctx = context.WithoutCancel(ctx)
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		return s.deps.Keys.Finish(ctx, tx, lease, outcome)
	})
	if err != nil {
		return errors.Join(fmt.Errorf("record rejected payment call: %w", err), s.deps.Keys.Release(ctx, lease))
	}
	return nil
}

func (s *Service) replay(ctx context.Context, outcome idempotency.Outcome) (Result, error) {
	if outcome.ErrorCode != "" {
		for _, r := range rejections {
			if r.code == outcome.ErrorCode {
				return Result{}, r.err
			}
		}
		return Result{}, fmt.Errorf("stored rejection %q is unknown", outcome.ErrorCode)
	}
	h, err := s.repo.get(ctx, outcome.ResultID)
	if err != nil {
		return Result{}, err
	}
	return Result{Hold: h, Replayed: true}, nil
}

func rejectionCode(err error) (string, bool) {
	for _, r := range rejections {
		if errors.Is(err, r.err) {
			return r.code, true
		}
	}
	return "", false
}
