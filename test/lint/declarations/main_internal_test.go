package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLate_ReportsADeclarationBelowAFunction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		src  string
		want int
	}{
		{name: "types and constants first", src: "package p\n\ntype T int\n\nconst A T = 1\n\nfunc F() {}\n"},
		{name: "a type after a function", src: "package p\n\nfunc F() {}\n\ntype T int\n", want: 1},
		{name: "a variable after a method", src: "package p\n\ntype T int\n\nfunc (T) M() {}\n\nvar v = 1\n", want: 1},
		{name: "a file that does not parse", src: "package p\n\nfunc {\n", want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "p.go")
			require.NoError(t, os.WriteFile(path, []byte(tt.src), 0o600))
			var out strings.Builder

			got := late(&out, []string{path})

			require.Equal(t, tt.want, got, out.String())
		})
	}
}
