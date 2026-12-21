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
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

type Config struct {
	Fees      money.FeePolicy
	Limits    Limits
	MaxAmount int64
	Calendar  clock.Calendar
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

// Result says whether the transfer was made now or replayed from an earlier request with the same key.
type Result struct {
	Transfer Transfer
	Replayed bool
}

func NewService(cfg Config, deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Identity == nil || deps.Keys == nil || deps.Events == nil || deps.Clock == nil {
		return nil, errors.New("transfer service needs a database, the ledger, identity, idempotency keys, events and a clock")
	}
	if cfg.Calendar.Location() == nil || cfg.MaxAmount <= 0 {
		return nil, errors.New("transfer service needs a business calendar and a maximum amount")
	}
	if err := errors.Join(cfg.Fees.Validate(), cfg.Limits.Validate()); err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Send checks the PIN, claims the key, then moves the money; a rejection is recorded and replayed like a success.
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

// send returns the draft even when it fails, so a rejection can be recorded with the wallets it named.
func (s *Service) send(ctx context.Context, lease idempotency.Lease, cmd SendCommand) (Transfer, error) {
	sender, err := s.deps.Identity.WalletOf(ctx, cmd.SenderID)
	if err != nil {
		return Transfer{}, err
	}
	recipient, err := s.deps.Identity.FindWallet(ctx, cmd.Recipient)
	if err != nil {
		return Transfer{}, err
	}
	if sender.ID == recipient.ID {
		return Transfer{}, ErrSameWallet
	}
	fee, err := s.cfg.Fees.Fee(cmd.Amount)
	if err != nil {
		return Transfer{}, err
	}
	draft := Transfer{
		ID: ids.New(), Reference: newReference(), SenderWalletID: sender.ID, RecipientWalletID: recipient.ID,
		Amount: cmd.Amount, Fee: fee, Note: cmd.Note, Status: Completed, CreatedAt: s.deps.Clock.Now(),
	}
	if err := s.cfg.Limits.check(cmd.Amount.Minor(), 0, 0); err != nil {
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
		completed.EntryID = posted.ID()
		if err := s.repo.WithTx(tx).insert(ctx, completed); err != nil {
			return err
		}
		if err := s.deps.Events.TransferCompleted(ctx, tx, completed.completedEvent()); err != nil {
			return err
		}
		return s.deps.Keys.Finish(ctx, tx, lease, idempotency.Outcome{ResultID: draft.ID})
	})
	if err != nil {
		return draft, fmt.Errorf("send transfer: %w", err)
	}
	draft.EntryID = entry.ID()
	return draft, nil
}

// lockAndCheck takes the ledger locks first; only then are the wallet statuses and the amounts already sent stable.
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
	for _, id := range []uuid.UUID{sender.ID, recipient.ID} {
		switch statuses[id] {
		case identity.WalletActive:
		case identity.WalletFrozen:
			return ErrWalletFrozen
		default:
			return identity.ErrWalletNotFound
		}
	}
	day, month := s.cfg.Calendar.Day(draft.CreatedAt), s.cfg.Calendar.Month(draft.CreatedAt)
	sentToday, sentThisMonth, err := s.repo.WithTx(tx).sent(ctx, sender.ID, day.Start, month.Start, month.End)
	if err != nil {
		return err
	}
	return s.cfg.Limits.check(draft.Amount.Minor(), sentToday, sentThisMonth)
}

// entry debits the sender the amount plus fee, credits the recipient the amount and fee revenue the fee.
func (s *Service) entry(ctx context.Context, draft Transfer, sender, recipient identity.Wallet) (ledger.Entry, error) {
	debit, err := draft.Amount.Add(draft.Fee)
	if err != nil {
		return ledger.Entry{}, err
	}
	postings := []ledger.Posting{ledger.Debit(sender.AccountID, debit), ledger.Credit(recipient.AccountID, draft.Amount)}
	if draft.Fee.IsPositive() {
		revenue, err := s.deps.Ledger.SystemAccountID(ctx, ledger.FeeRevenue(sender.AccountID), draft.Amount.Currency())
		if err != nil {
			return ledger.Entry{}, err
		}
		postings = append(postings, ledger.Credit(revenue, draft.Fee))
	}
	return ledger.NewEntry(ids.New(), operation, draft.Reference, postings...)
}
