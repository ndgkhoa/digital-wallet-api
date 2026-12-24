package httpapi

import (
	"context"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func (s *Server) CreateTransfer(ctx context.Context, request gen.CreateTransferRequestObject) (gen.CreateTransferResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	currency, err := money.ParseCurrency(request.Body.Currency)
	if err != nil {
		return nil, err
	}
	amount, err := money.Parse(request.Body.Amount, currency)
	if err != nil {
		return nil, err
	}
	cmd := transfer.SendCommand{
		SenderID: actor.UserID, IdempotencyKey: request.Params.IdempotencyKey, PIN: request.Params.TransactionPIN, Amount: amount,
	}
	if request.Body.Note != nil {
		cmd.Note = *request.Body.Note
	}
	cmd.Recipient = walletRef(request.Body.Recipient)
	result, err := s.transfers.Send(ctx, cmd)
	if err != nil {
		return nil, err
	}
	response := gen.CreateTransfer201JSONResponse{Body: toTransfer(result.Transfer)}
	if result.Replayed {
		response.Headers.IdempotentReplayed = &result.Replayed
	} else if result.Transfer.Status() == transfer.Completed {
		s.business.transferred(result.Transfer.Amount())
	}
	return response, nil
}

func (s *Server) QuoteTransfer(ctx context.Context, request gen.QuoteTransferRequestObject) (gen.QuoteTransferResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	currency, err := money.ParseCurrency(request.Body.Currency)
	if err != nil {
		return nil, err
	}
	amount, err := money.Parse(request.Body.Amount, currency)
	if err != nil {
		return nil, err
	}
	q, err := s.transfers.Quote(ctx, transfer.QuoteCommand{SenderID: actor.UserID, Recipient: walletRef(request.Body.Recipient), Amount: amount})
	if err != nil {
		return nil, err
	}
	return gen.QuoteTransfer200JSONResponse{Body: gen.TransferQuote{
		RecipientWalletId: q.RecipientWalletID, RecipientName: q.RecipientName,
		Amount: minorUnits(q.Amount), Fee: minorUnits(q.Fee), Total: minorUnits(q.Total), Currency: string(q.Amount.Currency()),
	}}, nil
}

// walletRef reads the one recipient field the contract allows.
func walletRef(recipient gen.Recipient) identity.WalletRef {
	if recipient.PhoneNumber != nil {
		return identity.WalletRef{PhoneNumber: *recipient.PhoneNumber}
	}
	if recipient.WalletId != nil {
		return identity.WalletRef{ID: *recipient.WalletId}
	}
	return identity.WalletRef{}
}

func (s *Server) ListTransfers(ctx context.Context, request gen.ListTransfersRequestObject) (gen.ListTransfersResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	before, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	transfers, more, err := s.transfers.List(ctx, actor.UserID, before, pageSize(request.Params.Limit))
	if err != nil {
		return nil, err
	}
	page := gen.TransferPage{Items: make([]gen.Transfer, len(transfers))}
	for i, t := range transfers {
		page.Items[i] = toTransfer(t)
	}
	if more {
		page.NextCursor = encodeCursor(transfers[len(transfers)-1].ID())
	}
	return gen.ListTransfers200JSONResponse{Body: page}, nil
}

func (s *Server) GetTransfer(ctx context.Context, request gen.GetTransferRequestObject) (gen.GetTransferResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.transfers.Get(ctx, actor.UserID, request.TransferId)
	if err != nil {
		return nil, err
	}
	return gen.GetTransfer200JSONResponse{Body: toTransfer(t)}, nil
}

func (s *Server) GetWalletStatement(ctx context.Context, request gen.GetWalletStatementRequestObject) (gen.GetWalletStatementResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	before, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	wallet, err := s.identity.WalletOf(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	lines, more, err := s.ledger.Postings(ctx, ledger.Page{AccountID: wallet.AccountID, Before: before, Limit: pageSize(request.Params.Limit)})
	if err != nil {
		return nil, err
	}
	return gen.GetWalletStatement200JSONResponse{Body: toPostingPage(lines, more)}, nil
}

func toTransfer(t transfer.Transfer) gen.Transfer {
	body := gen.Transfer{
		Id:                t.ID(),
		Reference:         t.Reference(),
		Status:            gen.TransferStatus(t.Status()),
		SenderWalletId:    t.SenderWalletID(),
		RecipientWalletId: t.RecipientWalletID(),
		Amount:            minorUnits(t.Amount()),
		Fee:               minorUnits(t.Fee()),
		Currency:          string(t.Amount().Currency()),
		Note:              t.Note(),
		CreatedAt:         t.CreatedAt(),
	}
	if code := t.FailureCode(); code != "" {
		body.FailureCode = &code
	}
	return body
}
