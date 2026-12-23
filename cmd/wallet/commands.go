package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/ndgkhoa/digital-wallet-api/internal/app"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

const healthcheckTimeout = 3 * time.Second

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "wallet",
		Short:         "Double-entry digital wallet backend",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newServeCommand(), newMigrateCommand(), newHealthcheckCommand(), newKeygenCommand(), newCertsCommand(), newSeedCommand(), newWorkerCommand(), newReconcileCommand(), newVerifyCommand())
	return root
}

func newWorkerCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "worker",
		Short: "Run background jobs and the admin port",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Work(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout})
		},
	}
}

func newVerifyCommand() *cobra.Command {
	var opts app.VerifyOptions
	command := &cobra.Command{
		Use:   "verify",
		Short: "Check the ledger, the idempotency keys and, with --simulator, the bank's totals; exit 1 on any mismatch",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Verify(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout}, opts)
		},
	}
	command.Flags().StringVar(&opts.SimulatorURL, "simulator", "", "bank simulator URL whose totals must match the wallet's, once nothing waits for the bank")
	return command
}

func newReconcileCommand() *cobra.Command {
	var opts app.ReconcileOptions
	var path string
	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Match a finished business date's settlement file against the ledger",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if path != "" {
				data, err := os.ReadFile(path) //nolint:gosec // the operator running the command names the file
				if err != nil {
					return fmt.Errorf("read settlement file: %w", err)
				}
				opts.File = data
			}
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Reconcile(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout}, opts)
		},
	}
	command.Flags().StringVar(&opts.Date, "date", "", "business date to reconcile, YYYY-MM-DD")
	command.Flags().StringVar(&path, "file", "", "settlement file an operator brings; without it the bank's file is downloaded")
	_ = command.MarkFlagRequired("date")
	return command
}

func newServeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the public API and the admin port",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Serve(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout})
		},
	}
}

func newMigrateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Apply pending database migrations as the schema owner",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Migrate(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout})
		},
	}
}

func newSeedCommand() *cobra.Command {
	var opts app.SeedOptions
	command := &cobra.Command{
		Use:   "seed",
		Short: "Create sample customers and one user per staff role, in local and test only",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := app.LoadConfig()
			if err != nil {
				return err
			}
			return app.Seed(cmd.Context(), cfg, app.Info{Version: version, Stdout: os.Stdout}, opts)
		},
	}
	command.Flags().IntVar(&opts.Customers, "customers", 0, "also create this many load-test customers, 0910000000 and up, with 1,000,000 VND each")
	return command
}

// The distroless image has no curl, so the health check calls the binary.
func newHealthcheckCommand() *cobra.Command {
	var url string
	command := &cobra.Command{
		Use:   "healthcheck",
		Short: "Exit 0 when the service process is alive",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), healthcheckTimeout)
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return fmt.Errorf("build health request: %w", err)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return fmt.Errorf("call %s: %w", url, err)
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != http.StatusOK {
				return fmt.Errorf("%s answered %s", url, response.Status)
			}
			return nil
		},
	}
	command.Flags().StringVar(&url, "url", "http://127.0.0.1:8081/livez", "liveness URL to call")
	return command
}

func newKeygenCommand() *cobra.Command {
	var keyID string
	command := &cobra.Command{
		Use:   "keygen",
		Short: "Print a new 32-byte key as key-ID:base64, for WALLET_AUTH_SIGNING_KEYS or WALLET_AUTH_PIN_KEYS",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			seed := make([]byte, ed25519.SeedSize)
			_, _ = rand.Read(seed)
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s:%s\n", keyID, base64.StdEncoding.EncodeToString(seed))
			return err
		},
	}
	command.Flags().StringVar(&keyID, "id", "k"+clock.System{}.Now().Format("20060102"), "key ID, sent in the token header or stored with the PIN hash")
	return command
}
