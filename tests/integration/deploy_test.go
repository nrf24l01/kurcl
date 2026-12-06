package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func goEnv(t *testing.T, key string) string {
	t.Helper()
	out, err := exec.Command("go", "env", key).Output()
	if err != nil {
		t.Fatalf("go env %s: %v", key, err)
	}
	return strings.TrimSpace(string(out))
}

func envWithout(keys ...string) []string {
	skip := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		skip[key] = struct{}{}
	}
	var out []string
	for _, entry := range os.Environ() {
		name := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			name = entry[:idx]
		}
		if _, drop := skip[name]; drop {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("Abs() error = %v", err)
	}
	return root
}

func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestSystemdUnitIsRootlessAndHardened locks in the deployment contract: a
// rootless user unit with a private runtime directory, bounded stop, process
// group termination, no privilege escalation and a fresh-home-safe sandbox.
func TestSystemdUnitIsRootlessAndHardened(t *testing.T) {
	unit := repoFile(t, "deployments", "systemd", "kurcld.service")
	required := []string{
		"[Unit]",
		"[Service]",
		"[Install]",
		"ExecStart=%h/.local/bin/kurcld",
		"Restart=on-failure",
		"RuntimeDirectory=kurcl",
		"RuntimeDirectoryMode=0700",
		"UMask=0077",
		"KillMode=control-group",
		"TimeoutStopSec=15s",
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"RestrictSUIDSGID=true",
		"WantedBy=default.target",
	}
	for _, line := range required {
		if !strings.Contains(unit, line) {
			t.Errorf("systemd unit missing %q", line)
		}
	}
	if strings.Contains(unit, "User=root") || strings.Contains(unit, "WantedBy=multi-user.target") {
		t.Errorf("systemd unit must be a rootless user unit")
	}
	// A fresh install has no ~/.config/kurcl, ~/.local/share/kurcl or
	// ~/.local/state/kurcl. ProtectHome=read-only would block creating them, and
	// ProtectSystem=strict would make $HOME read-only too. Both are forbidden.
	if strings.Contains(unit, "ProtectHome=read-only") {
		t.Errorf("ProtectHome=read-only breaks first-run XDG directory creation")
	}
	if strings.Contains(unit, "ProtectSystem=strict") {
		t.Errorf("ProtectSystem=strict makes $HOME read-only and breaks fresh-install XDG paths")
	}
	if !strings.Contains(unit, "ProtectSystem=full") {
		t.Errorf("unit must use ProtectSystem=full so writable XDG locations work")
	}
	// ReadWritePaths entries prefixed with '-' are silently ignored when absent;
	// do not rely on them to make first-run home paths writable.
	if strings.Contains(unit, "ReadWritePaths=-%h") {
		t.Errorf("unit must not rely on ignored ReadWritePaths for home XDG dirs")
	}
}

// TestMakefileInstallIsDestdirAwareAndConsistent proves the install target
// installs both binaries and generates a unit whose ExecStart matches the
// installed binary path, and honors XDG_CONFIG_HOME for the unit directory.
func TestMakefileInstallIsDestdirAwareAndConsistent(t *testing.T) {
	makefile := repoFile(t, "Makefile")
	required := []string{
		"install:",
		"$(DESTDIR)",
		"kurcld",
		"kurctctl",
		"deployments/systemd/kurcld.service",
		"ExecStart=$(BINDIR)/kurcld",
		"build-binaries:",
		"XDG_CONFIG_HOME ?= $(HOME)/.config",
		"UNIT_DIR ?= $(XDG_CONFIG_HOME)/systemd/user",
	}
	for _, fragment := range required {
		if !strings.Contains(makefile, fragment) {
			t.Errorf("Makefile missing %q", fragment)
		}
	}
	if !strings.Contains(makefile, "PREFIX ?= $(HOME)/.local") {
		t.Errorf("Makefile default PREFIX must match the documented user-local bin path")
	}
}

