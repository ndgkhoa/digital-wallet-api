package grpcapi_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	walletv1 "github.com/ndgkhoa/digital-wallet-api/internal/grpcapi/gen/wallet/v1"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

func TestPaymentService_CreateCaptureRefund(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	customer := f.customer(t, "0901000001", 1_000_000)
	shop := f.merchant(t, "0902000001", shopID)
	client := f.client(t, shopID)
	request := &walletv1.CreatePaymentRequest{
		IdempotencyKey: key(), Amount: vnd(300_000), Description: sample.Get().TestData.PaymentDescription, ExpiresIn: durationpb.New(time.Hour),
	}

	created, err := client.CreatePayment(t.Context(), request)
	require.NoError(t, err)
	replayed, err := client.CreatePayment(t.Context(), request)
	require.NoError(t, err)
	id := created.GetPayment().GetId()
	f.approve(t, customer, id)
	authorized, err := client.GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: id})
	require.NoError(t, err)
	_, err = client.CapturePayment(t.Context(), &walletv1.CapturePaymentRequest{IdempotencyKey: key(), PaymentId: id, Amount: vnd(200_000)})
	require.NoError(t, err)
	_, err = client.ReleasePayment(t.Context(), &walletv1.ReleasePaymentRequest{IdempotencyKey: key(), PaymentId: id})
	require.NoError(t, err)
	refunded, err := client.RefundPayment(t.Context(), &walletv1.RefundPaymentRequest{IdempotencyKey: key(), PaymentId: id, Amount: vnd(50_000)})
	require.NoError(t, err)
	got, err := client.GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: id})
	require.NoError(t, err)

	require.Equal(t, walletv1.PaymentStatus_PAYMENT_STATUS_PENDING, created.GetPayment().GetStatus())
	require.Empty(t, created.GetPayment().GetWalletId(), "no wallet until a customer approves")
	require.Equal(t, walletv1.PaymentStatus_PAYMENT_STATUS_AUTHORIZED, authorized.GetPayment().GetStatus())
	require.Equal(t, customer.ID.String(), authorized.GetPayment().GetWalletId())
	require.NotNil(t, authorized.GetPayment().GetAuthorizedAt())
	require.True(t, replayed.GetReplayed())
	require.Equal(t, id, replayed.GetPayment().GetId())
	require.Equal(t, int64(50_000), refunded.GetPayment().GetRefundedMinor())
	require.Equal(t, walletv1.PaymentStatus_PAYMENT_STATUS_RELEASED, got.GetPayment().GetStatus())
	require.Equal(t, int64(200_000), got.GetPayment().GetCapturedMinor())
	require.Equal(t, int64(100_000), got.GetPayment().GetReleasedMinor())
	require.Equal(t, int64(850_000), f.balance(t, customer))
	require.Equal(t, int64(150_000), f.balance(t, shop))
	logs := f.logs.String()
	require.Contains(t, logs, `"msg":"grpc call"`)
	require.Contains(t, logs, `"rpc.method":"/wallet.v1.PaymentService/CreatePayment","rpc.grpc.status_code":"OK"`)
	require.Contains(t, logs, `"client_service":"`+shopID+`"`)
}

