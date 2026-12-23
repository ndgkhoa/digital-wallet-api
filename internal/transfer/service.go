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
	"github.com/ndgkhoa/digital-wallet-api/internal/limits"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const MaxPageSize = 100

// rejections are final: stored with the key and replayed on retry.
var rejections = []struct {
	err  error
	code string
}{
	{ledger.ErrInsufficientFunds, "insufficient_funds"},
	{limits.ErrExceeded, "limit_exceeded"},
	{ErrSameWallet, "same_wallet"},
	{ErrWalletFrozen, "wallet_frozen"},
	{identity.ErrWalletNotFound, "recipient_not_found"},
}

type Config struct {
	Fees      FeePolicy
	Limits    *limits.Checker
	MaxAmount int64
}

type Deps struct {
	DB       *postgres.DB
	Ledger   *ledger.Service
	Identity *identity.Service
	Keys     *idempotency.Keys
	Events   Events
	Clock    clock.Clock
}

type Service struct {
	cfg  Config
	deps Deps
	repo *repository
}

// Result says whether the transfer was replayed from an earlier request.
type Result struct {
	Transfer Transfer
	Replayed bool
}

func NewService(cfg Config, deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Identity == nil || deps.Keys == nil || deps.Events == nil || deps.Clock == nil {
		return nil, errors.New("transfer service needs a database, the ledger, identity, idempotency keys, events and a clock")
	}
	if cfg.Limits == nil || cfg.MaxAmount <= 0 || cfg.Fees == nil {
		return nil, errors.New("transfer service needs limits, a maximum amount and a fee policy")
	}
	return &Service{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Send checks the PIN, claims the key, then moves the money.
func (s *Service) Send(ctx context.Context, cmd SendCommand) (Result, error) {
	if err := cmd.validate(s.cfg.MaxAmount); err != nil {
		return Result{}, err
	}
	if err := s.deps.Identity.VerifyPIN(ctx, cmd.SenderID, cmd.PIN); err != nil {
		return Result{}, err
	}
	claim, err := s.deps.Keys.Claim(ctx, idempotency.Request{
		UserID: cmd.SenderID, Key: cmd.IdempotencyKey, Operation: operation, Fingerprint: cmd.fingerprint(),
	})
	if err != nil {
		return Result{}, err
	}
	if claim.Replay != nil {
		return s.replay(ctx, *claim.Replay)
	}
	draft, err := s.send(ctx, *claim.Lease, cmd)
	if err == nil {
		return Result{Transfer: draft}, nil
	}
	if code, ok := rejectionCode(err); ok {
		return Result{}, errors.Join(err, s.reject(ctx, *claim.Lease, draft, code))
	}
	return Result{}, errors.Join(err, s.deps.Keys.Release(context.WithoutCancel(ctx), *claim.Lease))
}

// Get shows a transfer to its sender, and to its recipient once completed.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Transfer, error) {
	wallet, err := s.deps.Identity.WalletOf(ctx, userID)
	if err != nil {
		return Transfer{}, err
	}
	t, err := s.repo.get(ctx, id)
	if err != nil {
		return Transfer{}, err
	}
	if t.senderWalletID != wallet.ID && (t.recipientWalletID != wallet.ID || t.status != Completed) {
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

// send returns the draft on failure too, so a rejection can be recorded.
func (s *Service) send(ctx context.Context, lease idempotency.Lease, cmd SendCommand) (Transfer, error) {
	sender, recipient, err := s.wallets(ctx, cmd)
	if err != nil {
		return Transfer{}, err
	}
	fee, err := s.cfg.Fees.Fee(cmd.Amount)
	if err != nil {
		return Transfer{}, err
	}
	draft := Transfer{
		id: ids.New(), reference: ids.Reference("TRF"), senderWalletID: sender.ID, recipientWalletID: recipient.ID,
		amount: cmd.Amount, fee: fee, note: cmd.Note, status: Completed, createdAt: s.deps.Clock.Now(),
	}
	if err := s.cfg.Limits.CheckAmount(cmd.Amount.Minor()); err != nil {
		return draft, err
	}
	entry, err := s.entry(ctx, draft, sender, recipient)
	if err != nil {
		return draft, err
	}
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if err := s.lockAndCheck(ctx, tx, draft, entry, sender, recipient); err != nil {
			return err
		}
		posted, err := s.deps.Ledger.Post(ctx, tx, entry)
		if err != nil {
			return err
		}
		completed := draft
		completed.entryID = posted.ID()
		if err := s.repo.WithTx(tx).insert(ctx, completed); err != nil {
			return err
		}
		if err := s.deps.Events.TransferCompleted(ctx, tx, completed.completedEvent()); err != nil {
			return err
		}
		return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: draft.id})
	})
	if err != nil {
		return draft, fmt.Errorf("send transfer: %w", err)
	}
	draft.entryID = entry.ID()
	return draft, nil
}

// lockAndCheck reads statuses and sent amounts only after the ledger locks.
func (s *Service) lockAndCheck(ctx context.Context, tx pgx.Tx, draft Transfer, entry ledger.Entry, sender, recipient identity.Wallet) error {
	accountIDs := make([]uuid.UUID, 0, 3)
	for _, p := range entry.Postings() {
		accountIDs = append(accountIDs, p.AccountID())
	}
	if _, err := s.deps.Ledger.LockAccounts(ctx, tx, accountIDs...); err != nil {
		return err
	}
	statuses, err := s.deps.Identity.WalletStatuses(ctx, tx, sender.ID, recipient.ID)
	if err != nil {
		return err
	}
	if err := checkStatuses(statuses, sender.ID, recipient.ID); err != nil {
		return err
	}
	return s.cfg.Limits.Check(ctx, tx, sender.ID, draft.amount.Minor(), draft.createdAt)
}

// entry debits amount plus fee; credits the recipient, or a merchant's receipt account, and a fee account.
func (s *Service) entry(ctx context.Context, draft Transfer, sender, recipient identity.Wallet) (ledger.Entry, error) {
	debit, err := draft.amount.Add(draft.fee)
	if err != nil {
		return ledger.Entry{}, err
	}
	receipts, err := s.deps.Identity.ReceiptAccounts(ctx, recipient.AccountID)
	if err != nil {
		return ledger.Entry{}, err
	}
	credit := receipts.For(recipient.AccountID, draft.id)
	postings := []ledger.Posting{ledger.Debit(sender.AccountID, debit), ledger.Credit(credit, draft.amount)}
	if draft.fee.IsPositive() {
		revenue, err := s.deps.Ledger.SystemAccountID(ctx, ledger.FeeRevenue(sender.AccountID), draft.amount.Currency())
		if err != nil {
			return ledger.Entry{}, err
		}
		postings = append(postings, ledger.Credit(revenue, draft.fee))
	}
	return ledger.NewEntry(ids.New(), operation, draft.reference, postings...)
}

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

// reject records the attempt and stores its code under the key.
func (s *Service) reject(ctx context.Context, lease idempotency.Lease, draft Transfer, code string) error {
	ctx = context.WithoutCancel(ctx)
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if draft.id != uuid.Nil {
			rejected := draft
			rejected.status, rejected.failureCode, rejected.entryID = Rejected, code, uuid.Nil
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

// KeyMismatches compares finished idempotency keys with transfers; the invariant checker reads it with any role.
func KeyMismatches(ctx context.Context, db *postgres.DB) (idempotency.Mismatches, error) {
	return newRepository(db.Pool()).keyMismatches(ctx)
}
