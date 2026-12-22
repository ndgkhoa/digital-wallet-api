// Package audit keeps who did what, written in the same transaction as the action.
package audit

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

var (
	ErrInvalidRecord = errors.New("invalid audit record")
	actionPattern    = regexp.MustCompile(`^[a-z][a-z_]{0,31}\.[a-z][a-z_]{0,31}$`)
)

// maxUserAgent keeps a client from filling the audit log with one header.
const maxUserAgent = 512

// Action is `<domain>.<past_tense_verb>`, like an event; it is never renamed once released.
type Action string

// Record is one action on one subject; a zero ActorID is the system itself.
type Record struct {
	ActorID   uuid.UUID
	Action    Action
	SubjectID uuid.UUID
	Details   map[string]string
	Origin    Origin
	At        time.Time
}

// Origin is where a request came from; a job or a command has none.
type Origin struct {
	ClientIP  netip.Addr
	UserAgent string
}

type originKey struct{}

// Log writes records that the application role can add but never change.
type Log struct {
	repo  *repository
	clock clock.Clock
}

func NewLog(db *postgres.DB, clk clock.Clock) (*Log, error) {
	if db == nil || clk == nil {
		return nil, errors.New("the audit log needs a database and a clock")
	}
	return &Log{repo: newRepository(db.Pool()), clock: clk}, nil
}

// WithOrigin is set by the HTTP adapter, so domain code records where an action came from without passing it.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	if len(o.UserAgent) > maxUserAgent {
		o.UserAgent = o.UserAgent[:maxUserAgent]
	}
	o.UserAgent = strings.ToValidUTF8(o.UserAgent, "")
	return context.WithValue(ctx, originKey{}, o)
}

// Write adds r inside tx, so the record commits or rolls back with the action.
func (l *Log) Write(ctx context.Context, tx pgx.Tx, r Record) error {
	if !actionPattern.MatchString(string(r.Action)) || r.SubjectID == uuid.Nil {
		return ErrInvalidRecord
	}
	r.At = l.clock.Now()
	r.Origin, _ = ctx.Value(originKey{}).(Origin)
	return l.repo.WithTx(tx).insert(ctx, ids.New(), r)
}

// WriteAlone records an action that has no transaction of its own, such as a refused login.
func (l *Log) WriteAlone(ctx context.Context, db *postgres.DB, r Record) error {
	return db.InTx(ctx, func(tx pgx.Tx) error { return l.Write(ctx, tx, r) })
}

// Of lists what was done to a subject, oldest first.
func (l *Log) Of(ctx context.Context, subjectID uuid.UUID) ([]Record, error) {
	return l.repo.of(ctx, subjectID)
}
