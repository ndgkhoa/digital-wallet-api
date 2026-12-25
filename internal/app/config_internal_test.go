package app

import (
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

func TestLoadConfig_Defaults(t *testing.T) {
	t.Setenv("WALLET_DB_URL", "postgres://wallet_app@localhost/wallet")
	t.Setenv("WALLET_REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("WALLET_BANK_URL", "http://127.0.0.1:1")
	t.Setenv("WALLET_BANK_CALLBACK_SECRET", "bank-callback-secret-0123456789ab")
	t.Setenv("WALLET_BANK_ACCOUNT_KEYS", "a1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID", "a1")
	t.Setenv("WALLET_BANK_ACCOUNT_LOOKUP_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_KEYS", "w1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("WALLET_WEBHOOK_SECRET_ACTIVE_KEY_ID", "w1")
	t.Setenv("WALLET_AUTH_SIGNING_KEYS", "k1:"+testSeed+",k0:"+testSeed)
	t.Setenv("WALLET_AUTH_ACTIVE_KEY_ID", "k1")
	t.Setenv("WALLET_AUTH_PIN_KEYS", "p1:"+testSeed)
	t.Setenv("WALLET_AUTH_PIN_ACTIVE_KEY_ID", "p1")

	cfg, err := LoadConfig()

	require.NoError(t, err)
	require.Equal(t, EnvLocal, cfg.Env)
	require.Equal(t, slog.LevelInfo, cfg.LogLevel)
	require.Equal(t, "Asia/Ho_Chi_Minh", cfg.BusinessTimezone)
	require.Equal(t, ":8080", cfg.HTTP.Addr)
	require.Equal(t, 10*time.Second, cfg.HTTP.RequestTimeout)
	require.Equal(t, int64(64<<10), cfg.HTTP.BodyLimit)
	require.Equal(t, 5*time.Second, cfg.DB.StatementTimeout)
	require.Equal(t, 500*time.Millisecond, cfg.Redis.ReadTimeout)
	require.Equal(t, 15*time.Minute, cfg.Auth.AccessTokenTTL)
	require.Equal(t, 30*24*time.Hour, cfg.Auth.SessionTTL)
	require.Equal(t, "2026-01", cfg.PrivacyPolicy)
	require.Equal(t, int64(100_000_000), cfg.Money.Limits.Monthly)
	require.Equal(t, 30*time.Second, cfg.Money.IdempotencyLease)
	fees, err := cfg.Money.fees()
	require.NoError(t, err)
	require.Equal(t, transfer.FlatFee{}, fees)
	require.NoError(t, cfg.requireServeSettings())
	keys, err := cfg.Auth.signingKeys()
	require.NoError(t, err)
	require.Len(t, keys, 2)
}

const testSeed = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			_, err := LoadConfig()

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestConfig_CommandRequirements(t *testing.T) {
	var cfg Config

	err := cfg.requireServeSettings()
	require.ErrorContains(t, err, "WALLET_DB_URL")
	require.ErrorContains(t, err, "WALLET_REDIS_URL")
	require.ErrorContains(t, err, "WALLET_AUTH_ACTIVE_KEY_ID")
	require.ErrorContains(t, err, "WALLET_AUTH_PIN_ACTIVE_KEY_ID")

	cfg.Auth = AuthConfig{SigningKeys: map[string]string{"k1": "c2hvcnQ="}, ActiveKeyID: "k1"}
	require.ErrorContains(t, cfg.requireServeSettings(), `key "k1"`)

	cfg = Config{Env: "production", DB: DBConfig{URL: "postgres://x"}, Redis: RedisConfig{URL: "redis://x"}}
	cfg.Auth = AuthConfig{
		SigningKeys: map[string]string{"local-1": testSeed}, ActiveKeyID: "local-1",
		PINKeys: map[string]string{"local-1": testSeed}, PINActiveKeyID: "local-1",
	}
	cfg.Bank = BankConfig{
		AccountKeys: map[string]string{"local-1": testSeed}, AccountActiveKeyID: "local-1", AccountLookupKey: testSeed,
		URL: "http://bank", CallbackSecret: "local-bank-callback-secret-000000",
	}
	err = cfg.requireServeSettings()
	require.ErrorContains(t, err, `WALLET_AUTH_SIGNING_KEYS key "local-1" is the local development key`)
	require.ErrorContains(t, err, `WALLET_AUTH_PIN_KEYS key "local-1" is the local development key`)
	require.ErrorContains(t, err, `WALLET_BANK_ACCOUNT_KEYS key "local-1" is the local development key`)
	require.ErrorContains(t, err, "WALLET_BANK_ACCOUNT_LOOKUP_KEY is the local development key")
	require.ErrorContains(t, err, "WALLET_BANK_CALLBACK_SECRET is the local development secret")
	require.ErrorContains(t, cfg.requireMigrateURL(), "WALLET_DB_MIGRATE_URL")
}

func TestMoneyConfig_Validate(t *testing.T) {
	t.Parallel()
	valid := MoneyConfig{
		MaxAmount: 1_000_000, IdempotencyLease: 30 * time.Second,
		TransferFee: FeeConfig{BasisPoints: 50, Min: 1_000, Max: 10_000},
		Limits:      LimitsConfig{PerTransfer: 10, Daily: 20, Monthly: 30},
	}
	require.NoError(t, valid.validate(10*time.Second))

	tests := []struct {
		name    string
		change  func(*MoneyConfig)
		wantErr string
	}{
		{name: "max amount", change: func(m *MoneyConfig) { m.MaxAmount = 0 }, wantErr: "WALLET_MAX_AMOUNT"},
		{name: "short lease", change: func(m *MoneyConfig) { m.IdempotencyLease = 10 * time.Second }, wantErr: "WALLET_IDEMPOTENCY_LEASE"},
		{name: "flat and bps", change: func(m *MoneyConfig) { m.TransferFee.Flat = 1 }, wantErr: "WALLET_TRANSFER_FEE_"},
		{name: "limits order", change: func(m *MoneyConfig) { m.Limits.Daily = 5 }, wantErr: "WALLET_LIMIT_"},
		{name: "zero transfer", change: func(m *MoneyConfig) { m.Limits.PerTransfer = 0 }, wantErr: "WALLET_LIMIT_"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid
			tt.change(&cfg)

			err := cfg.validate(10 * time.Second)

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestConfigurationDocs_ListEveryVariable(t *testing.T) {
	t.Parallel()
	docs, err := os.ReadFile("../../docs/configuration.md")
	require.NoError(t, err)
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, prefix string) {
		for field := range typ.Fields() {
			if nested, ok := field.Tag.Lookup("envPrefix"); ok {
				walk(field.Type, prefix+nested)
				continue
			}
			if name, ok := field.Tag.Lookup("env"); ok {
				require.Contains(t, string(docs), "`"+prefix+name+"`", "docs/configuration.md misses %s", prefix+name)
			}
		}
	}
	walk(reflect.TypeFor[Config](), "")
}

func TestBankConfig_AccountKeys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		bank    BankConfig
		wantErr string
	}{
		{name: "no active key", bank: BankConfig{AccountActiveKeyID: "a1"}, wantErr: "must contain WALLET_BANK_ACCOUNT_ACTIVE_KEY_ID"},
		{name: "short key", bank: BankConfig{AccountKeys: map[string]string{"a1": "c2hvcnQ="}, AccountActiveKeyID: "a1"}, wantErr: `key "a1"`},
		{name: "no lookup key", bank: BankConfig{AccountKeys: map[string]string{"a1": testSeed}, AccountActiveKeyID: "a1"}, wantErr: "WALLET_BANK_ACCOUNT_LOOKUP_KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.bank.requireAccountKeys("local")

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestWebhookConfig_Keyring(t *testing.T) {
	t.Parallel()
	zero := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	tests := []struct {
		name    string
		cfg     WebhookConfig
		env     Environment
		wantErr string
	}{
		{name: "the local key locally", cfg: WebhookConfig{SecretKeys: map[string]string{"w1": zero}, SecretActiveKeyID: "w1"}, env: "local"},
		{name: "the local key in production", cfg: WebhookConfig{SecretKeys: map[string]string{"w1": zero}, SecretActiveKeyID: "w1"}, env: "production", wantErr: "local development key"},
		{name: "private networks in staging", cfg: WebhookConfig{SecretKeys: map[string]string{"w1": testSeed}, SecretActiveKeyID: "w1", AllowPrivateNetworks: true}, env: "staging", wantErr: "local and test only"},
		{name: "no active key", cfg: WebhookConfig{SecretKeys: map[string]string{"w1": testSeed}, SecretActiveKeyID: "w2"}, env: "local", wantErr: "SECRET_ACTIVE_KEY_ID"},
		{name: "a short key", cfg: WebhookConfig{SecretKeys: map[string]string{"w1": "c2hvcnQ="}, SecretActiveKeyID: "w1"}, env: "local", wantErr: "32 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := tt.cfg.keyring(tt.env)

			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestSampleData_UsesTheDefaultPrivacyPolicy(t *testing.T) {
	t.Parallel()
	field, ok := reflect.TypeFor[Config]().FieldByName("PrivacyPolicy")
	require.True(t, ok)

	require.Equal(t, field.Tag.Get("envDefault"), sample.Get().PrivacyPolicyVersion,
		"internal/sample/data.json must name the privacy policy the service accepts by default")
}
