// Package migrations embeds the SQL schema migration files so they ship inside
// the compiled binary and run automatically on startup.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
