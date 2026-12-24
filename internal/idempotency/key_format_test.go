package idempotency_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/idempotency"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
)

func TestValidKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		key     string
		wantErr error
	}{
		{name: "uuid", key: ids.New().String()},
		{name: "sixteen characters", key: strings.Repeat("a", 16)},
		{name: "sixty four characters", key: strings.Repeat("Z_9-", 16)},
		{name: "fifteen characters", key: strings.Repeat("a", 15), wantErr: idempotency.ErrInvalidKey},
		{name: "sixty five characters", key: strings.Repeat("a", 65), wantErr: idempotency.ErrInvalidKey},
		{name: "a space", key: "abcdefgh ijklmnop", wantErr: idempotency.ErrInvalidKey},
		{name: "empty", key: "", wantErr: idempotency.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := idempotency.ValidKey(tt.key)

			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
