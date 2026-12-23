package ledger_test

import (
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func BenchmarkService_Post_HotFeeAccount(b *testing.B) {
	const senders = 64
	f := newFixture(b)
	fees, receiver := f.system(b, ledger.FeeRevenueAccounts()[0]), f.wallet(b, 0)
	accounts := make([]uuid.UUID, senders)
	for i := range accounts {
		accounts[i] = f.wallet(b, 1_000_000_000)
	}
	debit, credit, fee := vnd(b, 101), vnd(b, 100), vnd(b, 1)
	var next atomic.Int64

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		sender := accounts[next.Add(1)%senders]
		for pb.Next() {
			entry, err := ledger.NewEntry(ids.New(), "transfer", ids.New().String(),
				ledger.Debit(sender, debit), ledger.Credit(receiver, credit), ledger.Credit(fees, fee))
			if err == nil {
				_, err = f.post(b.Context(), entry)
			}
			if err != nil {
				b.Error(err)
				return
			}
		}
	})
}
