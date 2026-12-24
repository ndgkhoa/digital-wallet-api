// Package funding moves money between wallets and the bank.
package funding

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const (
	Credited DepositStatus = "credited"
	Suspense DepositStatus = "suspense"

	depositEntryKind = "deposit"
	bankDepositType  = "deposit"
	bankReceived     = "received"
	// maxKeptReference is what deposits.reference holds of the text a payer wrote.
	maxKeptReference = 64
)

// ErrNotADeposit is final: the bank denies it, so nothing is credited.
var ErrNotADeposit = errors.New("bank has no received deposit with that ID")

type DepositStatus string

// Deposit is money the bank received, credited to a wallet or to suspense.
type Deposit struct {
	id                uuid.UUID
	bankTransactionID string
	reference         string
	walletID          uuid.UUID
	amount            money.Amount
	status            DepositStatus
	entryID           uuid.UUID
	createdAt         time.Time
}

func (d Deposit) ID() uuid.UUID             { return d.id }
func (d Deposit) BankTransactionID() string { return d.bankTransactionID }
func (d Deposit) Reference() string         { return d.reference }
func (d Deposit) WalletID() uuid.UUID       { return d.walletID }
func (d Deposit) Amount() money.Amount      { return d.amount }
func (d Deposit) Status() DepositStatus     { return d.status }
func (d Deposit) EntryID() uuid.UUID        { return d.entryID }
func (d Deposit) CreatedAt() time.Time      { return d.createdAt }

// BankLookup is the part of the bank client that confirms a callback.
type BankLookup interface {
	Transaction(ctx context.Context, id string) (bank.Transaction, error)
}

type DepositsDeps struct {
	DB      *postgres.DB
	Ledger  *ledger.Service
	Wallets *identity.Wallets
	Bank    BankLookup
	Clock   clock.Clock
}

type Deposits struct {
	deps DepositsDeps
	repo *repository
}

func NewDeposits(deps DepositsDeps) (*Deposits, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Wallets == nil || deps.Bank == nil || deps.Clock == nil {
		return nil, errors.New("deposits need a database, the ledger, wallets, the bank and a clock")
	}
	return &Deposits{deps: deps, repo: newRepository(deps.DB.Pool())}, nil
}

// Reference is what the customer writes on the bank transfer; made on first use.
func (d *Deposits) Reference(ctx context.Context, walletID uuid.UUID) (string, error) {
	if err := d.repo.insertReference(ctx, walletID, ids.Reference("DEP"), d.deps.Clock.Now()); err != nil {
		return "", err
	}
	return d.repo.reference(ctx, walletID)
}

// Confirm asks the bank first, so a forged callback credits nothing.
func (d *Deposits) Confirm(ctx context.Context, bankTransactionID string) (Deposit, error) {
	if done, err := d.repo.depositByBank(ctx, bankTransactionID); !errors.Is(err, errNoDeposit) {
		return done, err
	}
	draft, wallet, err := d.draft(ctx, bankTransactionID)
	if err != nil {
		return Deposit{}, err
	}
	// Read outside the transaction: a second connection inside can starve the pool.
	accounts, err := d.accounts(ctx, draft.amount.Currency(), wallet.AccountID)
	if err != nil {
		return Deposit{}, err
	}
	var done Deposit
	err = d.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		var postErr error
		done, postErr = d.post(ctx, tx, draft, wallet, accounts)
		return postErr
	})
	if errors.Is(err, ledger.ErrDuplicateEntry) {
		return d.repo.depositByBank(ctx, bankTransactionID)
	}
	if err != nil {
		return Deposit{}, fmt.Errorf("confirm deposit %s: %w", bankTransactionID, err)
	}
	return done, nil
}

// draft trusts the bank's record, never the callback's.
func (d *Deposits) draft(ctx context.Context, bankTransactionID string) (Deposit, identity.Wallet, error) {
	t, err := d.deps.Bank.Transaction(ctx, bankTransactionID)
	if errors.Is(err, bank.ErrNotFound) {
		return Deposit{}, identity.Wallet{}, fmt.Errorf("%w: %s", ErrNotADeposit, bankTransactionID)
	}
	if err != nil {
		return Deposit{}, identity.Wallet{}, err
	}
	if t.Type != bankDepositType || t.Status != bankReceived || t.ID != bankTransactionID {
		return Deposit{}, identity.Wallet{}, fmt.Errorf("%w: %s is a %s in status %s", ErrNotADeposit, bankTransactionID, t.Type, t.Status)
	}
	currency, err := money.ParseCurrency(t.Currency)
	if err != nil {
		return Deposit{}, identity.Wallet{}, fmt.Errorf("%w: %w", ErrNotADeposit, err)
	}
	amount, err := money.New(t.Amount, currency)
	if err != nil || !amount.IsPositive() {
		return Deposit{}, identity.Wallet{}, fmt.Errorf("%w: amount %d", ErrNotADeposit, t.Amount)
	}
	reference, found := depositReferenceIn(t.Reference)
	draft := Deposit{
		id: ids.New(), bankTransactionID: t.ID, reference: reference, amount: amount, status: Suspense, createdAt: d.deps.Clock.Now(),
	}
	if !found {
		return draft, identity.Wallet{}, nil
	}
	wallet, err := d.wallet(ctx, reference)
	if err != nil {
		return Deposit{}, identity.Wallet{}, err
	}
	if wallet.ID != uuid.Nil && wallet.Currency == currency {
		draft.status, draft.walletID = Credited, wallet.ID
	}
	return draft, wallet, nil
}

