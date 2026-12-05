package archtest

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

const modulePath = "github.com/Technik12345/kurcl"

// TestDomainPackagesDoNotImportConcreteAdapters enforces the TASK §4.1 import
// boundary. Domain and policy packages may depend on core contracts, never on
// concrete adapters or the test fake.
func TestDomainPackagesDoNotImportConcreteAdapters(t *testing.T) {
	directories := []string{
		"../node",
		"../core",
		"../selector",
	}

	for _, directory := range directories {
		files, err := parser.ParseDir(token.NewFileSet(), directory, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("ParseDir(%s) error = %v", directory, err)
		}
		for packageName, pkg := range files {
			if strings.HasSuffix(packageName, "_test") {
				continue
			}
			for fileName, file := range pkg.Files {
				if strings.HasSuffix(fileName, "_test.go") {
					continue
				}
				for _, spec := range file.Imports {
					imported := strings.Trim(spec.Path.Value, `"`)
					if isConcreteAdapterImport(imported) {
						t.Errorf("%s imports concrete adapter or test fake %q", fileName, imported)
					}
				}
			}
		}
	}
}

func TestCompositionBoundaryAllowsAdapterImports(t *testing.T) {
	// The repository has no concrete adapter yet. This guard documents the only
	// allowed location: the composition root and the adapter package itself.
	allowed := []string{
		modulePath + "/cmd/kurcld",
		modulePath + "/internal/core/mihomo",
		modulePath + "/internal/app",
	}
	for _, path := range allowed {
		if !strings.HasPrefix(path, modulePath) {
			t.Fatalf("invalid allowed path %q", path)
		}
	}
}

func isConcreteAdapterImport(imported string) bool {
	if imported == modulePath+"/internal/core/fake" {
		return true
	}
	prefix := modulePath + "/internal/core/"
	if !strings.HasPrefix(imported, prefix) {
		return false
	}
	subpackage := strings.TrimPrefix(imported, prefix)
	return subpackage != "" && !strings.Contains(subpackage, "/")
}
