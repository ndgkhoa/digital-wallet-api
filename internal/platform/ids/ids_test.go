package ids_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestReference_IsThePrefixAndTenBase32Characters(t *testing.T) {
	t.Parallel()

	got := ids.Reference("DEP")

	require.Regexp(t, `^DEP-[A-Z2-7]{10}$`, got)
	require.NotEqual(t, got, ids.Reference("DEP"), "each reference is drawn anew")
}

func TestNew_IsAVersion7UUID(t *testing.T) {
	t.Parallel()

	got := ids.New()

	require.EqualValues(t, 7, got.Version())
}
