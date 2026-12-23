package testkit

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

// AuditLog is the real audit log on a test database, for services that must record what they do.
func AuditLog(tb testing.TB, db *postgres.DB, clk clock.Clock) *audit.Log {
	tb.Helper()
	log, err := audit.NewLog(db, clk)
	require.NoError(tb, err)
	return log
}
