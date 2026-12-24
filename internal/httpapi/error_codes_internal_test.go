package httpapi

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

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

// domainPackages are the packages whose errors can reach a handler.
var domainPackages = []string{"audit", "funding", "hold", "idempotency", "identity", "ledger", "limits", "money", "reconcile", "transfer"}

// internalErrors never reach a client: caught, retried, or a 500 by design.
var internalErrors = []string{
	"funding.ErrInvalidTransition", // a bug: only the worker moves a withdrawal, through the transition table
	// a merchant meets these over gRPC; approving takes no amount, description or expiry
	"hold.ErrCaptureExceedsHold", "hold.ErrRefundExceedsCapture", "hold.ErrAmountOutOfRange",
	"hold.ErrInvalidDescription", "hold.ErrExpiryOutOfRange",
	"funding.ErrNotADeposit",      // the deposit job cancels on it
	"funding.ErrPayoutProcessing", // the payout job snoozes on it
	// only workers call the bank; their jobs retry or settle on these
	"funding.ErrBankUnavailable", "funding.ErrBankRejected", "funding.ErrBankNotFound",
	"identity.ErrInvalidToken",     // authentication answers it as unauthenticated before any handler runs
	"identity.ErrMerchantNotFound", // only the gRPC server looks merchants up, and answers unauthenticated
	"identity.ErrMalformedPINHash", // a stored hash that does not parse is corrupt data: 500
	"identity.ErrMalformedPasswordHash",
	"ledger.ErrDuplicateEntry",  // callers treat a repeat as already done
	"ledger.ErrInvalidAccount",  // services build accounts; a bad one is a bug
	"ledger.ErrInvalidEntry",    // services build entries; a bad one is a bug
	"ledger.ErrUnbalancedEntry", // services build entries; a bad one is a bug
	"money.ErrCurrencyMismatch", // amounts are checked against the wallet first; a mismatch here is a bug
	"audit.ErrInvalidRecord",    // services name their actions; a bad one is a bug
	// files are imported by the worker and the reconcile command, never over HTTP
	"reconcile.ErrFileNotFound", "reconcile.ErrFileConflict", "reconcile.ErrInvalidFile", "reconcile.ErrDateNotFinished",
}

var docRow = regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| ([0-9]{3}) \\|")

func TestErrorCodes_EachMappedCodeIsDocumentedAndInTheContract(t *testing.T) {
	t.Parallel()
	doc := readRepoFile(t, "docs/error-codes.md")
	contract := readRepoFile(t, "api/openapi.yaml")
	documented := map[string]int{}
	for _, m := range docRow.FindAllStringSubmatch(doc, -1) {
		documented[m[1]], _ = strconv.Atoi(m[2])
	}
	codes := []httpserver.ErrorCode{codePINIncorrect, codePINLocked}
	for _, mapping := range slices.Concat(moneyErrors, domainErrors) {
		codes = append(codes, mapping.code)
	}

	for _, code := range codes {
		require.Equal(t, code.Status, documented[code.Code], "docs/error-codes.md row for %s", code.Code)
		require.Contains(t, contract, code.Code, "api/openapi.yaml names %s", code.Code)
	}
}

func TestDomainErrors_EachHasARowOrIsInternal(t *testing.T) {
	t.Parallel()
	mapped := map[string]bool{}
	for _, mapping := range slices.Concat(moneyErrors, domainErrors) {
		mapped[mapping.err.Error()] = true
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

	require.Empty(t, unmapped, "map each in errors.go, or list it in internalErrors with why it never reaches a client")
	for _, name := range internalErrors {
		require.True(t, declared[name], "%s is listed as internal but no longer declared", name)
	}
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

func readRepoFile(tb testing.TB, path string) string {
	tb.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", path))
	require.NoError(tb, err)
	return string(raw)
}
