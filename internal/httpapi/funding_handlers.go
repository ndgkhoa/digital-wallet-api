package httpapi

import (
	"context"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

func (s *Server) GetDepositReference(ctx context.Context, _ gen.GetDepositReferenceRequestObject) (gen.GetDepositReferenceResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	wallet, err := s.identity.WalletOf(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	reference, err := s.deposits.Reference(ctx, wallet.ID)
	if err != nil {
		return nil, err
	}
	return gen.GetDepositReference200JSONResponse{Body: gen.DepositReference{Reference: reference}}, nil
}

// ReceiveBankCallback stores the signed bytes, so fields we do not decode stay.
func (s *Server) ReceiveBankCallback(ctx context.Context, request gen.ReceiveBankCallbackRequestObject) (gen.ReceiveBankCallbackResponseObject, error) {
	body, err := verifiedBody(ctx)
	if err != nil {
		return nil, err
	}
	cb := funding.Callback{BankTransactionID: request.Body.Transaction.Id, EventType: request.Body.Type, Payload: body}
	if request.Body.Transaction.Reference != nil {
		cb.Reference = *request.Body.Transaction.Reference
	}
	_, err = s.inbox.Record(ctx, cb)
	if err != nil {
		return nil, err
	}
	return gen.ReceiveBankCallback204Response{}, nil
}

func (s *Server) CreateWithdrawal(ctx context.Context, request gen.CreateWithdrawalRequestObject) (gen.CreateWithdrawalResponseObject, error) {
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
	result, err := s.withdrawals.Withdraw(ctx, funding.WithdrawCommand{
		UserID: actor.UserID, IdempotencyKey: request.Params.IdempotencyKey, PIN: request.Params.TransactionPIN,
		Amount: amount, AccountNumber: request.Body.BankAccount.AccountNumber,
	})
	if err != nil {
		return nil, err
	}
	response := gen.CreateWithdrawal202JSONResponse{Body: toWithdrawal(result.Withdrawal)}
	if result.Replayed {
		response.Headers.IdempotentReplayed = &result.Replayed
	}
	return response, nil
}

func (s *Server) GetWithdrawal(ctx context.Context, request gen.GetWithdrawalRequestObject) (gen.GetWithdrawalResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	w, err := s.withdrawals.Get(ctx, actor.UserID, request.WithdrawalId)
	if err != nil {
		return nil, err
	}
	return gen.GetWithdrawal200JSONResponse{Body: toWithdrawal(w)}, nil
}

func toWithdrawal(w funding.Withdrawal) gen.Withdrawal {
	body := gen.Withdrawal{
		Id:               w.ID(),
		Reference:        w.Reference(),
		Status:           gen.WithdrawalStatus(w.Status()),
		Amount:           minorUnits(w.Amount()),
		Currency:         string(w.Amount().Currency()),
		BankAccountLast4: w.AccountLast4(),
		CreatedAt:        w.CreatedAt(),
		UpdatedAt:        w.UpdatedAt(),
	}
	if reason := w.FailureReason(); reason != "" {
		body.FailureReason = &reason
	}
	return body
}
