package audit_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/testkit"
)

const insufficientPrivilege = "42501"

var now = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

type fixture struct {
	database testkit.Database
	db       *postgres.DB
	log      *audit.Log
}

func newFixture(tb testing.TB) fixture {
	tb.Helper()
	database := testkit.Postgres(tb)
	db := database.Connect(tb)
	log, err := audit.NewLog(db, testkit.NewClock(now))
	require.NoError(tb, err)
	return fixture{database: database, db: db, log: log}
}

// operator adds a staff user straight to the table; the audit log only needs the ID to exist.
func (f fixture) operator(tb testing.TB) uuid.UUID {
	tb.Helper()
	id := ids.New()
	_, err := f.db.Pool().Exec(tb.Context(), `INSERT INTO users (id, phone_number, full_name, password_hash, role, privacy_policy_version, consented_at)
		VALUES ($1, '+84900000001', $2, 'x', 'operator', $3, now())`, id, sample.Get().TestData.StaffName, sample.Get().PrivacyPolicyVersion)
	require.NoError(tb, err)
	return id
}

func (f fixture) write(tb testing.TB, r audit.Record) error {
	tb.Helper()
	return f.db.InTx(tb.Context(), func(tx pgx.Tx) error { return f.log.Write(tb.Context(), tx, r) })
}

func TestLog_Write(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	actor, subject := f.operator(t), ids.New()

	err := f.write(t, audit.Record{ActorID: actor, Action: "settlement_break.assigned", SubjectID: subject, Details: map[string]string{"assignee_id": actor.String()}})
	require.NoError(t, err)
	require.NoError(t, f.write(t, audit.Record{Action: "settlement_break.cleared", SubjectID: subject}))

	got, err := f.log.Of(t.Context(), subject)
	require.NoError(t, err)
	require.Equal(t, []audit.Record{
		{ActorID: actor, Action: "settlement_break.assigned", SubjectID: subject, Details: map[string]string{"assignee_id": actor.String()}, At: now},
		{Action: "settlement_break.cleared", SubjectID: subject, Details: map[string]string{}, At: now},
	}, got)
}

func TestLog_WritesWhereTheRequestCameFrom(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	subject := ids.New()
	ctx := audit.WithOrigin(t.Context(), audit.Origin{ClientIP: netip.MustParseAddr("203.0.113.7"), UserAgent: strings.Repeat("é", 300)})

	err := f.log.WriteAlone(ctx, f.db, audit.Record{Action: "user.login_failed", SubjectID: subject})

	require.NoError(t, err)
	got, err := f.log.Of(t.Context(), subject)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, netip.MustParseAddr("203.0.113.7"), got[0].Origin.ClientIP)
	require.Equal(t, strings.Repeat("é", 256), got[0].Origin.UserAgent, "cut at 512 bytes, never inside a character")
}

func TestLog_RollsBackWithTheAction(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	subject, failed := ids.New(), errors.New("the action failed")

	err := f.db.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := f.log.Write(t.Context(), tx, audit.Record{Action: "settlement_break.resolved", SubjectID: subject}); err != nil {
			return err
		}
		return failed
	})

	require.ErrorIs(t, err, failed)
	got, err := f.log.Of(t.Context(), subject)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestLog_RefusesAnInvalidRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tests := []struct {
		name   string
		record audit.Record
	}{
		{name: "an action without a domain", record: audit.Record{Action: "assigned", SubjectID: ids.New()}},
		{name: "an action in capitals", record: audit.Record{Action: "Break.Assigned", SubjectID: ids.New()}},
		{name: "no subject", record: audit.Record{Action: "settlement_break.assigned"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := f.write(t, tt.record)

			require.ErrorIs(t, err, audit.ErrInvalidRecord)
		})
	}
}

func TestLog_AppCannotChangeARecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	subject := ids.New()
	require.NoError(t, f.write(t, audit.Record{Action: "settlement_break.resolved", SubjectID: subject}))
	app, err := pgx.Connect(t.Context(), f.database.AppURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = app.Close(context.WithoutCancel(t.Context())) })
	tests := []struct {
		name string
		sql  string
	}{
		{name: "update", sql: "UPDATE audit_records SET action = 'settlement_break.cleared' WHERE subject_id = $1"},
		{name: "delete", sql: "DELETE FROM audit_records WHERE subject_id = $1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := app.Exec(t.Context(), tt.sql, subject)

			pgErr, ok := errors.AsType[*pgconn.PgError](err)
			require.True(t, ok, "%v", err)
			require.Equal(t, insufficientPrivilege, pgErr.Code)
		})
	}
}

func TestNewLog_Rejects(t *testing.T) {
	t.Parallel()

	_, err := audit.NewLog(nil, testkit.NewClock(now))

	require.ErrorContains(t, err, "database and a clock")
}
