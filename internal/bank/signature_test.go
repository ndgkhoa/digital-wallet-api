package bank_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
)

func TestVerifySignature(t *testing.T) {
	t.Parallel()
	secret := []byte("callback-secret")
	signedAt := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	body := []byte(`{"id":"b1"}`)
	header := bank.Sign(secret, signedAt, body)
	tests := []struct {
		name    string
		secret  []byte
		header  string
		body    []byte
		now     time.Time
		wantErr error
	}{
		{name: "fresh and intact", secret: secret, header: header, body: body, now: signedAt.Add(time.Minute)},
		{name: "older than the window", secret: secret, header: header, body: body, now: signedAt.Add(6 * time.Minute), wantErr: bank.ErrBadSignature},
		{name: "from the future", secret: secret, header: header, body: body, now: signedAt.Add(-6 * time.Minute), wantErr: bank.ErrBadSignature},
		{name: "body changed", secret: secret, header: header, body: []byte(`{"id":"b2"}`), now: signedAt, wantErr: bank.ErrBadSignature},
		{name: "other secret", secret: []byte("other"), header: header, body: body, now: signedAt, wantErr: bank.ErrBadSignature},
		{name: "missing header", secret: secret, body: body, now: signedAt, wantErr: bank.ErrBadSignature},
		{name: "garbage digest", secret: secret, header: "t=1797822000,v1=zz", body: body, now: signedAt, wantErr: bank.ErrBadSignature},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := bank.VerifySignature(tt.secret, tt.header, tt.body, tt.now, 5*time.Minute)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
