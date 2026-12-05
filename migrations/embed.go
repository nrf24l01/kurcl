// Package migrations embeds Kurcl's versioned SQLite migrations.
//
// Migration files are applied in lexical order and recorded in
// schema_migrations. Never edit an applied migration; add a new numbered file.
package migrations

import "embed"

// Latest is the highest migration version shipped with this binary.
const Latest = 2

// FS contains the embedded migration files.
//
//go:embed *.sql
var FS embed.FS