// wallet is empty for no open wallet, which sends the money to suspense.
func (d *Deposits) wallet(ctx context.Context, reference string) (identity.Wallet, error) {
	walletID, err := d.repo.walletByReference(ctx, reference)
	if errors.Is(err, errNoReference) {
		return identity.Wallet{}, nil
	}
	if err != nil {
		return identity.Wallet{}, err
	}
	wallet, err := d.deps.Wallets.Find(ctx, walletID)
	if errors.Is(err, identity.ErrWalletNotFound) {
		return identity.Wallet{}, nil
	}
	return wallet, err
}

type systemAccounts struct {
	settlement uuid.UUID
	suspense   uuid.UUID
}

// accounts picks the wallet's settlement shard, or the first with no wallet.
func (d *Deposits) accounts(ctx context.Context, currency money.Currency, walletAccount uuid.UUID) (systemAccounts, error) {
	settlement, err := d.deps.Ledger.SystemAccountID(ctx, ledger.Shard(ledger.BankSettlement, walletAccount), currency)
	if err != nil {
		return systemAccounts{}, err
	}
	suspense, err := d.deps.Ledger.SystemAccountID(ctx, ledger.Suspense, currency)
	if err != nil {
		return systemAccounts{}, err
	}
	return systemAccounts{settlement: settlement, suspense: suspense}, nil
}

// post rechecks the wallet under its lock: one frozen meanwhile gets suspense.
func (d *Deposits) post(ctx context.Context, tx pgx.Tx, deposit Deposit, wallet identity.Wallet, accounts systemAccounts) (Deposit, error) {
	credit := accounts.suspense
	if deposit.status == Credited {
		if _, err := d.deps.Ledger.LockAccounts(ctx, tx, accounts.settlement, wallet.AccountID); err != nil {
			return Deposit{}, err
		}
		statuses, err := d.deps.Wallets.Statuses(ctx, tx, wallet.ID)
		if err != nil {
			return Deposit{}, err
		}
		if statuses[wallet.ID] == identity.WalletActive {
			credit = wallet.AccountID
		} else {
			deposit.status, deposit.walletID = Suspense, uuid.Nil
		}
	}
	entry, err := ledger.NewEntry(ids.New(), depositEntryKind, deposit.bankTransactionID,
		ledger.Debit(accounts.settlement, deposit.amount), ledger.Credit(credit, deposit.amount))
	if err != nil {
		return Deposit{}, err
	}
	posted, err := d.deps.Ledger.Post(ctx, tx, entry)
	if err != nil {
		return Deposit{}, err
	}
	deposit.entryID = posted.ID()
	return deposit, d.repo.WithTx(tx).insertDeposit(ctx, deposit)
}

// depositReferencePattern finds a deposit reference as banks pass on what the payer wrote: in any case, with the
// dash kept, dropped or turned into a space, among other words.
var depositReferencePattern = regexp.MustCompile(`(?i)\bDEP[- ]?([A-Z2-7]{10})\b`)

// depositReferenceIn returns the one reference in text, written as DEP-XXXXXXXXXX. With none, or two different
// ones, it returns what the payer wrote, cut to what a deposit keeps, and false: the money goes to suspense.
func depositReferenceIn(text string) (string, bool) {
	found := ""
	for _, m := range depositReferencePattern.FindAllStringSubmatch(text, -1) {
		reference := "DEP-" + strings.ToUpper(m[1])
		if found != "" && reference != found {
			return keptText(text), false
		}
		found = reference
	}
	if found == "" {
		return keptText(text), false
	}
	return found, true
}

func keptText(text string) string {
	runes := []rune(strings.TrimSpace(text))
	return string(runes[:min(len(runes), maxKeptReference)])
}
