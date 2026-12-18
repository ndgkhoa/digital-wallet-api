package app

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig_Defaults(t *testing.T) {
	t.Setenv("WALLET_DB_URL", "postgres://wallet_app@localhost/wallet")

	cfg, err := LoadConfig()

	require.NoError(t, err)
	require.Equal(t, "local", cfg.Env)
	require.Equal(t, slog.LevelInfo, cfg.LogLevel)
	require.Equal(t, "Asia/Ho_Chi_Minh", cfg.BusinessTimezone)
	require.Equal(t, ":8080", cfg.HTTP.Addr)
	require.Equal(t, 10*time.Second, cfg.HTTP.RequestTimeout)
	require.Equal(t, int64(64<<10), cfg.HTTP.BodyLimit)
	require.Equal(t, 5*time.Second, cfg.DB.StatementTimeout)
	require.NoError(t, cfg.requireDatabaseURL())
}

func TestLoadConfig_RejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{name: "unknown environment", env: map[string]string{"WALLET_ENV": "prod"}, wantErr: "WALLET_ENV"},
		{name: "unknown time zone", env: map[string]string{"WALLET_BUSINESS_TIMEZONE": "Asia/Saigon_City"}, wantErr: "WALLET_BUSINESS_TIMEZONE"},
		{name: "zero timeout", env: map[string]string{"WALLET_DB_LOCK_TIMEOUT": "0s"}, wantErr: "WALLET_DB_LOCK_TIMEOUT"},
		{
			name:    "request deadline longer than the write timeout",
			env:     map[string]string{"WALLET_HTTP_REQUEST_TIMEOUT": "20s", "WALLET_HTTP_WRITE_TIMEOUT": "15s"},
			wantErr: "WALLET_HTTP_REQUEST_TIMEOUT",
		},
		{name: "unparsable log level", env: map[string]string{"WALLET_LOG_LEVEL": "loud"}, wantErr: "LogLevel"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for key, value := range test.env {
				t.Setenv(key, value)
			}

			_, err := LoadConfig()

			require.ErrorContains(t, err, test.wantErr)
		})
	}
}

func TestConfig_CommandRequirements(t *testing.T) {
	var cfg Config

	require.ErrorContains(t, cfg.requireDatabaseURL(), "WALLET_DB_URL")
	require.ErrorContains(t, cfg.requireMigrateURL(), "WALLET_DB_MIGRATE_URL")
}
