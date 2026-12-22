package httpapi

import (
	"context"
	"strconv"

	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
)

func (s *Server) GetPayment(ctx context.Context, request gen.GetPaymentRequestObject) (gen.GetPaymentResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.payments.Get(ctx, actor.UserID, request.PaymentId)
	if err != nil {
		return nil, err
	}
	return gen.GetPayment200JSONResponse{Body: toPayment(p)}, nil
}

func (s *Server) ApprovePayment(ctx context.Context, request gen.ApprovePaymentRequestObject) (gen.ApprovePaymentResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	result, err := s.payments.Approve(ctx, hold.ApproveCommand{
		UserID: actor.UserID, IdempotencyKey: request.Params.IdempotencyKey, PIN: request.Params.TransactionPIN, PaymentID: request.PaymentId,
	})
	if err != nil {
		return nil, err
	}
	response := gen.ApprovePayment200JSONResponse{Body: toPayment(result.Hold)}
	if result.Replayed {
		response.Headers.IdempotentReplayed = &result.Replayed
	}
	return response, nil
}

func toPayment(h hold.Hold) gen.Payment {
	body := gen.Payment{
		Id:           h.ID(),
		Reference:    h.Reference(),
		MerchantName: h.MerchantName(),
		Status:       gen.PaymentStatus(h.Status()),
		Amount:       minorUnits(h.Amount()),
		Currency:     string(h.Amount().Currency()),
		Captured:     strconv.FormatInt(h.Captured(), 10),
		Released:     strconv.FormatInt(h.Released(), 10),
		Refunded:     strconv.FormatInt(h.Refunded(), 10),
		Description:  h.Description(),
		ExpiresAt:    h.ExpiresAt(),
		CreatedAt:    h.CreatedAt(),
		UpdatedAt:    h.UpdatedAt(),
	}
	if at := h.AuthorizedAt(); !at.IsZero() {
		body.AuthorizedAt = &at
	}
	return body
}
