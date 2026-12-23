// Package ledger records money as balanced, append-only journal entries.
package ledger

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	Asset     AccountType = "asset"
	Liability AccountType = "liability"
	Revenue   AccountType = "revenue"
	Expense   AccountType = "expense"
)

const (
	// BankSettlement, WithdrawalsInFlight and Holds are sharded; post to Shard(account, key).
	BankSettlement      SystemAccount = "bank_settlement"
	DepositsInFlight    SystemAccount = "deposits_in_flight"
	WithdrawalsInFlight SystemAccount = "withdrawals_in_flight"
	Holds               SystemAccount = "holds"
	Suspense            SystemAccount = "suspense"
	// ReconciliationAdjustments takes corrections that are no one's money, such as a bank's fee.
	ReconciliationAdjustments SystemAccount = "reconciliation_adjustments"
)

// Shards spreads a hot system account, so postings do not queue on one lock.
const Shards = 16

const feeRevenue SystemAccount = "fee_revenue"

type AccountType string

type SystemAccount string

type OpenAccountCommand struct {
	Type          AccountType
	Currency      money.Currency
	AllowNegative bool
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

// FeeRevenue picks a key's fee account; fee revenue is the sum of all shards.
func FeeRevenue(key uuid.UUID) SystemAccount {
	return Shard(feeRevenue, key)
}

// FeeRevenueAccounts lists every fee account, for reports that need the total.
func FeeRevenueAccounts() []SystemAccount {
	return ShardsOf(feeRevenue)
}

// Shard picks a row by the key's last byte, so a key always gets the same one.
func Shard(base SystemAccount, key uuid.UUID) SystemAccount {
	return SystemAccount(fmt.Sprintf("%s_%02d", base, ShardOf(key)))
}

// ShardOf is the shard, from 0 to Shards-1, that a key always maps to.
func ShardOf(key uuid.UUID) int {
	return int(key[15]) % Shards
}

// ShardsOf lists every row of a sharded account; its balance is their sum.
func ShardsOf(base SystemAccount) []SystemAccount {
	codes := make([]SystemAccount, Shards)
	for i := range codes {
		codes[i] = SystemAccount(fmt.Sprintf("%s_%02d", base, i))
	}
	return codes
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

func (a *Account) ID() uuid.UUID            { return a.id }
func (a *Account) Code() SystemAccount      { return a.code }
func (a *Account) Type() AccountType        { return a.accountType }
func (a *Account) Currency() money.Currency { return a.debits.Currency() }
func (a *Account) AllowsNegative() bool     { return a.allowNegative }
func (a *Account) Debits() money.Amount     { return a.debits }
func (a *Account) Credits() money.Amount    { return a.credits }
func (a *Account) Version() int64           { return a.version }

// Balance is signed in the account's normal direction.
func (a *Account) Balance() (money.Amount, error) {
	if a.accountType.debitNormal() {
		return a.debits.Sub(a.credits)
	}
	return a.credits.Sub(a.debits)
}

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
