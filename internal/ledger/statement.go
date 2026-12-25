package ledger

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const MaxPageSize = 100

// PostingLine is one posting as an account statement shows it.
type PostingLine struct {
	ID             uuid.UUID
	EntryID        uuid.UUID
	EntryKind      string
	EntryReference string
	Amount         money.Amount
	Debit          bool
	BalanceAfter   money.Amount
	AccountVersion int64
	CreatedAt      time.Time
}

// Page lists the newest postings first, older than before when it is set.
type Page struct {
	AccountID uuid.UUID
	Before    *uuid.UUID
	Limit     int
}

// Postings returns at most page.Limit lines and whether older ones remain.
func (s *Service) Postings(ctx context.Context, page Page) ([]PostingLine, bool, error) {
	if page.Limit < 1 || page.Limit > MaxPageSize {
		return nil, false, fmt.Errorf("page size must be 1 to %d", MaxPageSize)
	}
	if _, err := s.repo.account(ctx, page.AccountID); err != nil {
		return nil, false, err
	}
	lines, err := s.repo.postings(ctx, page.AccountID, page.Before, page.Limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(lines) > page.Limit {
		return lines[:page.Limit], true, nil
	}
	return lines, false, nil
}
