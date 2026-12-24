package funding

import "errors"

// Errors a bank adapter returns, so funding decides without knowing the bank's wire format.
var (
	// ErrBankUnavailable means no definite answer: the request may or may not have taken effect.
	ErrBankUnavailable = errors.New("bank did not give a definite answer")
	ErrBankRejected    = errors.New("bank refused the request")
	ErrBankNotFound    = errors.New("bank has no such transaction")
)

// BankTransaction is a payout or deposit as the bank reports it.
type BankTransaction struct {
	ID            string
	Type          string
	Reference     string
	Amount        int64
	Currency      string
	Status        string
	FailureReason string
}

// PayoutOrder asks the bank to pay; the idempotency key makes a repeat pay once.
type PayoutOrder struct {
	IdempotencyKey string
	Reference      string
	AccountNumber  string
	Amount         int64
	Currency       string
}
