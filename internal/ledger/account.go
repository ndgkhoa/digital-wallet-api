// Package ledger records every movement of money as balanced, append-only journal entries.
package ledger

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

type AccountType string

const (
	Asset     AccountType = "asset"
	Liability AccountType = "liability"
	Revenue   AccountType = "revenue"
	Expense   AccountType = "expense"
)

func (t AccountType) valid() bool {
	switch t {
	case Asset, Liability, Revenue, Expense:
		return true
	default:
		return false
	}
}

func (t AccountType) debitNormal() bool {
	return t == Asset || t == Expense
}

type SystemAccount string

const (
	BankSettlement      SystemAccount = "bank_settlement"
	DepositsInFlight    SystemAccount = "deposits_in_flight"
	WithdrawalsInFlight SystemAccount = "withdrawals_in_flight"
	Holds               SystemAccount = "holds"
	Suspense            SystemAccount = "suspense"
)

// FeeRevenueShards spreads fee credits over sixteen accounts, so transfers do not all queue on one row lock.
const FeeRevenueShards = 16

// FeeRevenue names the fee account for a key; the same key always gets the same account. Fee revenue is the sum of all shards.
func FeeRevenue(key uuid.UUID) SystemAccount {
	return SystemAccount(fmt.Sprintf("fee_revenue_%02d", int(key[15])%FeeRevenueShards))
}

// FeeRevenueAccounts lists every fee account, for reports that need the total.
func FeeRevenueAccounts() []SystemAccount {
	codes := make([]SystemAccount, FeeRevenueShards)
	for i := range codes {
		codes[i] = SystemAccount(fmt.Sprintf("fee_revenue_%02d", i))
	}
	return codes
}

type OpenAccountCommand struct {
	Type          AccountType
	Currency      money.Currency
	AllowNegative bool
}

func (c OpenAccountCommand) Validate() error {
	if !c.Type.valid() {
		return fmt.Errorf("%w: type %q", ErrInvalidAccount, c.Type)
	}
	if _, err := money.ParseCurrency(string(c.Currency)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAccount, err)
	}
	return nil
}

type Account struct {
	id            uuid.UUID
	code          SystemAccount
	accountType   AccountType
	allowNegative bool
	debits        money.Amount
	credits       money.Amount
	version       int64
}

func (a *Account) ID() uuid.UUID            { return a.id }
func (a *Account) Code() SystemAccount      { return a.code }
func (a *Account) Type() AccountType        { return a.accountType }
func (a *Account) Currency() money.Currency { return a.debits.Currency() }
func (a *Account) AllowsNegative() bool     { return a.allowNegative }
func (a *Account) Debits() money.Amount     { return a.debits }
func (a *Account) Credits() money.Amount    { return a.credits }
func (a *Account) Version() int64           { return a.version }

// Balance is signed in the account's normal direction: a wallet's balance is its credits minus debits.
func (a *Account) Balance() (money.Amount, error) {
	if a.accountType.debitNormal() {
		return a.debits.Sub(a.credits)
	}
	return a.credits.Sub(a.debits)
}

func (a *Account) apply(p Posting) error {
	if p.amount.Currency() != a.Currency() {
		return fmt.Errorf("account %s: %w", a.id, money.ErrCurrencyMismatch)
	}
	var err error
	if p.debit {
		a.debits, err = a.debits.Add(p.amount)
	} else {
		a.credits, err = a.credits.Add(p.amount)
	}
	if err != nil {
		return fmt.Errorf("account %s: %w", a.id, err)
	}
	balance, err := a.Balance()
	if err != nil {
		return fmt.Errorf("account %s: %w", a.id, err)
	}
	if balance.IsNegative() && !a.allowNegative {
		return fmt.Errorf("account %s: %w", a.id, ErrInsufficientFunds)
	}
	a.version++
	return nil
}
