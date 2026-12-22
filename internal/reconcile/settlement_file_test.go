package reconcile_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

var day = time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)

func file(rows ...string) []byte {
	return []byte(strings.Join(append([]string{reconcile.Header}, rows...), "\n") + "\n")
}

func TestParseFile(t *testing.T) {
	t.Parallel()

	got, err := reconcile.ParseFile(day, []byte(reconcile.Header+"\r\n"+
		"2026-12-21,DP01,deposit,DEP-ABCDEFGHIJ,250000,VND\r\n"+
		`2026-12-21,PO02,payout,"WDR-1,2",100000,VND`))

	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, 2, got[0].Number())
	require.Equal(t, "2026-12-21,DP01,deposit,DEP-ABCDEFGHIJ,250000,VND", got[0].Raw())
	require.Equal(t, "DP01", got[0].BankID())
	require.Equal(t, reconcile.Deposit, got[0].Direction())
	require.Equal(t, "DEP-ABCDEFGHIJ", got[0].Reference())
	require.Equal(t, int64(250_000), got[0].Amount().Minor())
	require.Equal(t, day, got[0].SettledOn())
	require.Equal(t, `2026-12-21,PO02,payout,"WDR-1,2",100000,VND`, got[1].Raw(), "the raw text keeps the quotes")
	require.Equal(t, "WDR-1,2", got[1].Reference())
}

func TestParseFile_EmptyDayHasOnlyTheHeader(t *testing.T) {
	t.Parallel()

	got, err := reconcile.ParseFile(day, file())

	require.NoError(t, err)
	require.Empty(t, got)
}

func TestParseFile_RefusesTheWholeFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		data     []byte
		wantLine int
		wantText string
	}{
		{name: "empty", data: nil, wantLine: 1, wantText: "header"},
		{name: "another header", data: []byte("date,id,type,reference,amount,currency\n"), wantLine: 1, wantText: "header"},
		{name: "another day", data: file("2026-12-22,DP01,deposit,DEP-1,1,VND"), wantLine: 2, wantText: "settled_on"},
		{name: "a date written otherwise", data: file("21/12/2026,DP01,deposit,DEP-1,1,VND"), wantLine: 2, wantText: "settled_on"},
		{name: "a field missing", data: file("2026-12-21,DP01,deposit,DEP-1,1"), wantLine: 2, wantText: "wrong number of fields"},
		{name: "a bank ID with a space", data: file("2026-12-21,DP 01,deposit,DEP-1,1,VND"), wantLine: 2, wantText: "bank_id"},
		{name: "an unknown type", data: file("2026-12-21,DP01,refund,DEP-1,1,VND"), wantLine: 2, wantText: "type"},
		{name: "no reference", data: file("2026-12-21,DP01,deposit,,1,VND"), wantLine: 2, wantText: "reference"},
		{name: "a reference with a tab", data: file("2026-12-21,DP01,deposit,DEP\t1,1,VND"), wantLine: 2, wantText: "reference"},
		{name: "a zero amount", data: file("2026-12-21,DP01,deposit,DEP-1,0,VND"), wantLine: 2, wantText: "amount"},
		{name: "an amount with a fraction", data: file("2026-12-21,DP01,deposit,DEP-1,1.5,VND"), wantLine: 2, wantText: "amount"},
		{name: "an amount with a leading zero", data: file("2026-12-21,DP01,deposit,DEP-1,01,VND"), wantLine: 2, wantText: "amount"},
		{name: "another currency", data: file("2026-12-21,DP01,deposit,DEP-1,1,USD"), wantLine: 2, wantText: "currency"},
		{name: "a bare quote", data: file(`2026-12-21,DP01,deposit,DEP"1,1,VND`), wantLine: 2, wantText: "quote"},
		{name: "a bad third line", data: file("2026-12-21,DP01,deposit,DEP-1,1,VND", "2026-12-21,DP02,deposit,DEP-1,-1,VND"), wantLine: 3, wantText: "amount"},
		{name: "an overlong line", data: file("2026-12-21,DP01,deposit,DEP-1,1,VND" + strings.Repeat(" ", 512)), wantLine: 2, wantText: "longer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := reconcile.ParseFile(day, tt.data)

			var fileErr *reconcile.FileError
			require.ErrorAs(t, err, &fileErr)
			require.ErrorIs(t, err, reconcile.ErrInvalidFile)
			require.Equal(t, tt.wantLine, fileErr.Line)
			require.Contains(t, fileErr.Reason, tt.wantText)
		})
	}
}

func TestParseDate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      string
		wantErr error
	}{
		{name: "a business date", in: "2026-12-21"},
		{name: "no day", in: "2026-12", wantErr: reconcile.ErrInvalidFile},
		{name: "no such day", in: "2026-02-30", wantErr: reconcile.ErrInvalidFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := reconcile.ParseDate(tt.in)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, day, got)
		})
	}
}
