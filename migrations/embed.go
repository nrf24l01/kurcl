// Package migrations embeds Kurcl's versioned SQLite migrations.
//
// Migration files are applied in lexical order and recorded in
// schema_migrations. Never edit an applied migration; add a new numbered file.
package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// Latest is the highest migration version shipped with this binary. It is
// derived from the embedded files so adding a migration cannot be forgotten.
var Latest = latestVersion()

// FS contains the embedded migration files.
//
//go:embed *.sql
var FS embed.FS

func latestVersion() int {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		panic(fmt.Sprintf("migrations: list embedded files: %v", err))
	}
	latest := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			panic(fmt.Sprintf("migrations: %q must start with a numeric version", entry.Name()))
		}
		version, err := strconv.Atoi(prefix)
		if err != nil || version <= 0 {
			panic(fmt.Sprintf("migrations: %q has invalid version", entry.Name()))
		}
		if version > latest {
			latest = version
		}
	}
	if latest == 0 {
		panic("migrations: no embedded migrations")
	}
	return latest
}
