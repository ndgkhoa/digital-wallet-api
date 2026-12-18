package ledger

import (
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const maxReferenceLength = 128

var kindPattern = regexp.MustCompile(`^[a-z][a-z_]{0,63}$`)

type Posting struct {
	accountID uuid.UUID
	amount    money.Amount
	debit     bool
}

func Debit(account uuid.UUID, amount money.Amount) Posting {
	return Posting{accountID: account, amount: amount, debit: true}
}

func Credit(account uuid.UUID, amount money.Amount) Posting {
	return Posting{accountID: account, amount: amount}
}

func (p Posting) AccountID() uuid.UUID { return p.accountID }
func (p Posting) Amount() money.Amount { return p.amount }
func (p Posting) IsDebit() bool        { return p.debit }

// Signed is positive for a debit and negative for a credit, as stored in postings.amount.
func (p Posting) Signed() int64 {
	if p.debit {
		return p.amount.Minor()
	}
	return -p.amount.Minor()
}

type Entry struct {
	id        uuid.UUID
	kind      string
	reference string
	postings  []Posting
	createdAt time.Time
}

func NewEntry(id uuid.UUID, kind, reference string, postings ...Posting) (Entry, error) {
	if id == uuid.Nil {
		return Entry{}, fmt.Errorf("%w: missing id", ErrInvalidEntry)
	}
	if !kindPattern.MatchString(kind) {
		return Entry{}, fmt.Errorf("%w: kind %q", ErrInvalidEntry, kind)
	}
	if reference == "" || len(reference) > maxReferenceLength {
		return Entry{}, fmt.Errorf("%w: reference must be 1 to %d bytes", ErrInvalidEntry, maxReferenceLength)
	}
	if err := checkPostings(postings); err != nil {
		return Entry{}, err
	}
	return Entry{id: id, kind: kind, reference: reference, postings: slices.Clone(postings)}, nil
}

func (e Entry) ID() uuid.UUID        { return e.id }
func (e Entry) Kind() string         { return e.kind }
func (e Entry) Reference() string    { return e.reference }
func (e Entry) Postings() []Posting  { return slices.Clone(e.postings) }
func (e Entry) CreatedAt() time.Time { return e.createdAt }

func (e Entry) accountIDs() []uuid.UUID {
	ids := make([]uuid.UUID, len(e.postings))
	for i, p := range e.postings {
		ids[i] = p.accountID
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func checkPostings(postings []Posting) error {
	if len(postings) < 2 {
		return fmt.Errorf("%w: needs at least two postings", ErrInvalidEntry)
	}
	seen := make(map[uuid.UUID]bool, len(postings))
	for _, p := range postings {
		if p.accountID == uuid.Nil || seen[p.accountID] {
			return fmt.Errorf("%w: each posting needs its own account", ErrInvalidEntry)
		}
		seen[p.accountID] = true
		if !p.amount.IsPositive() {
			return fmt.Errorf("%w: amount %s must be positive", ErrInvalidEntry, p.amount)
		}
	}
	net, err := netByCurrency(postings)
	if err != nil {
		return err
	}
	for currency, total := range net {
		if !total.IsZero() {
			return fmt.Errorf("%w: debits and credits in %s differ by %s", ErrUnbalancedEntry, currency, total)
		}
	}
	return nil
}

func netByCurrency(postings []Posting) (map[money.Currency]money.Amount, error) {
	net := make(map[money.Currency]money.Amount)
	for _, p := range postings {
		total, ok := net[p.amount.Currency()]
		if !ok {
			zero, err := money.Zero(p.amount.Currency())
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidEntry, err)
			}
			total = zero
		}
		if err := accumulate(&total, p); err != nil {
			return nil, err
		}
		net[p.amount.Currency()] = total
	}
	return net, nil
}

func accumulate(total *money.Amount, p Posting) error {
	var err error
	if p.debit {
		*total, err = total.Add(p.amount)
	} else {
		*total, err = total.Sub(p.amount)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEntry, err)
	}
	return nil
}
