# Live Configuration Reload Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `kurctctl config reload` / `config set --apply` apply configuration to the running daemon instead of demanding a restart, gating connection-breaking changes behind an explicit confirmation that names them.

**Architecture:** The daemon config becomes an atomically swappable pointer. A new serialized `Reconfigure` rebuilds the health checker, scheduler and selector from the new config on the control-loop goroutine, then lets the existing reconcile path apply listener/capacity changes through the core. The composition layer classifies each difference as in-memory, disruptive, or restart-only and requires confirmation for the disruptive class.

**Tech Stack:** Go 1.26, gRPC/protobuf, Cobra CLI, Bubble Tea TUI, pinned Mihomo v1.19.34.

**Spec:** `docs/superpowers/specs/2026-12-08-live-config-reload-design.md`

## Global Constraints

- Never report `APPLIED` unless the running daemon really uses the new values.
- An unconfirmed disruptive change writes nothing and applies nothing.
- A failed apply restores the previous config and components and fails closed; it never half-applies.
- `daemon.auto_connect` and `logging.format` remain restart-required; they are reported, never applied live.
- Reload must never connect, disconnect, or start a stopped core on its own.
- Existing rule preserved: mode/health/membership changes never implicitly reload the core.
- Tests use `TMPDIR=/tmp/opencode/k` to keep Unix socket paths short.

## Review Focus

- **Reload while disconnected** — the daemon stays disconnected and the core stays stopped; reload only rewrites policy.
- **Reload during an in-flight selection round** — the round must not be corrupted or publish a stale result; the reconfigure is serialized on the control loop.
- **Failed core replacement** — the previous core and config keep serving; the daemon does not end up with no core.
- **Unconfirmed disruptive reload** — file mtime/content and in-memory config both unchanged.
- **Invalid candidate** — running daemon untouched, error returned, no partial component swap.

---

### Task 1: Make the daemon config swappable

