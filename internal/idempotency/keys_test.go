package idempotency_test

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

const leaseTTL = 30 * time.Second

type fixture struct {
	db    *postgres.DB
	clock *testkit.Clock
	keys  *idempotency.Keys
	user  uuid.UUID
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	db := testkit.Postgres(tb).Connect(tb)
	clk := testkit.NewClock(time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC))
	keys, err := idempotency.NewKeys(db, clk, leaseTTL)
	require.NoError(tb, err)
	var user uuid.UUID
	require.NoError(tb, db.Pool().QueryRow(tb.Context(), `
		INSERT INTO users (phone_number, full_name, password_hash, privacy_policy_version, consented_at)
		VALUES ('+84912345678', $1, '!', $2, now()) RETURNING id`, sample.Get().TestData.CustomerName, sample.Get().PrivacyPolicyVersion).Scan(&user))
	return fixture{db: db, clock: clk, keys: keys, user: user}
}

func (f fixture) request(key, body string) idempotency.Request {
	return idempotency.Request{UserID: f.user, Key: key, Operation: "transfer", Fingerprint: sha256.Sum256([]byte(body))}
}

func (f fixture) finish(tb testing.TB, lease *idempotency.Lease, outcome idempotency.Outcome) error {
	tb.Helper()
	return f.db.InTx(tb.Context(), func(tx pgx.Tx) error { return f.keys.Finish(tb.Context(), tx, *lease, outcome) })
}

// key is made at run time, so no fixed value in the repository looks like a secret.
var key = ids.New().String()

func TestKeys_ReplayTheFirstOutcome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	claim, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	require.NotNil(t, claim.Lease)

	_, err = f.keys.Claim(t.Context(), f.request(key, "a"))
	require.ErrorIs(t, err, idempotency.ErrInProgress)

	result := ids.New()
	require.NoError(t, f.finish(t, claim.Lease, idempotency.Outcome{ResultID: result}))
	replay, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	require.Nil(t, replay.Lease)
	require.Equal(t, &idempotency.Outcome{ResultID: result}, replay.Replay)

	_, err = f.keys.Claim(t.Context(), f.request(key, "b"))
	require.ErrorIs(t, err, idempotency.ErrReused)
}

func TestKeys_StoreAnErrorCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	claim, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	require.NoError(t, f.finish(t, claim.Lease, idempotency.Outcome{ErrorCode: "insufficient_funds"}))

	replay, err := f.keys.Claim(t.Context(), f.request(key, "a"))

	require.NoError(t, err)
	require.Equal(t, "insufficient_funds", replay.Replay.ErrorCode)
	require.ErrorContains(t, f.finish(t, claim.Lease, idempotency.Outcome{}), "either a result ID or an error code")
}

func TestKeys_ReleaseLetsARetryTakeTheKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	claim, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	require.NoError(t, f.keys.Release(t.Context(), *claim.Lease))

	retry, err := f.keys.Claim(t.Context(), f.request(key, "a"))

	require.NoError(t, err)
	require.NotNil(t, retry.Lease)
	_, err = f.keys.Claim(t.Context(), f.request(key, "b"))
	require.ErrorIs(t, err, idempotency.ErrReused)
}

func TestKeys_ExpiredLeaseIsTakenOverAndTheOldOneCannotFinish(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	crashed, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)

	f.clock.Advance(leaseTTL - time.Second)
	_, err = f.keys.Claim(t.Context(), f.request(key, "a"))
	require.ErrorIs(t, err, idempotency.ErrInProgress)

	f.clock.Advance(time.Second)
	takeover, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	require.NotNil(t, takeover.Lease)
	require.ErrorIs(t, f.finish(t, crashed.Lease, idempotency.Outcome{ResultID: ids.New()}), idempotency.ErrLeaseLost)
	require.NoError(t, f.finish(t, takeover.Lease, idempotency.Outcome{ResultID: ids.New()}))
}

func TestKeys_OneOfManyConcurrentClaimsWins(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		leases   int
		inFlight int
	)
	for range 20 {
		wg.Go(func() {
			claim, err := f.keys.Claim(t.Context(), f.request(key, "a"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && claim.Lease != nil:
				leases++
			case errors.Is(err, idempotency.ErrInProgress):
				inFlight++
			}
		})
	}
	wg.Wait()
	require.Equal(t, 1, leases)
	require.Equal(t, 19, inFlight)
}

func TestKeys_SameKeyForAnotherOperationIsReused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	other := f.request(key, "a")
	other.Operation = "withdrawal"

	_, err = f.keys.Claim(t.Context(), other)

	require.ErrorIs(t, err, idempotency.ErrReused)
}

func TestNewKeys_Rejects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, noDatabase := idempotency.NewKeys(nil, f.clock, leaseTTL)
	_, noLease := idempotency.NewKeys(f.db, f.clock, 0)

	require.ErrorContains(t, noDatabase, "need a database")
	require.ErrorContains(t, noLease, "positive lease")
}

func TestKeys_ReportDatabaseFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	claim, err := f.keys.Claim(t.Context(), f.request(key, "a"))
	require.NoError(t, err)
	f.db.Close()

	_, err = f.keys.Claim(t.Context(), f.request(ids.New().String(), "a"))
	require.ErrorContains(t, err, "claim idempotency key")
	require.ErrorContains(t, f.keys.Release(t.Context(), *claim.Lease), "release idempotency key")
}

func TestValidKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		key     string
		wantErr error
	}{
		{name: "uuid", key: ids.New().String()},
		{name: "sixteen characters", key: strings.Repeat("a", 16)},
		{name: "sixty four characters", key: strings.Repeat("Z_9-", 16)},
		{name: "fifteen characters", key: strings.Repeat("a", 15), wantErr: idempotency.ErrInvalidKey},
		{name: "sixty five characters", key: strings.Repeat("a", 65), wantErr: idempotency.ErrInvalidKey},
		{name: "a space", key: "abcdefgh ijklmnop", wantErr: idempotency.ErrInvalidKey},
		{name: "empty", key: "", wantErr: idempotency.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := idempotency.ValidKey(tt.key)

			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
