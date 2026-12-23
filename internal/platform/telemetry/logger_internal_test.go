package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const (
	keyPassword      = "password"
	keyRequest       = "request"
	keyAuthorization = "Authorization"
	keyUserID        = "user_id"
)

func TestNewLogger_AddsServiceAndContextIDs(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := NewLogger(&out, LoggerConfig{Level: slog.LevelInfo, Service: "wallet", Version: "v1.2.3", Env: "test"})
	traceID := trace.TraceID{1, 2, 3}
	spanID := trace.SpanID{4, 5, 6}
	span := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	ctx := trace.ContextWithSpanContext(WithRequestID(context.Background(), "req-1"), span)

	logger.InfoContext(ctx, "http request")

	line := decode(t, &out)
	require.Equal(t, "wallet", line[logkey.Service])
	require.Equal(t, "v1.2.3", line[logkey.Version])
	require.Equal(t, "test", line[logkey.Env])
	require.Equal(t, "req-1", line[logkey.RequestID])
	require.Equal(t, traceID.String(), line[logkey.TraceID])
	require.Equal(t, spanID.String(), line[logkey.SpanID])
}

func TestNewLogger_RedactsDeniedKeys(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := NewLogger(&out, LoggerConfig{Level: slog.LevelInfo})

	logger.InfoContext(context.Background(), "login attempt",
		slog.String(keyPassword, "hunter2"),
		slog.Group(keyRequest, slog.String(keyAuthorization, "Bearer abc")),
		slog.String(keyUserID, "u-1"),
	)

	text := out.String()
	require.NotContains(t, text, "hunter2")
	require.NotContains(t, text, "Bearer abc")
	line := decode(t, &out)
	require.Equal(t, redacted, line[keyPassword])
	require.Equal(t, "u-1", line[keyUserID])
}

func TestNewLogger_TimeIsUTC(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := NewLogger(&out, LoggerConfig{Level: slog.LevelInfo})

	logger.InfoContext(context.Background(), "service started")

	require.Regexp(t, `Z$`, decode(t, &out)[slog.TimeKey])
}

func TestNewLogger_RespectsLevel(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelWarn)
	logger := NewLogger(&out, LoggerConfig{Level: level})

	logger.InfoContext(context.Background(), "hidden")
	require.Empty(t, out.String())

	level.Set(slog.LevelInfo)
	logger.InfoContext(context.Background(), "shown")
	require.Equal(t, "shown", decode(t, &out)[slog.MessageKey])
}

func decode(tb testing.TB, out *bytes.Buffer) map[string]any {
	tb.Helper()
	var line map[string]any
	require.NoError(tb, json.Unmarshal(out.Bytes(), &line))
	return line
}
