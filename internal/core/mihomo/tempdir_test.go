package mihomo

import (
	"os"
	"testing"
)

// testTempDir returns a temporary directory with a deliberately short absolute
// path. Several tests place Unix domain controller sockets in it, and the
// sockaddr_un limit is about 100 bytes; t.TempDir() embeds the full test name
// and can exceed that on CI runners. Prefer TMPDIR when it is already short,
// otherwise fall back to /tmp, then to the platform default.
func testTempDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if len(base) > 24 {
		if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
			base = "/tmp"
		}
	}
	dir, err := os.MkdirTemp(base, "kurcl-")
	if err != nil {
		t.Fatalf("MkdirTemp(%q) error = %v", base, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
