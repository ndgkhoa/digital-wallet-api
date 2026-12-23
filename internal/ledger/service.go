package ledger

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

type Deps struct {
	DB *postgres.DB
}

type Service struct {
	db   *postgres.DB
	repo *Repository
	// systemIDs caches system account IDs, which never change.
	systemIDs sync.Map
}

type VerifyReport struct {
	MismatchedAccounts []uuid.UUID
	UnbalancedEntries  []uuid.UUID
}

func NewService(deps Deps) (*Service, error) {
	if deps.DB == nil {
		return nil, errors.New("ledger service needs a database")
	}
	return &Service{db: deps.DB, repo: NewRepository(deps.DB.Pool())}, nil
}

func (r VerifyReport) OK() bool {
	return len(r.MismatchedAccounts) == 0 && len(r.UnbalancedEntries) == 0
}

func (s *Service) OpenAccount(ctx context.Context, tx pgx.Tx, cmd OpenAccountCommand) (*Account, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	return s.repo.WithTx(tx).InsertAccount(ctx, cmd)
}

func (s *Service) Account(ctx context.Context, id uuid.UUID) (*Account, error) {
	return s.repo.Account(ctx, id)
}

// LockAccount holds the account until the caller's transaction ends.
func (s *Service) LockAccount(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Account, error) {
	locked, err := s.LockAccounts(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return locked[id], nil
}

// LockAccounts locks in ID order, like Post, so callers cannot deadlock.
func (s *Service) LockAccounts(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) (map[uuid.UUID]*Account, error) {
	locked, err := s.repo.WithTx(tx).LockAccounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := locked[id]; !ok {
			return nil, fmt.Errorf("account %s: %w", id, ErrAccountNotFound)
		}
	}
	return locked, nil
}

func (s *Service) SystemAccount(ctx context.Context, code SystemAccount, currency money.Currency) (*Account, error) {
	return s.repo.SystemAccount(ctx, code, currency)
}

// SystemAccountID caches the ID, saving a query per posting.
func (s *Service) SystemAccountID(ctx context.Context, code SystemAccount, currency money.Currency) (uuid.UUID, error) {
	key := string(code) + "/" + string(currency)
	if id, ok := s.systemIDs.Load(key); ok {
		return id.(uuid.UUID), nil
	}
	account, err := s.repo.SystemAccount(ctx, code, currency)
	if err != nil {
		return uuid.Nil, err
	}
	s.systemIDs.Store(key, account.ID())
	return account.ID(), nil
}

// Post joins the caller's transaction, so the entry commits with the caller's change.
func (s *Service) Post(ctx context.Context, tx pgx.Tx, entry Entry) (Entry, error) {
	if entry.id == uuid.Nil {
		return Entry{}, fmt.Errorf("%w: build it with NewEntry", ErrInvalidEntry)
	}
	repo := s.repo.WithTx(tx)
	createdAt, err := repo.InsertEntry(ctx, entry)
	if err != nil {
		return Entry{}, err
	}
	ids := entry.accountIDs()
	locked, err := repo.LockAccounts(ctx, ids)
	if err != nil {
		return Entry{}, err
	}
	accounts := make([]*Account, len(ids))
	for i, id := range ids {
		account, ok := locked[id]
		if !ok {
			return Entry{}, fmt.Errorf("account %s: %w", id, ErrAccountNotFound)
		}
		accounts[i] = account
	}
	for _, p := range entry.postings {
		if err := locked[p.accountID].apply(p); err != nil {
			return Entry{}, err
		}
	}
	if err := repo.InsertPostings(ctx, entry, locked); err != nil {
		return Entry{}, err
	}
	if err := repo.SaveBalances(ctx, accounts); err != nil {
		return Entry{}, err
	}
	entry.createdAt = createdAt
	return entry, nil
}

// Sweep empties From into Into, so an entry may spend what was paid into the receipt accounts.
type Sweep struct {
	Into uuid.UUID
	From []uuid.UUID
}

// PostSwept sweeps, then posts entry; one ID-ordered lock takes every account of both, so it cannot deadlock.
func (s *Service) PostSwept(ctx context.Context, tx pgx.Tx, entry Entry, sweep Sweep) (Entry, error) {
	if len(sweep.From) == 0 {
		return s.Post(ctx, tx, entry)
	}
	accounts := append(append(entry.accountIDs(), sweep.Into), sweep.From...)
	locked, err := s.LockAccounts(ctx, tx, accounts...)
	if err != nil {
		return Entry{}, err
	}
	postings := make([]Posting, 0, len(sweep.From)+1)
	total, err := money.Zero(locked[sweep.Into].Currency())
	if err != nil {
		return Entry{}, err
	}
	for _, id := range sweep.From {
		balance, err := locked[id].Balance()
		if err != nil {
			return Entry{}, err
		}
		if !balance.IsPositive() {
			continue
		}
		postings = append(postings, Debit(id, balance))
		if total, err = balance.Add(total); err != nil {
			return Entry{}, err
		}
	}
	if len(postings) > 0 {
		swept, err := NewEntry(ids.New(), "receipts_swept", entry.reference, append(postings, Credit(sweep.Into, total))...)
		if err != nil {
			return Entry{}, err
		}
		if _, err := s.Post(ctx, tx, swept); err != nil {
			return Entry{}, err
		}
	}
	return s.Post(ctx, tx, entry)
}

// Verify recomputes every balance from the postings and lists what disagrees.
func (s *Service) Verify(ctx context.Context) (VerifyReport, error) {
	var report VerifyReport
	err := s.db.InSnapshot(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		if err := repo.AllowReportStatements(ctx); err != nil {
			return err
		}
		var err error
		if report.MismatchedAccounts, err = repo.BalanceMismatches(ctx); err != nil {
			return err
		}
		report.UnbalancedEntries, err = repo.UnbalancedEntries(ctx)
		return err
	})
	if err != nil {
		return VerifyReport{}, fmt.Errorf("verify ledger: %w", err)
	}
	return report, nil
}
