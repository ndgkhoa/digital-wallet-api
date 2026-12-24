// Command banksim serves the simulated bank for local runs and end-to-end tests.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"

	// Embeds zone data for images without zone files.
	_ "time/tzdata"

	"github.com/ndgkhoa/digital-wallet-api/internal/banksim"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

type config struct {
	Addr           string        `env:"BANKSIM_ADDR" envDefault:":8090"`
	CallbackURL    string        `env:"BANKSIM_CALLBACK_URL,required"`
	CallbackSecret string        `env:"BANKSIM_CALLBACK_SECRET,required"`
	SettleAfter    time.Duration `env:"BANKSIM_SETTLE_AFTER" envDefault:"500ms"`
	Timezone       string        `env:"BANKSIM_TIMEZONE" envDefault:"Asia/Ho_Chi_Minh"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := env.ParseAs[config]()
	if err != nil {
		return err
	}
	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server := banksim.NewServer(banksim.New(clock.System{}, location),
		banksim.Config{CallbackURL: cfg.CallbackURL, Secret: []byte(cfg.CallbackSecret), SettleAfter: cfg.SettleAfter},
		clock.System{}, logger)
	defer server.Close()
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "bank simulator listening", slog.String(logkey.Addr, listener.Addr().String()))
	err = httpserver.Serve(ctx, httpserver.New(httpserver.Config{ReadHeaderTimeout: 5 * time.Second, ShutdownTimeout: 10 * time.Second}, server.Handler()), listener, 10*time.Second)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