**Files:**
- Modify: `internal/daemon/service.go` (struct field, accessor, `New`)
- Modify: every `internal/daemon/*.go` non-test file that reads `s.cfg` (mechanical)
- Test: `internal/daemon/config_swap_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `func (s *Service) config() Config` returning the current config by value; field `cfg atomic.Pointer[Config]`.

- [ ] **Step 1: Write the failing test**

```go
func TestConfigAccessorReturnsCurrent(t *testing.T) {
	svc, _ := newTestService(t)
	if got := svc.config().ConfigPath; got != "/tmp/kurcl/config.yaml" {
		t.Fatalf("config path = %q", got)
	}
	next := svc.config()
	next.ConfigPath = "/tmp/other.yaml"
	svc.setConfig(next)
	if got := svc.config().ConfigPath; got != "/tmp/other.yaml" {
		t.Fatalf("after set, config path = %q", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/daemon -run TestConfigAccessorReturnsCurrent`
Expected: FAIL — `svc.config` / `svc.setConfig` undefined.

- [ ] **Step 3: Implement the accessor and replace reads**

In `internal/daemon/service.go` change the field and add:

```go
// cfg holds the active configuration. It is replaced atomically by
// Reconfigure, so reads never observe a torn config and never need a lock.
cfg atomic.Pointer[Config]

func (s *Service) config() Config { return *s.cfg.Load() }

func (s *Service) setConfig(next Config) { s.cfg.Store(&next) }
```

In `New`, after `cfg = cfg.withDefaults()` and validation, store it once the
service value exists. Then replace every `s.cfg.` with `s.config().` across
`internal/daemon/*.go` (non-test). Keep the local `cfg` variable in `New`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/daemon && go build ./...`
Expected: PASS, build clean.

- [ ] **Step 5: Commit**

```bash
git add internal/daemon
git commit -m "refactor(daemon): make the active config atomically swappable"
```

---

### Task 2: Classify configuration changes

**Files:**
- Create: `internal/app/reload.go`
- Test: `internal/app/reload_test.go`

**Interfaces:**
- Consumes: `config.Config` from Task 1's callers.
- Produces:
  - `type changeClass int` with `classInMemory`, `classDisruptive`, `classRestartOnly`
  - `type configChange struct { Key string; Class changeClass; Detail string }`
  - `func classifyChanges(previous, next config.Config) []configChange`

- [ ] **Step 1: Write the failing test**

```go
func TestClassifyChanges(t *testing.T) {
	base := config.Default()
	cases := []struct {
		name  string
		mutate func(*config.Config)
		key   string
		class changeClass
	}{
		{"log level", func(c *config.Config) { c.Logging.Level = "debug" }, "logging.level", classInMemory},
		{"log format", func(c *config.Config) { c.Logging.Format = "json" }, "logging.format", classRestartOnly},
		{"health interval", func(c *config.Config) { c.Healthcheck.ActiveInterval = config.Duration(time.Second) }, "healthcheck", classInMemory},
		{"selector timeout", func(c *config.Config) { c.Selector.SelectionTimeout = config.Duration(time.Minute) }, "selector", classInMemory},
		{"subscriptions", func(c *config.Config) { c.Subscriptions.MaxAttempts = 4 }, "subscriptions", classInMemory},
		{"listener", func(c *config.Config) { c.SOCKS5.Port = 1081 }, "socks5.listener", classDisruptive},
		{"max nodes", func(c *config.Config) { c.Core.MaxNodes = 64 }, "core.max_nodes", classDisruptive},
		{"core binary", func(c *config.Config) { c.Core.Binary = "/usr/local/bin/mihomo" }, "core.binary", classDisruptive},
		{"core type", func(c *config.Config) { c.Core.Type = "other" }, "core.type", classDisruptive},
		{"auto connect", func(c *config.Config) { c.Daemon.AutoConnect = false }, "daemon.auto_connect", classRestartOnly},
	}
	for _, tc := range cases {
		next := base
		tc.mutate(&next)
		changes := classifyChanges(base, next)
		found := false
		for _, ch := range changes {
			if ch.Key == tc.key {
				found = true
				if ch.Class != tc.class {
					t.Fatalf("%s: class = %v want %v", tc.name, ch.Class, tc.class)
				}
			}
		}
		if !found {
			t.Fatalf("%s: no change reported for %q", tc.name, tc.key)
		}
	}
	if got := classifyChanges(base, base); len(got) != 0 {
		t.Fatalf("identical configs produced %+v", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -run TestClassifyChanges`
Expected: FAIL — undefined `classifyChanges`.

- [ ] **Step 3: Implement `classifyChanges`**

Each `Detail` must name what breaks, e.g.
`socks5.listener: existing connections through the listener will be closed`,
`core.binary: the mihomo process will be restarted`,
`core.max_nodes: the core will re-prepare its probe listeners`.

- [ ] **Step 4: Run test to verify it passes**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -run TestClassifyChanges`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/app/reload.go internal/app/reload_test.go
git commit -m "feat(app): classify configuration changes for live reload"
```

---

### Task 3: Serialized component reconfigure in the daemon

**Files:**
- Create: `internal/daemon/reconfigure.go`
- Modify: `internal/daemon/service.go` (export a rebuild helper if needed)
- Test: `internal/daemon/reconfigure_test.go`

**Interfaces:**
- Consumes: `s.config()`, `s.deps`, `s.clock`, `s.core` from Task 1.
- Produces: `func (s *Service) Reconfigure(ctx context.Context, next Config, replacement core.Core) error`

- [ ] **Step 1: Write the failing test**

```go
func TestReconfigureAppliesHealthInterval(t *testing.T) {
	svc, core := newTestService(t)
	if err := svc.Start(context.Background()); err != nil { t.Fatal(err) }
	defer stopTestService(t, svc)

	next := svc.config()
	next.Health.ActiveInterval = 3 * time.Second
	if err := svc.Reconfigure(context.Background(), next, nil); err != nil {
		t.Fatalf("Reconfigure() error = %v", err)
	}
	if got := svc.config().Health.ActiveInterval; got != 3*time.Second {
		t.Fatalf("active interval = %v", got)
	}
	// the live scheduler must use the new interval
	if got := svc.sched.Config().ActiveInterval; got != 3*time.Second {
		t.Fatalf("scheduler interval = %v", got)
	}
	if core.Starts() != 0 || core.Reloads() != 0 {
		t.Fatalf("reconfigure touched core lifecycle")
	}
}

func TestReconfigureRejectsInvalidConfigWithoutChangingState(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.Start(context.Background()); err != nil { t.Fatal(err) }
	defer stopTestService(t, svc)
	before := svc.config()

	next := before
	next.Health.ActiveInterval = 0 // invalid
	if err := svc.Reconfigure(context.Background(), next, nil); err == nil {
		t.Fatal("expected an error")
	}
	if svc.config() != before {
		t.Fatal("invalid reconfigure changed the active config")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/daemon -run TestReconfigure`
Expected: FAIL — `Reconfigure` undefined.

- [ ] **Step 3: Implement `Reconfigure`**

Order: validate + build new checker/selector/scheduler; stop old scheduler;
swap core (if supplied), components and config; start new scheduler; signal a
membership reconcile. Return before any core I/O so a policy-only reload never
starts or reloads the core. Add `Config()` to `healthcheck.Scheduler` so the
test can read the live interval.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/daemon -run TestReconfigure -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/daemon/reconfigure.go internal/daemon/reconfigure_test.go internal/healthcheck
git commit -m "feat(daemon): rebuild health/selector components on reconfigure"
```

---

### Task 4: Reload applies live with a confirmation gate

**Files:**
- Modify: `internal/app/config.go` (`Reload`, `reloadRejected`, `restartRequiredReasons`)
- Modify: `internal/app/app.go` (hold a `*slog.LevelVar`)
- Test: `internal/app/reload_apply_test.go`

**Interfaces:**
- Consumes: `classifyChanges` (Task 2), `Service.Reconfigure` (Task 3).
- Produces: `Reload` honours a new `daemon.ReloadRequest{ YAML string; ConfirmDisruptive bool }` and returns `daemon.ReloadResult` extended with `RequiresConfirmation bool` and `Disruptive []string`.

- [ ] **Step 1: Write the failing test**

```go
func TestReloadAppliesInMemoryChange(t *testing.T) {
	rt, path := newReloadRuntime(t)
	before, _ := config.Load(path)
	next := before
	next.Healthcheck.ActiveInterval = config.Duration(7 * time.Second)
	yamlText, _ := next.Marshal()

	result, err := rt.Reload(context.Background(), yamlText, false)
	if err != nil { t.Fatalf("Reload() error = %v", err) }
	if !result.Applied { t.Fatalf("Applied = false: %+v", result) }
	if result.RequiresConfirmation { t.Fatal("in-memory change asked for confirmation") }
	if rt.config().Healthcheck.ActiveInterval != config.Duration(7*time.Second) {
		t.Fatal("running config not updated")
	}
	onDisk, _ := config.Load(path)
	if onDisk.Healthcheck.ActiveInterval != config.Duration(7*time.Second) {
		t.Fatal("applied change not persisted")
	}
}

func TestReloadDisruptiveRequiresConfirmation(t *testing.T) {
	rt, path := newReloadRuntime(t)
	before, _ := config.Load(path)
	next := before
	next.SOCKS5.Port = 1081
	yamlText, _ := next.Marshal()

	result, err := rt.Reload(context.Background(), yamlText, false)
	if err != nil { t.Fatalf("Reload() error = %v", err) }
	if result.Applied { t.Fatal("unconfirmed disruptive change was applied") }
	if !result.RequiresConfirmation { t.Fatal("expected confirmation request") }
	if len(result.Disruptive) == 0 { t.Fatal("no disruptive item listed") }
	if rt.config().SOCKS5.Port != before.SOCKS5.Port {
		t.Fatal("running config changed without confirmation")
	}
	onDisk, _ := config.Load(path)
	if onDisk.SOCKS5.Port != before.SOCKS5.Port {
		t.Fatal("file changed without confirmation")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -run 'TestReloadApplies|TestReloadDisruptive'`
Expected: FAIL — signature mismatch.

- [ ] **Step 3: Implement**

`Reload(ctx, yamlText string, confirm bool)`:
1. parse candidate; validate backend ID (unchanged).
2. classify changes; if any `classRestartOnly` → keep them in `RestartRequired`
   and continue (they are simply not applied).
3. if any `classDisruptive` and `!confirm` → return `RequiresConfirmation=true`
   with `Disruptive` details, `Applied=false`, nothing written or applied.
4. build the daemon config, obtain a replacement core when `core.type` or
   `core.binary` changed, call `service.Reconfigure`.
5. on success persist with `config.WriteFile`, update `cfgNow`, revision,
   apply state `APPLIED`, and return the disruptive list.
6. on `Reconfigure` failure restore the previous config via `Reconfigure` with
   the old values, return the error, state `VALIDATION_FAILED`.

Logging level: when `Options.LoggerLevel` is set, apply `logging.level` live by
calling `Set`; otherwise report it restart-required.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/app
git commit -m "feat(app): apply configuration live behind a disruptive-change gate"
```

---

### Task 5: Core replacement for `core.type`/`core.binary`

**Files:**
- Modify: `internal/app/config.go`
- Test: `internal/app/reload_core_test.go`

**Interfaces:**
- Consumes: `registry.Open`, `Service.Reconfigure` replacement parameter.
- Produces: unchanged public surface.

- [ ] **Step 1: Write the failing test**

```go
func TestReloadCoreBinaryKeepsOldCoreOnFailure(t *testing.T) {
	rt, path := newReloadRuntime(t)
	before, _ := config.Load(path)
	next := before
	next.Core.Binary = "/nonexistent/mihomo"
	yamlText, _ := next.Marshal()

	_, err := rt.Reload(context.Background(), yamlText, true)
	if err == nil { t.Fatal("expected failure opening the new core") }
	if rt.config().Core.Binary != before.Core.Binary {
		t.Fatal("failed replacement changed the active core binary")
	}
	if rt.service == nil { t.Fatal("daemon service lost") }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -run TestReloadCoreBinaryKeepsOldCoreOnFailure`
Expected: FAIL.

- [ ] **Step 3: Implement**

Open the replacement core with `registry.Open` before touching live state. Pass
it to `Reconfigure`. Stop the previous core only after `Reconfigure` succeeds.
On failure close the new core and return the error with the old core intact.

- [ ] **Step 4: Run test to verify it passes**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/app -run TestReloadCore -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/app
git commit -m "feat(app): support live core replacement with rollback"
```

---

### Task 6: RPC and CLI surface

**Files:**
- Modify: `api/proto/kurcl/v1/config.proto`
- Regenerate: `api/gen/**`
- Modify: `internal/rpc/config_service.go`, `internal/rpc/contract/contract.go`, `internal/rpc/rpctest/fake.go`
- Modify: `internal/cli/config.go`
- Test: `internal/rpc/config_reload_confirm_test.go`, `internal/cli/config_reload_confirm_test.go`

**Interfaces:**
- Consumes: Task 4 `Reload`.
- Produces: `ReloadConfigRequest.confirm_disruptive`, `ReloadConfigResponse.requires_confirmation`, `ReloadConfigResponse.disruptive`; `client.API.ReloadConfig(ctx, yaml, confirm)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestReloadConfigRequiresConfirmationOverRPC(t *testing.T) {
	fake := rpctest.New()
	fake.ReloadResult = contract.ReloadResult{
		RequiresConfirmation: true,
		Disruptive:           []string{"socks5.listener: existing connections will be closed"},
	}
	server := &configServer{deps: contract.Dependencies{Config: fake}}
	resp, err := server.Reload(context.Background(), &kurclv1.ReloadConfigRequest{})
	if err != nil { t.Fatal(err) }
	if !resp.GetRequiresConfirmation() || len(resp.GetDisruptive()) != 1 {
		t.Fatalf("response = %+v", resp)
	}
}
```

CLI: `config reload` without `--yes` on a non-TTY must exit non-zero and print
the disruptive list.

- [ ] **Step 2: Run tests to verify they fail**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/rpc ./internal/cli -run Reload`
Expected: FAIL.

- [ ] **Step 3: Implement proto, plumbing and CLI**

`make generate`. Map the new fields. `config reload --yes` passes confirm=true;
without it, on a non-TTY print the disruptive list and return an error; on a TTY
prompt `Apply and break connections? [y/N]`. `config set --apply` saves then
takes the same path.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/rpc ./internal/cli ./api`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api internal/rpc internal/cli pkg/client
git commit -m "feat(rpc,cli): confirm disruptive config reloads"
```

---

### Task 7: TUI confirmation, docs, integration proof

**Files:**
- Modify: `internal/tui/pages/settings/modal.go`, `internal/tui/pages/settings/update.go`, `internal/tui/app.go`
- Modify: `internal/tui/pages/page.go`, `internal/tui/fixtures/client.go`
- Modify: `README.md`
- Test: `internal/tui/reload_confirm_test.go`, `tests/integration/config_reload_test.go`

**Interfaces:**
- Consumes: Task 6 RPC.
- Produces: unchanged.

- [ ] **Step 1: Write the failing tests**

TUI: a `reloadConfigResultMsg` carrying `requires_confirmation` pushes a
`confirmModal` whose detail lists every disruptive item; confirming re-issues
the reload with confirm=true.

Integration: start the real daemon with the fake core, change
`healthcheck.active_interval` via `ReloadConfig(confirm=true)`, assert
`applied=true`, the daemon status reflects the new interval, and a following
`socks5.port` change without confirm returns `requires_confirmation` and leaves
the port unchanged.

- [ ] **Step 2: Run tests to verify they fail**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui ./tests/integration -run 'Reload|Confirm'`
Expected: FAIL.

- [ ] **Step 3: Implement TUI + docs**

Extend the existing reload confirm dialog with the disruptive list and a second
call carrying confirm. Update README reload section: reload now applies live;
listener/core changes ask first and break connections.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui ./tests/integration -race`
Expected: PASS.

- [ ] **Step 5: Full gate**

Run: `go build ./... && go vet ./... && TMPDIR=/tmp/opencode/k go test ./... && TMPDIR=/tmp/opencode/k go test -race ./...`
Expected: all PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/tui tests/integration README.md
git commit -m "feat(tui,docs): surface disruptive reload confirmation"
```
