// Package boundarytest enforces Stage 2 import boundaries independently of the
// Stage 1 architecture test, which is owned by a concurrent worker.
package boundarytest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/Technik12345/kurcl"

// allowedNonTestImporters may import the concrete Mihomo adapter outside the
// adapter package itself. Test files are always allowed so adapter tests and
// dedicated integration tests can exercise the concrete backend.
var allowedNonTestImporters = []string{
	"internal/core/mihomo",
	"cmd/kurcld",
	"internal/app",
	"internal/wiring",
}

func TestConcreteAdapterImportedOnlyByCompositionRoot(t *testing.T) {
	root := moduleRoot(t)
	adapter := modulePath + "/internal/core/mihomo"
	var violations []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			name := entry.Name()
			if name == ".git" || name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		relative, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if allowedImporter(relative) {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imported := strings.Trim(spec.Path.Value, `"`)
			if imported == adapter || strings.HasPrefix(imported, adapter+"/") {
				violations = append(violations, relative+": "+imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir() error = %v", err)
	}
	for _, violation := range violations {
		t.Errorf("concrete Mihomo adapter imported outside the composition root: %s", violation)
	}
}

func allowedImporter(relative string) bool {
	for _, allowed := range allowedNonTestImporters {
		if relative == allowed || strings.HasPrefix(relative, allowed+"/") {
			return true
		}
	}
	return false
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatalf("go.mod not found above working directory")
		}
		directory = parent
	}
}
