package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nrf24l01/kurcl/internal/mihomoinstall"
)

func TestCoreInstallMihomoJSON(t *testing.T) {
	previous := installMihomo
	installMihomo = func(_ context.Context, opts mihomoinstall.Options) (mihomoinstall.Result, error) {
		if opts.Dir != "/tmp/mihomo-test" {
			t.Errorf("dir = %q, want /tmp/mihomo-test", opts.Dir)
		}
		if !opts.Force {
			t.Error("force = false, want true")
		}
		return mihomoinstall.Result{
			Path:     "/tmp/mihomo-test/mihomo",
			Version:  mihomoinstall.Version,
			Replaced: true,
		}, nil
	}
	t.Cleanup(func() { installMihomo = previous })

	stdout, stderr, code := runInstallCommand(t, "--dir", "/tmp/mihomo-test", "--force", "--json")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, stderr)
	}
	var result mihomoinstall.Result
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode JSON output %q: %v", stdout, err)
	}
	if result.Path != "/tmp/mihomo-test/mihomo" || result.Version != mihomoinstall.Version {
		t.Fatalf("result = %+v", result)
	}
	if result.AlreadyInstalled || !result.Replaced {
		t.Fatalf("result = %+v, want replaced", result)
	}
}

func TestCoreInstallMihomoHumanOutput(t *testing.T) {
	tests := []struct {
		name   string
		result mihomoinstall.Result
		want   []string
	}{
		{
			name:   "installed",
			result: mihomoinstall.Result{Path: "/home/user/.local/bin/mihomo", Version: mihomoinstall.Version},
			want: []string{
				"installed mihomo v1.19.34 at /home/user/.local/bin/mihomo",
				"Set core.binary to /home/user/.local/bin/mihomo and restart the daemon.",
			},
		},
		{
			name:   "already installed",
			result: mihomoinstall.Result{Path: "/home/user/.local/bin/mihomo", Version: mihomoinstall.Version, AlreadyInstalled: true},
			want:   []string{"already installed", "/home/user/.local/bin/mihomo"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			previous := installMihomo
			installMihomo = func(context.Context, mihomoinstall.Options) (mihomoinstall.Result, error) {
				return test.result, nil
			}
			t.Cleanup(func() { installMihomo = previous })

			stdout, stderr, code := runInstallCommand(t)
			if code != 0 {
				t.Fatalf("exit = %d, stderr=%s", code, stderr)
			}
			for _, want := range test.want {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q: %s", want, stdout)
				}
			}
		})
	}
}

func runInstallCommand(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	root := New(Options{})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"core", "install-mihomo"}, args...))
	code := Execute(context.Background(), root)
	return stdout.String(), stderr.String(), code
}
