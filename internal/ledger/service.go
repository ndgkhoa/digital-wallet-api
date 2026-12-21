package ledger

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

type Deps struct {
	DB *postgres.DB
}

type Service struct {
	db   *postgres.DB
	repo *Repository
	// systemIDs caches system account IDs, which never change once a migration creates them.
	systemIDs sync.Map
}

type VerifyReport struct {
	MismatchedAccounts []uuid.UUID
	UnbalancedEntries  []uuid.UUID
}

func (r VerifyReport) OK() bool {
	return len(r.MismatchedAccounts) == 0 && len(r.UnbalancedEntries) == 0
}

func NewService(deps Deps) (*Service, error) {
	if deps.DB == nil {
		return nil, errors.New("ledger service needs a database")
	}
	return &Service{db: deps.DB, repo: NewRepository(deps.DB.Pool())}, nil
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

// LockAccount holds the account until the caller's transaction ends, so its balance cannot change meanwhile.
func (s *Service) LockAccount(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Account, error) {
	locked, err := s.LockAccounts(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return locked[id], nil
}

// LockAccounts locks every account in one statement in ID order, the order Post uses, so callers cannot deadlock each other.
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

// SystemAccountID saves a query per posting on the hot path: the ID is read once and kept.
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

// Post joins the caller's transaction, so the entry commits or rolls back with the caller's own change.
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

// Verify recomputes every balance from the postings and lists what disagrees.
func (s *Service) Verify(ctx context.Context) (VerifyReport, error) {
	var report VerifyReport
	err := s.db.InSnapshot(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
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
