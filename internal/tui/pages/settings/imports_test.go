package settings

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoForbiddenImports enforces the page boundary for Settings: it renders
// only viewmodel/pages values and never imports daemon, backend, storage or
// protobuf internals. YAML is displayed, never parsed with application logic.
func TestNoForbiddenImports(t *testing.T) {
	forbidden := []string{
		"github.com/Technik12345/kurcl/internal/core",
		"github.com/Technik12345/kurcl/internal/daemon",
		"github.com/Technik12345/kurcl/internal/storage",
		"github.com/Technik12345/kurcl/internal/selector",
		"github.com/Technik12345/kurcl/internal/healthcheck",
		"github.com/Technik12345/kurcl/internal/supervisor",
		"github.com/Technik12345/kurcl/internal/subscription",
		"github.com/Technik12345/kurcl/internal/rpc",
		"github.com/Technik12345/kurcl/internal/app",
		"github.com/Technik12345/kurcl/api/gen/kurcl/v1",
		"gopkg.in/yaml",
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

// TestAppliesTypedConfigNotYAML proves the Settings page reads applied typed
// fields, never values scraped from the redacted YAML preview.
func TestAppliesTypedConfigNotYAML(t *testing.T) {
	snap := baseSnapshot()
	snap.Config.YAML = "socks5:\n  port: 9999\n"
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategorySOCKS5)
	_ = m.View(rect)
	if !strings.Contains(m.detailContent, "127.0.0.1:1080") {
		t.Fatalf("typed address missing:\n%s", m.detailContent)
	}
	if strings.Contains(m.detailContent, "9999") {
		t.Fatalf("UI parsed raw YAML instead of typed config:\n%s", m.detailContent)
	}
	m.OpenCategory(CategoryRaw)
	_ = m.View(rect)
	if !strings.Contains(m.detailContent, "9999") {
		t.Fatalf("raw config preview must show the redacted YAML verbatim:\n%s", m.detailContent)
	}
}
