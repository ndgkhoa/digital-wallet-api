package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/certs"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

// devCertLifetime covers a working stretch; rerun the command when local certificates expire.
const devCertLifetime = 90 * 24 * time.Hour

func newCertsCommand() *cobra.Command {
	var dir, hosts, merchant string
	command := &cobra.Command{
		Use:   "certs",
		Short: "Write a local CA, a gRPC server certificate and one merchant client certificate; local runs and tests only",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			files, err := issueDevCerts(strings.Split(hosts, ","), merchant, clock.System{}.Now())
			if err != nil {
				return err
			}
			// The container runs as another user, so it must be able to enter the directory and read the files.
			if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // local development certificates, read by the container's non-root user
				return err
			}
			for name, data := range files {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil { //nolint:gosec // local development keys, read by the container's non-root user
					return err
				}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %d files to %s\n", len(files), dir)
			return err
		},
	}
	command.Flags().StringVar(&dir, "out", "deploy/certs", "directory to write the PEM files to")
	command.Flags().StringVar(&hosts, "hosts", "localhost,127.0.0.1,wallet", "comma-separated names and addresses of the gRPC server")
	command.Flags().StringVar(&merchant, "merchant", sample.Get().MerchantIdentity, "URI the merchant certificate names; the seeded merchant uses the default")
	return command
}

func issueDevCerts(hosts []string, merchant string, now time.Time) (map[string][]byte, error) {
	ca, err := certs.NewAuthority("digital-wallet-api local CA", now, devCertLifetime)
	if err != nil {
		return nil, err
	}
	server, err := ca.Server(hosts, now, devCertLifetime)
	if err != nil {
		return nil, err
	}
	client, err := ca.Client(merchant, now, devCertLifetime)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		"ca.pem": ca.PEM, "server.pem": server.Cert, "server-key.pem": server.Key,
		"merchant.pem": client.Cert, "merchant-key.pem": client.Key,
	}, nil
}
