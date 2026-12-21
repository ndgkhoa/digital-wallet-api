package httpapi

import (
	"context"
	"strconv"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func (s *Server) GetLedgerAccount(ctx context.Context, request gen.GetLedgerAccountRequestObject) (gen.GetLedgerAccountResponseObject, error) {
	account, err := s.ledger.Account(ctx, request.AccountId)
	if err != nil {
		return nil, err
	}
	balance, err := account.Balance()
	if err != nil {
		return nil, err
	}
	body := gen.LedgerAccount{
		Id:            account.ID(),
		Type:          gen.LedgerAccountType(account.Type()),
		Currency:      string(account.Currency()),
		Debits:        minorUnits(account.Debits()),
		Credits:       minorUnits(account.Credits()),
		Balance:       minorUnits(balance),
		Version:       account.Version(),
		AllowNegative: account.AllowsNegative(),
	}
	if code := account.Code(); code != "" {
		c := string(code)
		body.Code = &c
	}
	return gen.GetLedgerAccount200JSONResponse{Body: body}, nil
}

func (s *Server) ListLedgerPostings(ctx context.Context, request gen.ListLedgerPostingsRequestObject) (gen.ListLedgerPostingsResponseObject, error) {
	before, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	lines, more, err := s.ledger.Postings(ctx, ledger.Page{AccountID: request.AccountId, Before: before, Limit: pageSize(request.Params.Limit)})
	if err != nil {
		return nil, err
	}
	page := toPostingPage(lines, more)
	return gen.ListLedgerPostings200JSONResponse{Body: page}, nil
}

func toPostingPage(lines []ledger.PostingLine, more bool) gen.PostingPage {
	page := gen.PostingPage{Items: make([]gen.LedgerPosting, len(lines))}
	for i, line := range lines {
		direction := gen.Credit
		if line.Debit {
			direction = gen.Debit
		}
		page.Items[i] = gen.LedgerPosting{
			Id:             line.ID,
			EntryId:        line.EntryID,
			EntryKind:      line.EntryKind,
			EntryReference: line.EntryReference,
			Direction:      direction,
			Amount:         minorUnits(line.Amount),
			BalanceAfter:   minorUnits(line.BalanceAfter),
			AccountVersion: line.AccountVersion,
			CreatedAt:      line.CreatedAt,
		}
	}
	if more {
		page.NextCursor = encodeCursor(lines[len(lines)-1].ID)
	}
	return page
}

func minorUnits(a money.Amount) string {
	return strconv.FormatInt(a.Minor(), 10)
}
