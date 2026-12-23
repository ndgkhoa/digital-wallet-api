// Package reconcile proves each business day that the ledger matches the bank's settlement file.
package reconcile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	// MaxLines bounds one file, so a broken export cannot fill the database.
	MaxLines      = 500_000
	maxLineLength = 512
	maxReference  = 64
)

// Header is the first line of every settlement file, in this order.
const Header = "settled_on,bank_id,type,reference,amount,currency"

var (
	ErrInvalidFile = errors.New("invalid settlement file")
	bankIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Direction says which way money moved at the bank, in the bank's words.
type Direction string

const (
	Deposit Direction = "deposit"
	Payout  Direction = "payout"
)

// FileError names the line that made a file invalid; line 1 is the header.
type FileError struct {
	Line   int
	Reason string
}

// Line is one row of a settlement file, with its text as the bank sent it.
type Line struct {
	id        uuid.UUID
	number    int
	raw       string
	settledOn time.Time
	bankID    string
	direction Direction
	reference string
	amount    money.Amount
}

func (e *FileError) Error() string {
	return fmt.Sprintf("%s: line %d: %s", ErrInvalidFile, e.Line, e.Reason)
}

func (e *FileError) Unwrap() error { return ErrInvalidFile }

// ParseDate reads a business date as the bank writes it, YYYY-MM-DD.
func ParseDate(s string) (time.Time, error) {
	date, err := time.Parse(time.DateOnly, s)
	if err != nil || date.Format(time.DateOnly) != s {
		return time.Time{}, fmt.Errorf("%w: date %q is not YYYY-MM-DD", ErrInvalidFile, s)
	}
	return date, nil
}

// ParseFile reads a whole file for one date and refuses it at the first bad line.
func ParseFile(date time.Time, data []byte) ([]Line, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = 6
	reader.ReuseRecord = true
	var lines []Line
	offset := int64(0)
	for number := 1; ; number++ {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, &FileError{Line: number, Reason: csvReason(err)}
		}
		next := reader.InputOffset()
		raw := strings.TrimRight(string(data[offset:next]), "\r\n")
		offset = next
		if number == 1 {
			if raw != Header {
				return nil, &FileError{Line: 1, Reason: "header must be " + Header}
			}
			continue
		}
		if len(lines) == MaxLines {
			return nil, &FileError{Line: number, Reason: fmt.Sprintf("more than %d rows", MaxLines)}
		}
		line, err := parseLine(date, number, raw, fields)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	if offset == 0 {
		return nil, &FileError{Line: 1, Reason: "header must be " + Header}
	}
	return lines, nil
}

func (l Line) ID() uuid.UUID        { return l.id }
func (l Line) Number() int          { return l.number }
func (l Line) Raw() string          { return l.raw }
func (l Line) SettledOn() time.Time { return l.settledOn }
func (l Line) BankID() string       { return l.bankID }
func (l Line) Direction() Direction { return l.direction }
func (l Line) Reference() string    { return l.reference }
func (l Line) Amount() money.Amount { return l.amount }
func (d Direction) Valid() bool     { return d == Deposit || d == Payout }
func (d Direction) String() string  { return string(d) }

func parseLine(date time.Time, number int, raw string, fields []string) (Line, error) {
	fail := func(reason string) (Line, error) { return Line{}, &FileError{Line: number, Reason: reason} }
	if len(raw) > maxLineLength {
		return fail(fmt.Sprintf("longer than %d bytes", maxLineLength))
	}
	settledOn, err := ParseDate(fields[0])
	if err != nil || !settledOn.Equal(date) {
		return fail("settled_on must be " + date.Format(time.DateOnly))
	}
	if !bankIDPattern.MatchString(fields[1]) {
		return fail("bank_id must be 1 to 64 letters, digits, - or _")
	}
	direction := Direction(fields[2])
	if !direction.Valid() {
		return fail("type must be deposit or payout")
	}
	reference := fields[3]
	if reference == "" || len(reference) > maxReference || strings.ContainsFunc(reference, isControl) {
		return fail(fmt.Sprintf("reference must be 1 to %d printable characters", maxReference))
	}
	currency, err := money.ParseCurrency(fields[5])
	if err != nil {
		return fail("currency is not supported")
	}
	amount, err := money.Parse(fields[4], currency)
	if err != nil || !amount.IsPositive() {
		return fail("amount must be a positive whole number of minor units")
	}
	return Line{
		number: number, raw: raw, settledOn: settledOn, bankID: fields[1],
		direction: direction, reference: reference, amount: amount,
	}, nil
}

func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f
}

// csvReason keeps the reader's own words without the line it already counted.
func csvReason(err error) string {
	if parseErr, ok := errors.AsType[*csv.ParseError](err); ok {
		return parseErr.Err.Error()
	}
	return err.Error()
}
