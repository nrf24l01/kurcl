package logs

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoForbiddenImports enforces the page boundary for the Logs package: no
// daemon, core adapter, storage, selector, health-check, supervisor,
// subscription or RPC internals, and no protobuf in page state/view.
func TestNoForbiddenImports(t *testing.T) {
	forbidden := []string{
		"github.com/nrf24l01/kurcl/internal/core",
		"github.com/nrf24l01/kurcl/internal/daemon",
		"github.com/nrf24l01/kurcl/internal/storage",
		"github.com/nrf24l01/kurcl/internal/selector",
		"github.com/nrf24l01/kurcl/internal/healthcheck",
		"github.com/nrf24l01/kurcl/internal/supervisor",
		"github.com/nrf24l01/kurcl/internal/subscription",
		"github.com/nrf24l01/kurcl/internal/rpc",
		"github.com/nrf24l01/kurcl/internal/app",
		"github.com/nrf24l01/kurcl/api/gen/kurcl/v1",
		"modernc.org/sqlite",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, spec := range file.Imports {
			imported := strings.Trim(spec.Path.Value, `"`)
			for _, prefix := range forbidden {
				if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
					t.Errorf("%s imports forbidden package %q", name, imported)
				}
			}
		}
	}
}
