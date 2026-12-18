package ledger_test

import (
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func BenchmarkService_Post_HotFeeAccount(b *testing.B) {
	const senders = 64
	f := newFixture(b)
	fees, receiver := f.system(b, ledger.FeeRevenue), f.wallet(b, 0)
	accounts := make([]uuid.UUID, senders)
	for i := range accounts {
		accounts[i] = f.wallet(b, 1_000_000_000)
	}
	var next atomic.Int64

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		sender := accounts[next.Add(1)%senders]
		for pb.Next() {
			entry, err := ledger.NewEntry(ids.New(), "transfer", ids.New().String(),
				ledger.Debit(sender, vnd(b, 101)), ledger.Credit(receiver, vnd(b, 100)), ledger.Credit(fees, vnd(b, 1)))
			require.NoError(b, err)
			_, err = f.post(b.Context(), entry)
			require.NoError(b, err)
		}
	})
}
