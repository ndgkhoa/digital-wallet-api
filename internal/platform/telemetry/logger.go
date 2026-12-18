// Package telemetry sets up logs, traces and metrics.
package telemetry

import (
	"context"
	"io"
	"log/slog"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const redacted = "[REDACTED]"

var deniedKeys = map[string]struct{}{
	"password":      {},
	"pin":           {},
	"token":         {},
	"access_token":  {},
	"refresh_token": {},
	"secret":        {},
	"authorization": {},
	"cookie":        {},
}

type LoggerConfig struct {
	Level   slog.Leveler
	Service string
	Version string
	Env     string
}

// NewLogger redacts denied keys and adds request and trace IDs to *Context calls.
func NewLogger(w io.Writer, cfg LoggerConfig) *slog.Logger {
	json := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: cfg.Level, ReplaceAttr: replaceAttr})
	return slog.New(contextHandler{next: json}).With(
		slog.String(logkey.Service, cfg.Service),
		slog.String(logkey.Version, cfg.Version),
		slog.String(logkey.Env, cfg.Env),
	)
}

func replaceAttr(_ []string, attr slog.Attr) slog.Attr {
	if attr.Key == slog.TimeKey && attr.Value.Kind() == slog.KindTime {
		return slog.Time(slog.TimeKey, attr.Value.Time().UTC())
	}
	if _, denied := deniedKeys[strings.ToLower(attr.Key)]; denied {
		attr.Value = slog.StringValue(redacted)
		return attr
	}
	return attr
}

type contextHandler struct {
	next slog.Handler
}

func (h contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h contextHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestID(ctx); id != "" {
		record.AddAttrs(slog.String(logkey.RequestID, id))
	}
	if span := trace.SpanContextFromContext(ctx); span.IsValid() {
		record.AddAttrs(
			slog.String(logkey.TraceID, span.TraceID().String()),
			slog.String(logkey.SpanID, span.SpanID().String()),
		)
	}
	return h.next.Handle(ctx, record)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{next: h.next.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{next: h.next.WithGroup(name)}
}

type requestIDKey struct{}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
