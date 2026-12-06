package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fixtureImportAllowed lists the only production package allowed to import the
// deterministic fixture data: the test-only launcher binary. Everything else
// (production TUI, cmd/kurctctl, pages) must be data-driven from the daemon.
const fixtureImportPath = "/internal/tui/fixtures"

func TestOnlyFixtureLauncherImportsFixtures(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		slash := filepath.ToSlash(path)
		if strings.Contains(slash, "/internal/tui/cmd/fixture/") {
			return nil // the one allowed launcher
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, spec := range file.Imports {
			imported, _ := strconv.Unquote(spec.Path.Value)
			if strings.Contains(imported, fixtureImportPath) {
				t.Errorf("%s imports fixture-only package %q", slash, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}

// TestRootImportsOnlyPublishedPageConstructors proves root composes pages only
// through their published constructor packages, never internal helper packages.
func TestRootImportsOnlyPublishedPageConstructors(t *testing.T) {
	allowed := []string{
		"/pages/overview", "/pages/nodes", "/pages/subscriptions",
		"/pages/logs", "/pages/settings", "/pages/confirmdialog",
	}
	forbidden := func(imported string) bool {
		if !strings.Contains(imported, "/internal/tui/pages/") {
			return false
		}
		for _, a := range allowed {
			if strings.HasSuffix(imported, a) {
				return false
			}
		}
		return true
	}
	assertRootImports(t, ".", forbidden)
}

// TestTUIHasNoBackendImports keeps the TUI a pure RPC client.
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
		"modernc.org/sqlite",
	}
	assertRootImports(t, ".", func(imported string) bool {
		for _, prefix := range forbidden {
			if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
				return true
			}
		}
		return false
	})
}

// TestSIGUSR1OnlyInFixtureLauncher proves the F10/F14 phase-advance signal is
// confined to the dedicated screenshot binary. Production kurctctl keeps only
// its existing SIGINT/SIGTERM handling and cannot be advanced by SIGUSR1.
func TestSIGUSR1OnlyInFixtureLauncher(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		slash := filepath.ToSlash(path)
		if strings.Contains(slash, "/internal/tui/cmd/fixture/") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if ok && id.Name == "SIGUSR1" {
				t.Errorf("%s references SIGUSR1 outside the fixture launcher", slash)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}

func assertRootImports(t *testing.T, dir string, forbidden func(string) bool) {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	fset := token.NewFileSet()
	for _, path := range entries {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, spec := range file.Imports {
			imported, _ := strconv.Unquote(spec.Path.Value)
			if forbidden(imported) {
				t.Errorf("%s imports forbidden package %q", path, imported)
			}
		}
	}
}
