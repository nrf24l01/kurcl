package subscriptions

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

func TestSubscriptionsAndFormsDoNotImportBackends(t *testing.T) {
	forbidden := []string{
		"github.com/Technik12345/kurcl/internal/core",
		"github.com/Technik12345/kurcl/internal/storage",
		"github.com/Technik12345/kurcl/internal/daemon",
		"github.com/Technik12345/kurcl/internal/selector",
		"github.com/Technik12345/kurcl/internal/healthcheck",
		"github.com/Technik12345/kurcl/internal/supervisor",
		"github.com/Technik12345/kurcl/internal/subscription",
		"github.com/Technik12345/kurcl/internal/rpc",
		"github.com/Technik12345/kurcl/internal/app",
		"modernc.org/sqlite",
	}
	roots := []string{".", filepath.Join("..", "..", "forms")}
	for _, root := range roots {
		files, err := filepath.Glob(filepath.Join(root, "*.go"))
		if err != nil {
			t.Fatalf("glob %s: %v", root, err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			for _, spec := range file.Imports {
				imported := strings.Trim(spec.Path.Value, `"`)
				for _, prefix := range forbidden {
					if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
						t.Errorf("%s imports forbidden backend package %q", path, imported)
					}
				}
			}
		}
	}
}

func BenchmarkSetSnapshot5000Subscriptions(b *testing.B) {
	subs := make([]viewmodel.SubscriptionView, 5000)
	for i := range subs {
		subs[i] = viewmodel.SubscriptionView{
			ID: "sub-" + string(rune('a'+i%26)) + "-" + itoa(i), Name: "Source",
			Enabled: true, NodeCount: 10, RefreshInterval: 6 * time.Hour,
			FetchMode: "direct", RedactedURL: "https://provider.example/…",
		}
	}
	snap := viewmodel.Snapshot{Pool: viewmodel.PoolView{Imported: 50000}, Subs: subs}
	deps := testDeps(baseClient{})
	p := New(deps).(*page)
	rect := layout.Rect{W: 150, H: 70}
	p.Resize(rect)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.SetSnapshot(snap)
		_ = p.View(rect)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
