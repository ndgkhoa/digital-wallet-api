package httpapi

import (
	"context"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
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
	_, err = s.inbox.Record(ctx, funding.Callback{
		BankTransactionID: request.Body.Transaction.Id, EventType: request.Body.Type, Payload: body,
	})
	if err != nil {
		return nil, err
	}
	return gen.ReceiveBankCallback204Response{}, nil
}
