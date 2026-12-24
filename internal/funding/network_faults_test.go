package funding_test

import (
	"net"
	"net/url"
	"strconv"
	"testing"

	toxiclient "github.com/Shopify/toxiproxy/v2/client"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/toxiproxy"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
)

const toxiproxyImage = "ghcr.io/shopify/toxiproxy:2.13.0"

// throughToxiproxy puts a TCP proxy before the bank, for faults on the wire.
func (f fixture) throughToxiproxy(tb testing.TB) (string, *toxiclient.Proxy) {
	tb.Helper()
	upstream, err := url.Parse(f.bankURL)
	require.NoError(tb, err)
	port, err := strconv.Atoi(upstream.Port())
	require.NoError(tb, err)
	container, err := toxiproxy.Run(tb.Context(), toxiproxyImage,
		testcontainers.WithHostPortAccess(port),
		toxiproxy.WithProxy("bank", net.JoinHostPort(testcontainers.HostInternal, upstream.Port())),
	)
	testcontainers.CleanupContainer(tb, container)
	require.NoError(tb, err)
	host, proxyPort, err := container.ProxiedEndpoint(8666)
	require.NoError(tb, err)
	uri, err := container.URI(tb.Context())
	require.NoError(tb, err)
	proxy, err := toxiclient.NewClient(uri).Proxy("bank")
	require.NoError(tb, err)
	return "http://" + net.JoinHostPort(host, proxyPort), proxy
}

func TestAdvance_NetworkFaultsKeepTheWithdrawalProcessing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		toxic  string
		stream string
		attrs  toxiclient.Attributes
	}{
		{name: "replies slower than the attempt timeout", toxic: "latency", stream: "downstream", attrs: toxiclient.Attributes{"latency": 3000}},
		{name: "connection reset", toxic: "reset_peer", stream: "upstream", attrs: toxiclient.Attributes{"timeout": 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			bankURL, proxy := f.throughToxiproxy(t)
			payouts := f.newPayouts(t, newBankClient(t, bankURL))
			c, w := f.requested(t)
			_, err := proxy.AddToxic(tt.toxic, tt.toxic, tt.stream, 1, tt.attrs)
			require.NoError(t, err)

			_, unknown := payouts.Advance(t.Context(), w.ID())
			f.requireStatus(t, w, funding.Processing)
			require.NoError(t, proxy.RemoveToxic(tt.toxic))
			_, sent := payouts.Advance(t.Context(), w.ID())
			f.settle(t, w, false)
			settled, err := payouts.Advance(t.Context(), w.ID())

			require.ErrorIs(t, unknown, bank.ErrUnavailable)
			require.ErrorIs(t, sent, funding.ErrPayoutProcessing)
			require.NoError(t, err)
			require.Equal(t, funding.Succeeded, settled.Status())
			require.Equal(t, int64(700_000), f.books.Balance(t, c.wallet.AccountID))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM journal_entries WHERE kind = 'withdrawal_settled'"), "paid once")
			f.books.RequireConsistent(t)
		})
	}
}
