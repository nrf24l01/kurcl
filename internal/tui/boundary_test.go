package tui

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTUIHasNoBackendImports enforces TASK §3/§4.1 for the TUI: it may use the
// shared RPC client and generated protobuf types, but never daemon internals,
// storage, the core abstraction, a concrete backend or Mihomo.
func TestTUIHasNoBackendImports(t *testing.T) {
	forbidden := []string{
		"github.com/Technik12345/kurcl/internal/core",
		"github.com/Technik12345/kurcl/internal/storage",
		"github.com/Technik12345/kurcl/internal/daemon",
		"github.com/Technik12345/kurcl/internal/selector",
		"github.com/Technik12345/kurcl/internal/healthcheck",
		"github.com/Technik12345/kurcl/internal/supervisor",
		"github.com/Technik12345/kurcl/internal/subscription",
		"github.com/Technik12345/kurcl/internal/rpc",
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
					t.Errorf("%s imports forbidden backend package %q", name, imported)
				}
			}
		}
	}
}
