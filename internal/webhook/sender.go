package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"syscall"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	// sendTimeout is the whole request; an endpoint slower than this is tried again later.
	sendTimeout = 5 * time.Second
	// maxResponse is read and dropped, so the connection can be reused.
	maxResponse = 4 << 10
)

// carrierGradeNAT is 100.64.0.0/10, shared address space no merchant should resolve to.
var carrierGradeNAT = netip.MustParsePrefix("100.64.0.0/10")

// SenderConfig opens private networks only for local runs and tests; RootCAs nil means the system's.
type SenderConfig struct {
	AllowPrivateNetworks bool
	RootCAs              *x509.CertPool
}

// Sender posts signed deliveries, as the Standard Webhooks specification describes.
type Sender struct {
	client *http.Client
}

func NewSender(cfg SenderConfig) *Sender {
	return &Sender{client: &http.Client{
		Transport: otelhttp.NewTransport(newTransport(cfg)),
		Timeout:   sendTimeout,
		// A redirect could lead to an address the guard never saw.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// newTransport dials only addresses the guard allows; idle connections close as in Go's default transport.
func newTransport(cfg SenderConfig) *http.Transport {
	dialer := &net.Dialer{Timeout: sendTimeout, Control: guard(cfg.AllowPrivateNetworks)}
	return &http.Transport{
		DialContext:         dialer.DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: cfg.RootCAs},
		TLSHandshakeTimeout: sendTimeout,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     http.DefaultTransport.(*http.Transport).IdleConnTimeout,
		// Proxies are refused: they would hide the address the guard checks.
		Proxy: nil,
	}
}

// Send signs payload with the endpoint's secret under msgID, which stays the same on every retry.
func (s *Sender) Send(ctx context.Context, endpoint, secret, msgID string, payload []byte, at time.Time) (int, error) {
	signer, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		return 0, fmt.Errorf("read webhook secret: %w", err)
	}
	signature, err := signer.Sign(msgID, at, payload)
	if err != nil {
		return 0, fmt.Errorf("sign webhook: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("build webhook request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "digital-wallet-api-webhooks/1")
	request.Header.Set(standardwebhooks.HeaderWebhookID, msgID)
	request.Header.Set(standardwebhooks.HeaderWebhookTimestamp, strconv.FormatInt(at.Unix(), 10))
	request.Header.Set(standardwebhooks.HeaderWebhookSignature, signature)
	response, err := s.client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrNotDelivered, err)
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxResponse))
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return response.StatusCode, fmt.Errorf("%w: status %d", ErrNotDelivered, response.StatusCode)
	}
	return response.StatusCode, nil
}

// guard checks the address after DNS resolution, so a name that points inside is refused too.
func guard(allowPrivate bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		if allowPrivate {
			return nil
		}
		addrPort, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrBlockedAddress, err)
		}
		if blocked(addrPort.Addr().Unmap()) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, addrPort.Addr())
		}
		return nil
	}
}

func blocked(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || carrierGradeNAT.Contains(ip)
}
