package grpcapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// domainPackages are the packages whose errors can reach a PaymentService handler.
var domainPackages = []string{"hold", "idempotency", "identity", "ledger", "limits", "money"}

// internalErrors never reach a merchant as themselves: caught by design, or a bug that answers 500.
var internalErrors = []string{
	"identity.ErrInvalidPhoneNumber", "identity.ErrInvalidRegistration", "identity.ErrPrivacyPolicyOutdated",
	"identity.ErrPhoneNumberTaken", "identity.ErrInvalidCredentials", "identity.ErrInvalidToken",
	"identity.ErrInvalidRefreshToken", "identity.ErrRefreshTokenReused", "identity.ErrUserNotFound",
	"identity.ErrMalformedPasswordHash", "identity.ErrMalformedPINHash", "identity.ErrPasswordIncorrect",
	"identity.ErrBalanceNotZero", "identity.ErrInvalidPIN", "identity.ErrPINTooSimple", "identity.ErrPINTooCommon",
	"identity.ErrMerchantNotFound", // the auth interceptor answers it as unauthenticated
	// freezing and closing a wallet are REST calls for staff and customers, never a merchant's
	"identity.ErrWalletFrozen", "identity.ErrWalletUnknown", "identity.ErrWalletStatus", "identity.ErrInvalidReason",
	"identity.ErrPINBlocked", // PINs are checked in REST calls of customers, never in a merchant's
	"ledger.ErrDuplicateEntry", "ledger.ErrInvalidAccount", "ledger.ErrInvalidEntry", "ledger.ErrUnbalancedEntry",
	"ledger.ErrAccountNotFound", // system accounts exist from the migrations; a missing one is a bug
	"money.ErrCurrencyMismatch",
	// met only when the customer approves in the wallet app, over HTTP
	"hold.ErrWalletFrozen", "identity.ErrWalletNotFound", "ledger.ErrInsufficientFunds", "limits.ErrExceeded",
	"identity.ErrPINNotSet",
}

var docRow = regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| [^|]+ \\| `([A-Z_]+)` \\|")

// TestDomainErrors_EachHasARowOrIsInternal keeps the table whole, as docs/error-codes.md promises.
func TestDomainErrors_EachHasARowOrIsInternal(t *testing.T) {
	t.Parallel()
	mapped := map[string]bool{}
	for _, m := range domainErrors {
		mapped[m.err.Error()] = true
	}

	var unmapped []string
	declared := map[string]bool{}
	for name, message := range declaredErrors(t) {
		declared[name] = true
		if !mapped[message] && !slices.Contains(internalErrors, name) {
			unmapped = append(unmapped, name)
		}
	}
	slices.Sort(unmapped)

	require.Empty(t, unmapped, "map each in errors.go, or list it in internalErrors with why it never reaches a merchant")
	for _, name := range internalErrors {
		require.True(t, declared[name], "%s is listed as internal but no longer declared", name)
	}
}

func TestErrorCodes_EachReasonIsDocumentedWithItsCode(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "error-codes.md"))
	require.NoError(t, err)
	documented := map[string]string{}
	for _, m := range docRow.FindAllStringSubmatch(string(raw), -1) {
		documented[m[1]] = m[2]
	}

	for _, m := range domainErrors {
		want := strings.ToUpper(toSnake(m.code.String()))
		require.Equal(t, want, documented[m.reason], "docs/error-codes.md gRPC column for %s", m.reason)
	}
}

// toSnake turns FailedPrecondition into failed_precondition, the spelling of the doc's gRPC column.
func toSnake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// declaredErrors reads each `var ErrX = errors.New(...)`, keyed pkg.Name.
func declaredErrors(tb testing.TB) map[string]string {
	tb.Helper()
	found := map[string]string{}
	for _, pkg := range domainPackages {
		files, err := filepath.Glob(filepath.Join("..", pkg, "*.go"))
		require.NoError(tb, err)
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			require.NoError(tb, err)
			ast.Inspect(file, func(n ast.Node) bool {
				spec, ok := n.(*ast.ValueSpec)
				if !ok {
					return true
				}
				for i, name := range spec.Names {
					if !strings.HasPrefix(name.Name, "Err") || i >= len(spec.Values) {
						continue
					}
					if call, ok := spec.Values[i].(*ast.CallExpr); ok && len(call.Args) == 1 {
						if lit, ok := call.Args[0].(*ast.BasicLit); ok {
							message, err := strconv.Unquote(lit.Value)
							require.NoError(tb, err)
							found[pkg+"."+name.Name] = message
						}
					}
				}
				return true
			})
		}
	}
	return found
}
