package reconcile_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

// FuzzParseFile checks that any input is refused or read back the same from its raw lines.
func FuzzParseFile(f *testing.F) {
	f.Add(file("2026-12-21,DP01,deposit,DEP-ABCDEFGHIJ,250000,VND"))
	f.Add(file(`2026-12-21,PO02,payout,"WDR-1,""2""",100000,VND`))
	f.Add([]byte(reconcile.Header + "\r\n2026-12-21,DP01,deposit,DEP-1,1,VND"))
	f.Add([]byte("\"unterminated\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		lines, err := reconcile.ParseFile(day, data)
		if err != nil {
			require.ErrorIs(t, err, reconcile.ErrInvalidFile)
			return
		}
		raws := make([]string, len(lines))
		for i, line := range lines {
			require.True(t, line.Amount().IsPositive())
			require.Equal(t, day, line.SettledOn())
			require.NotContains(t, line.Raw(), "\n")
			raws[i] = line.Raw()
		}
		again, err := reconcile.ParseFile(day, []byte(strings.Join(append([]string{reconcile.Header}, raws...), "\n")))
		require.NoError(t, err)
		require.Len(t, again, len(lines))
		for i := range lines {
			require.Equal(t, lines[i].BankID(), again[i].BankID())
			require.Equal(t, lines[i].Reference(), again[i].Reference())
			require.Equal(t, lines[i].Amount(), again[i].Amount())
		}
	})
}
