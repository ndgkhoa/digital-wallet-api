package ledger_test

import (
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func vnd(tb testing.TB, minor int64) money.Amount {
	tb.Helper()
	amount, err := money.New(minor, money.VND)
	require.NoError(tb, err)
	return amount
}

func TestNewEntry(t *testing.T) {
	t.Parallel()
	a, b, c := ids.New(), ids.New(), ids.New()
	tests := []struct {
		name      string
		id        uuid.UUID
		kind      string
		reference string
		postings  []ledger.Posting
		wantErr   error
	}{
		{
			name: "balanced", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 101)), ledger.Credit(b, vnd(t, 100)), ledger.Credit(c, vnd(t, 1))},
		},
		{
			name: "unbalanced", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 100)), ledger.Credit(b, vnd(t, 99))},
			wantErr:  ledger.ErrUnbalancedEntry,
		},
		{
			name: "one posting", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 100))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "same account twice", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 100)), ledger.Credit(a, vnd(t, 100))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "zero amount", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 0)), ledger.Credit(b, vnd(t, 0))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "negative amount", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, -5)), ledger.Credit(b, vnd(t, -5))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "debits overflow", id: ids.New(), kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{
				ledger.Debit(a, vnd(t, math.MaxInt64)), ledger.Debit(b, vnd(t, 1)), ledger.Credit(c, vnd(t, 1)),
			},
			wantErr: ledger.ErrInvalidEntry,
		},
		{
			name: "missing id", kind: "transfer", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 1)), ledger.Credit(b, vnd(t, 1))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "bad kind", id: ids.New(), kind: "Transfer!", reference: "t-1",
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 1)), ledger.Credit(b, vnd(t, 1))},
			wantErr:  ledger.ErrInvalidEntry,
		},
		{
			name: "long reference", id: ids.New(), kind: "transfer", reference: strings.Repeat("r", 129),
			postings: []ledger.Posting{ledger.Debit(a, vnd(t, 1)), ledger.Credit(b, vnd(t, 1))},
			wantErr:  ledger.ErrInvalidEntry,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			entry, err := ledger.NewEntry(tt.id, tt.kind, tt.reference, tt.postings...)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.postings, entry.Postings())
		})
	}
}

func TestPosting_Signed(t *testing.T) {
	t.Parallel()
	account := ids.New()

	require.Equal(t, int64(5), ledger.Debit(account, vnd(t, 5)).Signed())
	require.Equal(t, int64(-5), ledger.Credit(account, vnd(t, 5)).Signed())
}
