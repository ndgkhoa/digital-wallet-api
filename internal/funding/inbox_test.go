package funding_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
)

func callback(eventType, id string) funding.Callback {
	return funding.Callback{BankTransactionID: id, EventType: eventType, Payload: []byte(`{"type":"` + eventType + `","transaction":{"id":"` + id + `"}}`)}
}

func TestInboxRecord_StoresEachCallbackOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	first, err := f.inbox.Record(t.Context(), callback("deposit.received", "DP1"))
	require.NoError(t, err)
	repeat, err := f.inbox.Record(t.Context(), callback("deposit.received", "DP1"))
	require.NoError(t, err)

	require.True(t, first)
	require.False(t, repeat)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM bank_callbacks"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = 'deposit.reported' AND args->>'bank_transaction_id' = 'DP1'"))
}

func TestInboxRecord_SchedulesTheWithdrawalAPayoutNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, w := f.requested(t)
	known := callback("payout.succeeded", "PO1")
	known.Reference = w.Reference()
	unknown := callback("payout.failed", "PO2")
	unknown.Reference = "WDR-AAAAAAAAAA"

	_, err := f.inbox.Record(t.Context(), known)
	require.NoError(t, err)
	stored, err := f.inbox.Record(t.Context(), unknown)
	require.NoError(t, err)

	require.True(t, stored, "a payout we did not send is still kept")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = 'withdrawal.reported' AND args->>'withdrawal_id' = $1", w.ID().String()))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM bank_callbacks"))
}

func TestInboxRecord_KeepsEventsItDoesNotOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	stored, err := f.inbox.Record(t.Context(), callback("account.updated", "AC1"))

	require.NoError(t, err)
	require.True(t, stored)
	require.Zero(t, f.count(t, "SELECT count(*) FROM river_job"))
}

func TestInboxRecord_RejectsMalformedCallbacks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		callback funding.Callback
	}{
		{name: "no transaction", callback: callback("deposit.received", "")},
		{name: "event type with capitals", callback: callback("Deposit.Received", "DP1")},
		{name: "payload not JSON", callback: funding.Callback{BankTransactionID: "DP1", EventType: "deposit.received", Payload: []byte("{")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)

			_, err := f.inbox.Record(t.Context(), tt.callback)

			require.ErrorIs(t, err, funding.ErrInvalidCallback)
			require.Zero(t, f.count(t, "SELECT count(*) FROM bank_callbacks"))
		})
	}
}

func TestInboxRecord_StoresNothingWhenTheJobCannotBeSaved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.database.FailOn(t, "INSERT", "river_job")

	_, err := f.inbox.Record(t.Context(), callback("deposit.received", "DP1"))

	require.ErrorContains(t, err, "injected failure")
	require.Zero(t, f.count(t, "SELECT count(*) FROM bank_callbacks"), "a stored callback without its job would never be confirmed")
}

func TestNewDeposits_Rejects(t *testing.T) {
	t.Parallel()

	_, deposits := funding.NewDeposits(funding.DepositsDeps{})
	_, inbox := funding.NewInbox(funding.InboxDeps{})

	require.ErrorContains(t, deposits, "deposits need")
	require.ErrorContains(t, inbox, "inbox needs")
}