func TestPaymentService_AnswersDomainErrorsWithTheirCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	customer := f.customer(t, "0901000001", 1_000_000)
	f.merchant(t, "0902000001", shopID)
	client := f.client(t, shopID)
	pending, err := client.CreatePayment(t.Context(), &walletv1.CreatePaymentRequest{IdempotencyKey: key(), Amount: vnd(100_000)})
	require.NoError(t, err)
	authorized, err := client.CreatePayment(t.Context(), &walletv1.CreatePaymentRequest{IdempotencyKey: key(), Amount: vnd(100_000)})
	require.NoError(t, err)
	id := authorized.GetPayment().GetId()
	f.approve(t, customer, id)
	_, err = client.ReleasePayment(t.Context(), &walletv1.ReleasePaymentRequest{IdempotencyKey: key(), PaymentId: id})
	require.NoError(t, err)
	tests := []struct {
		name   string
		call   func() error
		code   string
		reason string
	}{
		{name: "capture after release", code: "FailedPrecondition", reason: "invalid_state", call: func() error {
			_, err := client.CapturePayment(t.Context(), &walletv1.CapturePaymentRequest{IdempotencyKey: key(), PaymentId: id, Amount: vnd(1)})
			return err
		}},
		{name: "refund with nothing captured", code: "FailedPrecondition", reason: "refund_exceeds_capture", call: func() error {
			_, err := client.RefundPayment(t.Context(), &walletv1.RefundPaymentRequest{IdempotencyKey: key(), PaymentId: id, Amount: vnd(1)})
			return err
		}},
		{name: "capture before the customer approves", code: "FailedPrecondition", reason: "invalid_state", call: func() error {
			_, err := client.CapturePayment(t.Context(), &walletv1.CapturePaymentRequest{IdempotencyKey: key(), PaymentId: pending.GetPayment().GetId(), Amount: vnd(1)})
			return err
		}},
		{name: "key reused for another amount", code: "FailedPrecondition", reason: "idempotency_key_reused", call: func() error {
			reused := &walletv1.CreatePaymentRequest{IdempotencyKey: key(), Amount: vnd(100_000)}
			if _, err := client.CreatePayment(t.Context(), reused); err != nil {
				return err
			}
			reused.Amount = vnd(200_000)
			_, err := client.CreatePayment(t.Context(), reused)
			return err
		}},
		{name: "release of an unknown payment", code: "NotFound", reason: "not_found", call: func() error {
			_, err := client.ReleasePayment(t.Context(), &walletv1.ReleasePaymentRequest{IdempotencyKey: key(), PaymentId: key()})
			return err
		}},
		{name: "refund of an unknown payment", code: "NotFound", reason: "not_found", call: func() error {
			_, err := client.RefundPayment(t.Context(), &walletv1.RefundPaymentRequest{IdempotencyKey: key(), PaymentId: key(), Amount: vnd(1)})
			return err
		}},
		{name: "unknown payment", code: "NotFound", reason: "not_found", call: func() error {
			_, err := client.GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})
			return err
		}},
		{name: "request breaking the rules", code: "InvalidArgument", reason: "validation_failed", call: func() error {
			_, err := client.CreatePayment(t.Context(), &walletv1.CreatePaymentRequest{IdempotencyKey: "short", Amount: vnd(0)})
			return err
		}},
		{name: "capture in a currency not enabled", code: "InvalidArgument", reason: "currency_not_supported", call: func() error {
			_, err := client.CapturePayment(t.Context(), &walletv1.CapturePaymentRequest{IdempotencyKey: key(), PaymentId: id, Amount: &walletv1.Money{Minor: 1, Currency: "USD"}})
			return err
		}},
		{name: "currency not enabled", code: "InvalidArgument", reason: "currency_not_supported", call: func() error {
			_, err := client.CreatePayment(t.Context(), &walletv1.CreatePaymentRequest{
				IdempotencyKey: key(), Amount: &walletv1.Money{Minor: 1, Currency: "USD"},
			})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireStatus(t, tt.call(), tt.code, tt.reason)
		})
	}
}

func TestPaymentService_AuthenticatesTheCaller(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)

	_, unknown := f.client(t, "spiffe://wallet/merchant/stranger").GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})
	_, anonymous := f.client(t, "").GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})
	health, err := healthpb.NewHealthClient(f.conn(t, "spiffe://wallet/merchant/stranger")).Check(t.Context(), &healthpb.HealthCheckRequest{})

	requireStatus(t, unknown, "Unauthenticated", "unauthenticated")
	require.Equal(t, codes.Unavailable, status.Code(anonymous), "the TLS handshake refuses a caller without a certificate: %v", anonymous)
	require.NoError(t, err, "health needs a certificate, not a merchant")
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, health.GetStatus())
}

func TestPaymentService_HidesInternalErrors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.merchant(t, "0902000001", shopID)
	f.database.AsOwner(t, "REVOKE SELECT ON holds FROM wallet_app")

	_, err := f.client(t, shopID).GetPayment(t.Context(), &walletv1.GetPaymentRequest{PaymentId: key()})

	requireStatus(t, err, "Internal", "internal_error")
	require.Equal(t, "internal error", status.Convert(err).Message())
	require.Contains(t, f.logs.String(), "permission denied for table holds", "the cause is logged, not sent")
}
