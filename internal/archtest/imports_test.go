package archtest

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

type violation struct {
	file     string
	pkg      string
	imported string
}

// TestImportBoundaryAcrossRepository enforces TASK §4.1 for every current and
// future package under internal/, pkg/ and cmd/. Concrete adapters and the test
// fake are only allowed where explicitly listed below.
func TestImportBoundaryAcrossRepository(t *testing.T) {
	root := repositoryRoot(t)
	violations, err := scanImports(root)
	if err != nil {
		t.Fatalf("scanImports() error = %v", err)
	}
	for _, v := range violations {
		t.Errorf("%s (package %s) imports forbidden %q", v.file, v.pkg, v.imported)
	}
}

func TestImportBoundaryCatchesFutureDomainAdapterImport(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "internal/core/mihomo/mihomo.go", "package mihomo\n")
	writeFile(t, root, "internal/core/mihomo/config/config.go", "package config\n")
	writeFile(t, root, "internal/daemon/bad.go", "package daemon\n\nimport _ \""+modulePath+"/internal/core/mihomo\"\n")
	writeFile(t, root, "internal/daemon/nested.go", "package daemon\n\nimport _ \""+modulePath+"/internal/core/mihomo/config\"\n")
	writeFile(t, root, "internal/selector/bad_test.go", "package selector_test\n\nimport _ \""+modulePath+"/internal/core/fake\"\n")
	writeFile(t, root, "internal/core/mihomo/adapter.go", "package mihomo\n\nimport _ \""+modulePath+"/internal/core/mihomo/config\"\n")
	writeFile(t, root, "cmd/kurcld/main.go", "package main\n\nimport _ \""+modulePath+"/internal/core/mihomo/config\"\n")

	violations, err := scanImports(root)
	if err != nil {
		t.Fatalf("scanImports() error = %v", err)
	}
	if len(violations) != 2 {
		t.Fatalf("violations = %+v, want the two internal/daemon adapter imports", violations)
	}
	for _, v := range violations {
		if !strings.Contains(v.file, filepath.Join("internal", "daemon")) {
			t.Fatalf("unexpected violation file %q", v.file)
		}
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("Abs() error = %v", err)
	}
	return root
}

func scanImports(root string) ([]violation, error) {
	var violations []violation
	for _, top := range []string{"internal", "pkg", "cmd"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				switch entry.Name() {
				case "testdata", "vendor":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(entry.Name(), ".go") {
				return nil
			}
			relDir, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			pkg := modulePath + "/" + filepath.ToSlash(relDir)
			if relDir == "." {
				pkg = modulePath
			}
			isTest := strings.HasSuffix(entry.Name(), "_test.go")
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported := strings.Trim(spec.Path.Value, `"`)
				if forbiddenImport(pkg, imported, isTest) {
					violations = append(violations, violation{file: path, pkg: pkg, imported: imported})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

func forbiddenImport(pkg, imported string, isTest bool) bool {
	adapterRoot, isAdapter := concreteAdapterRoot(imported)
	if !isAdapter {
		return false
	}
	if adapterRoot == modulePath+"/internal/core/fake" {
		// The fake is test-only. Production code must never import it.
		return !isTest
	}
	if withinPackage(pkg, adapterRoot) {
		// The adapter and its nested packages may import their own tree.
		return false
	}
	if isCompositionRoot(pkg) {
		return false
	}
	return true
}

func concreteAdapterRoot(imported string) (string, bool) {
	prefix := modulePath + "/internal/core/"
	if !strings.HasPrefix(imported, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(imported, prefix)
	if rest == "" {
		return "", false
	}
	root := strings.SplitN(rest, "/", 2)[0]
	if root == "" {
		return "", false
	}
	return prefix + root, true
}

func withinPackage(pkg, root string) bool {
	return pkg == root || strings.HasPrefix(pkg, root+"/")
}

func isCompositionRoot(pkg string) bool {
	return withinPackage(pkg, modulePath+"/cmd/kurcld") ||
		withinPackage(pkg, modulePath+"/internal/app")
}

func writeFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", path, err)
	}
}
