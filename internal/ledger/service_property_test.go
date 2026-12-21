package ledger_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestService_Post_Invariants(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fees := f.system(t, ledger.FeeRevenueAccounts()[0])

	rapid.Check(t, func(rt *rapid.T) {
		model := map[uuid.UUID]int64{fees: f.balance(rt, fees)}
		accounts := []uuid.UUID{fees}
		for range rapid.IntRange(2, 4).Draw(rt, "wallets") {
			opening := rapid.Int64Range(0, 1_000).Draw(rt, "opening")
			wallet := f.wallet(rt, opening)
			model[wallet] = opening
			accounts = append(accounts, wallet)
		}

		for range rapid.IntRange(1, 10).Draw(rt, "entries") {
			picked := rapid.SliceOfNDistinct(rapid.SampledFrom(accounts), 2, len(accounts), rapid.ID).Draw(rt, "accounts")
			parts := make([]int64, len(picked)-1)
			var total int64
			for i := range parts {
				parts[i] = rapid.Int64Range(1, 500).Draw(rt, "part")
				total += parts[i]
			}
			postings := []ledger.Posting{ledger.Debit(picked[0], vnd(rt, total))}
			for i, account := range picked[1:] {
				postings = append(postings, ledger.Credit(account, vnd(rt, parts[i])))
			}
			entry, err := ledger.NewEntry(ids.New(), "transfer", ids.New().String(), postings...)
			require.NoError(rt, err)

			_, err = f.post(rt.Context(), entry)

			if picked[0] != fees && model[picked[0]] < total {
				require.ErrorIs(rt, err, ledger.ErrInsufficientFunds)
				continue
			}
			require.NoError(rt, err)
			model[picked[0]] -= total
			for i, account := range picked[1:] {
				model[account] += parts[i]
			}
		}

		for account, want := range model {
			require.Equal(rt, want, f.balance(rt, account), "account %s", account)
		}
		f.requireConsistent(rt)
	})
}
