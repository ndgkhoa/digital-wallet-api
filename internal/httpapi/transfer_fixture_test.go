package httpapi

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/jobs"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

const testPIN = "482917"

func newTransfersForTest(t *testing.T, db *postgres.DB, ledgerService *ledger.Service, identityService *identity.Service, clk *testkit.Clock) *transfer.Service {
	t.Helper()
	keys, err := idempotency.NewKeys(db, clk, 30*time.Second)
	require.NoError(t, err)
	calendar, err := clock.NewCalendar("Asia/Ho_Chi_Minh")
	require.NoError(t, err)
	riverClient, err := jobs.NewClient(db.Pool(), slog.New(slog.DiscardHandler), jobs.Config{})
	require.NoError(t, err)
	transfers, err := transfer.NewService(
		transfer.Config{
			Fees:      transfer.PercentageFee{BasisPoints: 50, Min: 1_000, Max: 10_000},
			Limits:    transfer.Limits{PerTransfer: 20_000_000, Daily: 50_000_000, Monthly: 100_000_000},
			MaxAmount: 1_000_000_000_000,
			Calendar:  calendar,
		},
		transfer.Deps{DB: db, Ledger: ledgerService, Identity: identityService, Keys: keys, Events: jobs.NewEvents(riverClient), Clock: clk},
	)
	require.NoError(t, err)
	return transfers
}

type customer struct {
	token     string
	walletID  string
	accountID uuid.UUID
}

// customer registers, logs in, sets the PIN and deposits balance.
func (a api) customer(t *testing.T, phone string, balance int64) customer {
	t.Helper()
	a.register(t, phone)
	token := a.login(t, phone)["access_token"].(string)
	response := a.do(t, call{method: http.MethodPut, path: "/v1/me/pin", token: token, body: map[string]string{"password": testPassword, "pin": testPIN}})
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	me := decode[map[string]any](t, a.do(t, call{method: http.MethodGet, path: "/v1/me", token: token}))
	walletID := me["wallet_id"].(string)
	var accountID uuid.UUID
	require.NoError(t, a.db.Pool().QueryRow(t.Context(), "SELECT account_id FROM wallets WHERE id = $1", walletID).Scan(&accountID))
	if balance > 0 {
		bank, err := a.ledger.SystemAccount(t.Context(), ledger.BankSettlement, money.VND)
		require.NoError(t, err)
		amount, err := money.New(balance, money.VND)
		require.NoError(t, err)
		entry, err := ledger.NewEntry(ids.New(), "deposit", ids.New().String(), ledger.Debit(bank.ID(), amount), ledger.Credit(accountID, amount))
		require.NoError(t, err)
		require.NoError(t, a.db.InTx(t.Context(), func(tx pgx.Tx) error {
			_, err := a.ledger.Post(t.Context(), tx, entry)
			return err
		}))
	}
	return customer{token: token, walletID: walletID, accountID: accountID}
}

func transferCall(from customer, toPhone, amount, key string) call {
	return call{
		method: http.MethodPost, path: "/v1/transfers", token: from.token,
		headers: map[string]string{"Idempotency-Key": key, "Transaction-PIN": testPIN},
		body:    map[string]any{"recipient": map[string]string{"phone_number": toPhone}, "amount": amount, "currency": "VND", "note": "Tiền cơm"},
	}
}
