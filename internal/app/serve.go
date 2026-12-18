package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"golang.org/x/sync/errgroup"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

type server struct {
	addr    string
	handler http.Handler
}

// serveAll binds every address first, so a taken port fails start-up at once.
func serveAll(ctx context.Context, logger *slog.Logger, cfg httpserver.Config, servers map[string]server) error {
	var listenConfig net.ListenConfig
	listeners := make(map[string]net.Listener, len(servers))
	for name, s := range servers {
		listener, err := listenConfig.Listen(ctx, "tcp", s.addr)
		if err != nil {
			closeAll(listeners)
			return fmt.Errorf("listen for %s server on %s: %w", name, s.addr, err)
		}
		listeners[name] = listener
	}

	group, groupCtx := errgroup.WithContext(ctx)
	for name, s := range servers {
		listener := listeners[name]
		group.Go(func() error {
			logger.InfoContext(groupCtx, "server started", slog.String(logkey.Server, name), slog.String(logkey.Addr, listener.Addr().String()))
			return httpserver.Serve(groupCtx, httpserver.New(cfg, s.handler), listener, cfg.ShutdownTimeout)
		})
	}
	err := group.Wait()
	logger.InfoContext(context.WithoutCancel(ctx), "servers stopped")
	return err
}

func closeAll(listeners map[string]net.Listener) {
	for _, listener := range listeners {
		_ = listener.Close()
	}
}
