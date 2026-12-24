package limits

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/limits/store"
)

// sent is what a wallet sent in the day and the month that hold a moment.
type sent struct {
	day, month int64
}

// sentWithin sums in the caller's transaction, after its ledger locks.
func sentWithin(ctx context.Context, tx pgx.Tx, walletID uuid.UUID, dayStart, monthStart, monthEnd time.Time) (sent, error) {
	row, err := store.New(tx).SumOutgoing(ctx, store.SumOutgoingParams{
		DayStart: dayStart, WalletID: walletID, MonthStart: monthStart, Until: monthEnd,
	})
	if err != nil {
		return sent{}, fmt.Errorf("sum money sent: %w", err)
	}
	return sent{day: row.Day, month: row.Month}, nil
}
