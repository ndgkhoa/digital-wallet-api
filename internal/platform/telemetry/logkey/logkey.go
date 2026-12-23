// Package logkey names log attributes, following OpenTelemetry where it has a name.
package logkey

const (
	Service = "service"
	Version = "version"
	Env     = "env"

	RequestID = "request_id"
	TraceID   = "trace_id"
	SpanID    = "span_id"

	HTTPMethod = "http.request.method"
	HTTPRoute  = "http.route"
	HTTPStatus = "http.response.status_code"
	ClientIP   = "client_ip"

	RPCMethod     = "rpc.method"
	RPCStatus     = "rpc.grpc.status_code"
	ClientService = "client_service"
	DurationMS    = "duration_ms"

	JobKind     = "job.kind"
	JobID       = "job.id"
	JobAttempt  = "job.attempt"
	Outcome     = "outcome"
	Concurrency = "concurrency"
	Breaker     = "breaker"
	From        = "from"
	To          = "to"
	Attempt     = "attempt"

	Error     = "error"
	ErrorType = "error.type"
	Stack     = "stack"

	Addr             = "addr"
	MigrationVersion = "migration_version"
	Level            = "level"
	Check            = "check"
	Server           = "server"
	AdminAddr        = "admin_addr"
	BusinessTimezone = "business_timezone"
	TracingEnabled   = "tracing_enabled"
	RateLimitRule    = "rate_limit.rule"
	Role             = "role"
	PhoneNumber      = "phone_number"

	BusinessDate = "business_date"
	Matched      = "matched"
	Breaks       = "breaks"
	Opened       = "opened"
	Changed      = "changed"
	Cleared      = "cleared"

	MismatchedAccounts = "mismatched_accounts"
	UnbalancedEntries  = "unbalanced_entries"

	TransferKeysWithoutTransfer     = "transfer_keys_without_transfer"
	TransfersWithoutKey             = "transfers_without_key"
	WithdrawalKeysWithoutWithdrawal = "withdrawal_keys_without_withdrawal"
	WithdrawalsWithoutKey           = "withdrawals_without_key"
	BankTotals                      = "bank_totals"
)
