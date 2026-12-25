// Package migrations embeds the SQL migrations in the binary.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
