package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const (
	checkTimeout = 2 * time.Second
	// maxLevelBody fits the longest level name, such as "ERROR-4".
	maxLevelBody = 16
)

type Check struct {
	Name string
	Run  func(context.Context) error
}

type AdminDeps struct {
	Logger   *slog.Logger
	Level    *slog.LevelVar
	Registry *prometheus.Registry
	Checks   []Check
}

// NewAdminHandler has no authentication; serve it on a private port.
func NewAdminHandler(deps AdminDeps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		failed := failedChecks(r.Context(), deps.Logger, deps.Checks)
		if len(failed) > 0 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable", "failed": failed})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(deps.Registry, promhttp.HandlerOpts{Registry: deps.Registry}))
	mux.HandleFunc("GET /loglevel", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"level": deps.Level.Level().String()})
	})
	mux.HandleFunc("PUT /loglevel", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxLevelBody))
		if err != nil || deps.Level.UnmarshalText(body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "level must be debug, info, warn or error"})
			return
		}
		deps.Logger.InfoContext(r.Context(), "log level changed", slog.String(logkey.Level, deps.Level.Level().String()))
		writeJSON(w, http.StatusOK, map[string]any{"level": deps.Level.Level().String()})
	})
	return mux
}

func failedChecks(ctx context.Context, logger *slog.Logger, checks []Check) []string {
	failed := []string{}
	for _, check := range checks {
		checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
		err := check.Run(checkCtx)
		cancel()
		if err != nil {
			logger.WarnContext(ctx, "readiness check failed", slog.String(logkey.Check, check.Name), slog.String(logkey.Error, err.Error()))
			failed = append(failed, check.Name)
		}
	}
	return failed
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
