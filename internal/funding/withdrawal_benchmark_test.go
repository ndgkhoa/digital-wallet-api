package funding_test

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

// BenchmarkWithdraw_ManyWallets holds money from many wallets at once.
func BenchmarkWithdraw_ManyWallets(b *testing.B) {
	const wallets = 32
	f := newFixture(b)
	customers := make([]customer, wallets)
	for i := range customers {
		customers[i] = f.customer(b, fmt.Sprintf("09010%05d", i), 1_000_000_000)
	}
	var next atomic.Int64

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		c := customers[next.Add(1)%wallets]
		for pb.Next() {
			if _, err := f.withdrawals.Withdraw(b.Context(), withdraw(b, c, 1, ids.New().String())); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
