// Package banksim is a bank for tests and local runs: slow, silent or repeating when asked to be.
package banksim

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

const (
	StatusProcessing = "processing"
	StatusSucceeded  = "succeeded"
	StatusFailed     = "failed"
	StatusReceived   = "received"
)

var ErrNotFound = errors.New("not found")

// Transaction is one payout or deposit as the bank records it.
type Transaction struct {
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	Reference     string    `json:"reference"`
	AccountNumber string    `json:"account_number,omitempty"`
	Amount        int64     `json:"amount"`
	Currency      string    `json:"currency"`
	Status        string    `json:"status"`
	FailureReason string    `json:"failure_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	SettledOn     string    `json:"settled_on,omitempty"`
}

// Bank keeps transactions in memory; it is a simulator, so a restart forgets them.
type Bank struct {
	mu          sync.Mutex
	clock       clock.Clock
	location    *time.Location
	byID        map[string]*Transaction
	byReference map[string]*Transaction
	byKey       map[string]*Transaction
	faults      map[string]Faults
}

func New(clk clock.Clock, location *time.Location) *Bank {
	return &Bank{
		clock: clk, location: location,
		byID: map[string]*Transaction{}, byReference: map[string]*Transaction{}, byKey: map[string]*Transaction{},
		faults: map[string]Faults{},
	}
}

// Payout records a payout once per idempotency key; a repeat returns the first and false.
func (b *Bank) Payout(key, reference, accountNumber string, amount int64, currency string, faults Faults) (Transaction, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if existing, ok := b.byKey[key]; ok {
		return *existing, false
	}
	t := &Transaction{
		ID: "PO" + compact(ids.New()), Type: "payout", Reference: reference, AccountNumber: accountNumber,
		Amount: amount, Currency: currency, Status: StatusProcessing, CreatedAt: b.clock.Now(),
	}
	b.byID[t.ID], b.byReference[reference], b.byKey[key] = t, t, t
	b.faults[t.ID] = faults
	return *t, true
}

// Deposit records money that arrived for a payment reference, with the faults asked for.
func (b *Bank) Deposit(reference string, amount int64, currency string, faults Faults) Transaction {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	t := &Transaction{
		ID: "DP" + compact(ids.New()), Type: "deposit", Reference: reference, Amount: amount + oneIf(faults.WrongAmount), Currency: currency,
		Status: StatusReceived, CreatedAt: now, SettledOn: b.settledOn(faults),
	}
	b.byID[t.ID], b.faults[t.ID] = t, faults
	return *t
}

// Settle ends a processing payout with the faults it was sent with, and those given here.
func (b *Bank) Settle(id string, faults Faults) (Transaction, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.byID[id]
	if !ok {
		return Transaction{}, fmt.Errorf("payout %s: %w", id, ErrNotFound)
	}
	if t.Status == StatusProcessing {
		faults = faults.merge(b.faults[id])
		b.faults[id] = faults
		t.Status, t.SettledOn = StatusSucceeded, b.settledOn(faults)
		t.Amount += oneIf(faults.WrongAmount)
		if faults.Reject {
			t.Status, t.FailureReason, t.SettledOn = StatusFailed, "account_closed", ""
		}
	}
	return *t, nil
}

func (b *Bank) ByID(id string) (Transaction, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t, ok := b.byID[id]; ok {
		return *t, nil
	}
	return Transaction{}, fmt.Errorf("transaction %s: %w", id, ErrNotFound)
}

func (b *Bank) ByReference(reference string) (Transaction, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t, ok := b.byReference[reference]; ok {
		return *t, nil
	}
	return Transaction{}, fmt.Errorf("payout %s: %w", reference, ErrNotFound)
}

// Totals is what the bank moved: every deposit it received and every payout it paid, in minor units.
type Totals struct {
	Deposited int64 `json:"deposited"`
	PaidOut   int64 `json:"paid_out"`
}

// Totals sums everything the bank recorded, for an invariant checker to compare with the wallet's books.
func (b *Bank) Totals() Totals {
	b.mu.Lock()
	defer b.mu.Unlock()
	var t Totals
	for _, tx := range b.byID {
		switch {
		case tx.Type == "deposit":
			t.Deposited += tx.Amount
		case tx.Type == "payout" && tx.Status == StatusSucceeded:
			t.PaidOut += tx.Amount
		}
	}
	return t
}

// Settled lists the daily file's rows for a business date, oldest first, with the file faults applied.
func (b *Bank) Settled(date string) []Transaction {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Transaction
	for _, t := range b.byID {
		faults := b.faults[t.ID]
		if t.SettledOn != date || faults.OmitFromFile {
			continue
		}
		row := *t
		if faults.RenumberInFile {
			row.ID = "RN" + row.ID[2:]
		}
		out = append(out, row)
		if faults.DuplicateInFile {
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(a, b Transaction) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// settledOn is today's business date, or tomorrow's for a transaction past the cut-off.
func (b *Bank) settledOn(faults Faults) string {
	day := b.clock.Now().In(b.location)
	if faults.SettleNextDay {
		day = day.AddDate(0, 0, 1)
	}
	return day.Format(time.DateOnly)
}

func compact(id uuid.UUID) string {
	return fmt.Sprintf("%X", id[10:])
}

func oneIf(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
