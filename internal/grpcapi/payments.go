package grpcapi

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

var statuses = map[hold.Status]walletv1.PaymentStatus{
	hold.Pending:    walletv1.PaymentStatus_PAYMENT_STATUS_PENDING,
	hold.Authorized: walletv1.PaymentStatus_PAYMENT_STATUS_AUTHORIZED,
	hold.Captured:   walletv1.PaymentStatus_PAYMENT_STATUS_CAPTURED,
	hold.Released:   walletv1.PaymentStatus_PAYMENT_STATUS_RELEASED,
	hold.Expired:    walletv1.PaymentStatus_PAYMENT_STATUS_EXPIRED,
}

// payments adapts wallet.v1.PaymentService to the hold service; validation already ran.
type payments struct {
	walletv1.UnimplementedPaymentServiceServer
	holds *hold.Service
}

func (p *payments) CreatePayment(ctx context.Context, req *walletv1.CreatePaymentRequest) (*walletv1.CreatePaymentResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	amount, err := toAmount(req.GetAmount())
	if err != nil {
		return nil, err
	}
	result, err := p.holds.Create(ctx, hold.CreateCommand{
		Merchant: merchant, IdempotencyKey: req.GetIdempotencyKey(),
		Amount: amount, Description: req.GetDescription(), ExpiresIn: req.GetExpiresIn().AsDuration(),
	})
	if err != nil {
		return nil, err
	}
	return &walletv1.CreatePaymentResponse{Payment: toPayment(result.Hold), Replayed: result.Replayed}, nil
}

func (p *payments) CapturePayment(ctx context.Context, req *walletv1.CapturePaymentRequest) (*walletv1.CapturePaymentResponse, error) {
	result, err := p.change(ctx, req.GetIdempotencyKey(), req.GetPaymentId(), req.GetAmount(), p.holds.Capture)
	if err != nil {
		return nil, err
	}
	return &walletv1.CapturePaymentResponse{Payment: toPayment(result.Hold), Replayed: result.Replayed}, nil
}

func (p *payments) ReleasePayment(ctx context.Context, req *walletv1.ReleasePaymentRequest) (*walletv1.ReleasePaymentResponse, error) {
	result, err := p.change(ctx, req.GetIdempotencyKey(), req.GetPaymentId(), nil, p.holds.Release)
	if err != nil {
		return nil, err
	}
	return &walletv1.ReleasePaymentResponse{Payment: toPayment(result.Hold), Replayed: result.Replayed}, nil
}

func (p *payments) RefundPayment(ctx context.Context, req *walletv1.RefundPaymentRequest) (*walletv1.RefundPaymentResponse, error) {
	result, err := p.change(ctx, req.GetIdempotencyKey(), req.GetPaymentId(), req.GetAmount(), p.holds.Refund)
	if err != nil {
		return nil, err
	}
	return &walletv1.RefundPaymentResponse{Payment: toPayment(result.Hold), Replayed: result.Replayed}, nil
}

func (p *payments) GetPayment(ctx context.Context, req *walletv1.GetPaymentRequest) (*walletv1.GetPaymentResponse, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.GetPaymentId())
	if err != nil {
		return nil, err
	}
	h, err := p.holds.Get(ctx, merchant, id)
	if err != nil {
		return nil, err
	}
	return &walletv1.GetPaymentResponse{Payment: toPayment(h)}, nil
}

// change builds the command the three changing calls share; a release has no amount.
func (p *payments) change(ctx context.Context, key, paymentID string, amount *walletv1.Money,
	run func(context.Context, hold.ChangeCommand) (hold.Result, error),
) (hold.Result, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return hold.Result{}, err
	}
	id, err := parseID(paymentID)
	if err != nil {
		return hold.Result{}, err
	}
	cmd := hold.ChangeCommand{Merchant: merchant, IdempotencyKey: key, HoldID: id}
	if amount != nil {
		if cmd.Amount, err = toAmount(amount); err != nil {
			return hold.Result{}, err
		}
	}
	return run(ctx, cmd)
}

// parseID repeats the protovalidate rule, so a handler never trusts that the interceptor ran.
func parseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, statusError(codes.InvalidArgument, "validation_failed", "not a UUID")
	}
	return id, nil
}

func toAmount(m *walletv1.Money) (money.Amount, error) {
	currency, err := money.ParseCurrency(m.GetCurrency())
	if err != nil {
		return money.Amount{}, err
	}
	return money.New(m.GetMinor(), currency)
}

func toPayment(h hold.Hold) *walletv1.Payment {
	payment := &walletv1.Payment{
		Id:            h.ID().String(),
		Reference:     h.Reference(),
		Status:        statuses[h.Status()],
		Amount:        &walletv1.Money{Minor: h.Amount().Minor(), Currency: string(h.Amount().Currency())},
		CapturedMinor: h.Captured(),
		ReleasedMinor: h.Released(),
		RefundedMinor: h.Refunded(),
		Description:   h.Description(),
		ExpiresAt:     timestamppb.New(h.ExpiresAt()),
		CreatedAt:     timestamppb.New(h.CreatedAt()),
		UpdatedAt:     timestamppb.New(h.UpdatedAt()),
	}
	if !h.AuthorizedAt().IsZero() {
		payment.WalletId, payment.AuthorizedAt = h.WalletID().String(), timestamppb.New(h.AuthorizedAt())
	}
	return payment
}
