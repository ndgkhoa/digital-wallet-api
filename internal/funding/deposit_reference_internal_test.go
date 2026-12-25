package funding

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDepositReferenceIn_FindsTheReferenceAsBanksPassItOn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, want string
	}{
		{name: "as given", text: "DEP-ABCDEFGH23", want: "DEP-ABCDEFGH23"},
		{name: "lower case", text: "dep-abcdefgh23", want: "DEP-ABCDEFGH23"},
		{name: "dash dropped", text: "DEPABCDEFGH23", want: "DEP-ABCDEFGH23"},
		{name: "dash as a space", text: "DEP ABCDEFGH23", want: "DEP-ABCDEFGH23"},
		{name: "among words", text: "NGUYEN VAN A chuyen tien DEPABCDEFGH23 nap vi", want: "DEP-ABCDEFGH23"},
		{name: "the same twice", text: "DEP-ABCDEFGH23 DEPABCDEFGH23", want: "DEP-ABCDEFGH23"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, found := depositReferenceIn(tt.text)

			require.True(t, found)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDepositReferenceIn_KeepsWhatThePayerWroteWhenItCannotTell(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, want string
	}{
		{name: "none", text: "  tien an trua  ", want: "tien an trua"},
		{name: "two different", text: "DEP-ABCDEFGH23 DEP-ZZZZZZZZZZ", want: "DEP-ABCDEFGH23 DEP-ZZZZZZZZZZ"},
		{name: "not base32", text: "DEP-ABCDEFGH01", want: "DEP-ABCDEFGH01"},
		{name: "part of a longer code", text: "DEP-ABCDEFGH234", want: "DEP-ABCDEFGH234"},
		{name: "longer than a deposit keeps", text: strings.Repeat("đ", 70), want: strings.Repeat("đ", maxKeptReference)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, found := depositReferenceIn(tt.text)

			require.False(t, found)
			require.Equal(t, tt.want, got)
		})
	}
}