// TestMakeInstallProducesCorrectLayout actually runs `make install` for an
// explicit PREFIX and for the default PREFIX, checking binary/unit permissions
// and the generated ExecStart. It is skipped in -short mode.
func TestMakeInstallProducesCorrectLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping build/install in -short mode")
	}
	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not available")
	}
	root := repoRoot(t)
	t.Cleanup(func() {
		clean := exec.Command(makeBin, "clean")
		clean.Dir = root
		_ = clean.Run()
	})

	goCache := goEnv(t, "GOCACHE")
	goModCache := goEnv(t, "GOMODCACHE")
	goPath := goEnv(t, "GOPATH")
	checkInstall := func(t *testing.T, dest, home, xdgConfig, prefix string, explicitPrefix bool) {
		t.Helper()
		args := []string{"install", "DESTDIR=" + dest}
		if explicitPrefix {
			args = append(args, "PREFIX="+prefix)
		}
		cmd := exec.Command(makeBin, args...)
		cmd.Dir = root
		// Override HOME for the Makefile variables, but pin Go caches to the real
		// locations so the build does not re-download modules into the temp home.
		env := envWithout("HOME", "XDG_CONFIG_HOME", "GOCACHE", "GOMODCACHE", "GOPATH")
		env = append(env,
			"HOME="+home,
			"GOCACHE="+goCache,
			"GOMODCACHE="+goModCache,
			"GOPATH="+goPath,
		)
		if xdgConfig != "" {
			env = append(env, "XDG_CONFIG_HOME="+xdgConfig)
		}
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("make install: %v\n%s", err, out)
		}

		binPrefix := prefix
		if !explicitPrefix {
			binPrefix = filepath.Join(home, ".local")
		}
		binDir := dest + binPrefix + "/bin"
		kurcld := filepath.Join(binDir, "kurcld")
		kurctctl := filepath.Join(binDir, "kurctctl")
		for _, bin := range []string{kurcld, kurctctl} {
			info, err := os.Stat(bin)
			if err != nil {
				t.Fatalf("installed binary %s missing: %v", bin, err)
			}
			if info.Mode().Perm() != 0o755 {
				t.Errorf("%s mode = %04o, want 0755", bin, info.Mode().Perm())
			}
		}
		unitDir := xdgConfig
		if unitDir == "" {
			unitDir = filepath.Join(home, ".config")
		}
		unitPath := dest + unitDir + "/systemd/user/kurcld.service"
		data, err := os.ReadFile(unitPath)
		if err != nil {
			t.Fatalf("installed unit %s missing: %v", unitPath, err)
		}
		if !strings.Contains(string(data), "ExecStart="+binPrefix+"/bin/kurcld") {
			t.Errorf("unit ExecStart does not match installed binary:\n%s", data)
		}
		info, err := os.Stat(unitPath)
		if err != nil {
			t.Fatalf("Stat(unit) error = %v", err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("unit mode = %04o, want 0644", info.Mode().Perm())
		}
	}

	t.Run("explicit-prefix", func(t *testing.T) {
		dest := t.TempDir()
		home := filepath.Join(dest, "home")
		xdgConfig := filepath.Join(home, ".config")
		prefix := filepath.Join(dest, "opt", "kurcl")
		checkInstall(t, filepath.Join(dest, "root"), home, xdgConfig, prefix, true)
	})
	t.Run("default-prefix", func(t *testing.T) {
		dest := t.TempDir()
		home := filepath.Join(dest, "home")
		checkInstall(t, filepath.Join(dest, "root"), home, "", "", false)
	})
}

// TestSystemdFreshHomeStartup is the opt-in, realistic systemd regression for
// P0-1: it runs the real binary under `systemd-run --user` with a fresh HOME and
// the unit's sandbox directives, then asserts the daemon created its config and
// database. Enable with KURCL_SYSTEMD_TEST=1 and KURCLD_BINARY=/path/to/kurcld.
func TestSystemdFreshHomeStartup(t *testing.T) {
	if os.Getenv("KURCL_SYSTEMD_TEST") != "1" {
		t.Skip("set KURCL_SYSTEMD_TEST=1 and KURCLD_BINARY to run the systemd sandbox test")
	}
	binary := os.Getenv("KURCLD_BINARY")
	if binary == "" {
		t.Skip("set KURCLD_BINARY to the built kurcld binary")
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("systemd-run not available")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skip("systemctl not available")
	}

	home := t.TempDir()
	runtimeDir := filepath.Join(home, "run")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatalf("Mkdir(runtime) error = %v", err)
	}
	cfgHome := filepath.Join(home, ".config")
	dataHome := filepath.Join(home, ".local", "share")
	stateHome := filepath.Join(home, ".local", "state")

	unit := fmt.Sprintf("kurcl-review-%d", time.Now().UnixNano())
	args := []string{
		"--user", "--collect", "--unit=" + unit,
		"-p", "ProtectSystem=full",
		"-p", "PrivateTmp=yes",
		"-p", "NoNewPrivileges=yes",
		"-p", "UMask=0077",
		"-p", "KillMode=control-group",
		"--setenv=HOME=" + home,
		"--setenv=XDG_CONFIG_HOME=" + cfgHome,
		"--setenv=XDG_DATA_HOME=" + dataHome,
		"--setenv=XDG_STATE_HOME=" + stateHome,
		"--setenv=XDG_RUNTIME_DIR=" + runtimeDir,
		binary,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "systemd-run", args...).CombinedOutput(); err != nil {
		t.Fatalf("systemd-run error = %v\n%s", err, out)
	}
	t.Cleanup(func() {
		stop := exec.Command("systemctl", "--user", "stop", unit)
		_ = stop.Run()
	})

	configPath := filepath.Join(cfgHome, "kurcl", "config.yaml")
	dbPath := filepath.Join(dataHome, "kurcl", "state.db")
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, cfgErr := os.Stat(configPath)
		_, dbErr := os.Stat(dbPath)
		if cfgErr == nil && dbErr == nil {
			return
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command("journalctl", "--user", "-u", unit, "-n", "50", "--no-pager").CombinedOutput()
			t.Fatalf("fresh-home daemon did not create config/db: config=%v db=%v\n%s", cfgErr, dbErr, logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestReadmeDocumentsTruthfulLimitations ensures the README states the pinned
// core version, the node cap, the UDP limitation, the limited remote
// interoperability, and the honest reload/shutdown semantics.
func TestReadmeDocumentsTruthfulLimitations(t *testing.T) {
	readme := repoFile(t, "README.md")
	required := []string{
		"v1.19.34",
		"socks5h://127.0.0.1:1080",
		"sticky lowest-latency",
		"128",
		"core.max_nodes",
		"udp_associate=false",
		"UDP ASSOCIATE",
		"preserved",
		"Remote interoperability is only partially verified",
		"did not match its supplied pin and remains fail-closed",
		"no certificate pin is removed",
		"auto_connect",
		"fail closed",
		"restart",
		"on-disk",
	}
	for _, fragment := range required {
		if !strings.Contains(readme, fragment) {
			t.Errorf("README missing %q", fragment)
		}
	}
	// The README must not claim node UDP flags are rejected; the adapter
	// preserves them while the client UDP feature remains unimplemented.
	if strings.Contains(readme, "udp: true` are rejected") {
		t.Errorf("README falsely claims udp:true nodes are rejected")
	}
}
