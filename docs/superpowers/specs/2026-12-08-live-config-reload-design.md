# Live configuration reload — design

Date: 2026-12-08
Status: awaiting approval

## Intent

`kurctctl config reload` and `kurctctl config set` currently only validate a
candidate and answer `restart_required`. The operator must restart
`kurcld.service` to apply anything. This design makes a reload actually apply
the configuration to the running daemon, and gates the one class of change that
tears down connections (reloading/restarting mihomo) behind an explicit
confirmation that says so.

## Why the current behaviour exists

The refusal is deliberate, not a bug. `internal/app/config.go` states that the
daemon's policy is "fixed at construction", and three components are built once
with configuration baked in:

- `healthcheck.Checker` and `healthcheck.Scheduler` (probe targets, intervals,
  thresholds)
- `selector.Selector` (timeout, cooldown, failback)
- the subscription `Manager` (fetch limits, intervals, proxy)

The core instance, the RPC server and the logger are likewise fixed. 53 call
sites read `s.cfg` directly, which is safe today only because it never changes.

## Approaches considered

**A. Atomic config pointer + component rebuild inside the running daemon.**
Make the daemon config swappable, rebuild the three components from the new
config, swap them on the control-loop goroutine, then let the existing
reconcile path apply listener and capacity changes through the core. Keeps one
process, one socket, one event stream.

**B. Self-restart the daemon process** (`exec` itself with the new config).
Rejected: it drops every RPC stream and the TUI session, which is exactly the
disruption the request is trying to avoid, and it cannot report the outcome of
the apply.

**C. Delegate to systemd** (`systemctl --user restart kurcld`). Rejected: same
disruption as B, plus it makes the daemon depend on a service manager and fails
outside systemd.

A is the only approach that meets the intent. It is the design below.

## Design

### 1. The daemon config becomes atomically swappable

`Service.cfg Config` becomes `atomic.Pointer[Config]` with a `s.config()`
accessor. All 53 reads move to the accessor. An atomic pointer keeps reads
lock-free and guarantees no torn config; it adds no lock-ordering constraint to
the control loop.

### 2. One serialized reconfigure operation

New `Service.Reconfigure(ctx, next Config, newCore core.Core) error`, executed
on the control-loop goroutine through the existing `submit`, so it can never
interleave with a reconcile round:

1. Validate `next` and build the new `Checker`, `Selector` and `Scheduler`
   *before* touching live state. Any failure returns here with nothing changed.
2. Stop the old scheduler (no probe goroutines survive the swap).
3. Swap `core` (when a replacement is supplied), `checker`, `sel`, `sched` and
   the config pointer.
4. Start the new scheduler and seed it from the current eligible set and active
   node.
5. Trigger a reconcile so a changed listener or `max_nodes` reaches the core.

All-or-nothing: steps 1 and 2 are reversible by doing nothing, and steps 3–5
cannot fail in a way that leaves half the components swapped.

### 3. Change classification

The composition layer compares old and new `config.Config` and classifies each
difference. The class decides whether confirmation is needed and what is
reported:

| Change | Class | Behaviour |
|---|---|---|
| `logging.level` | in-memory | applied live |
| `logging.format` | restart-only | reported, not applied (a `slog.Logger`'s handler cannot be swapped after it is handed out) |
| `healthcheck.*` | in-memory | checker + scheduler rebuilt |
| `selector.*` | in-memory | selector rebuilt |
| `subscriptions.*` | in-memory | manager options rebuilt |
| `socks5.listen` / `socks5.port` | **disruptive** | core reload; existing connections close |
| `core.max_nodes` | **disruptive** | core reload; probe listeners re-prepared |
| `core.type` / `core.binary` | **disruptive** | new core instance; mihomo process restarts |
| `daemon.auto_connect` | startup-only | reported, not applied (first-initialization semantics) |

### 4. Confirmation gate

Disruptive changes never apply silently.

- `ReloadConfigRequest` gains `confirm_disruptive bool`.
- `ReloadConfigResponse` gains `requires_confirmation bool` and
  `disruptive []string`, each entry naming the setting and what it breaks
  (for example `socks5.port: existing connections through the listener will be closed`).
- When a disruptive change is planned and confirmation is absent, **nothing is
  applied or written**; the response lists what would break.
- `kurctctl config reload` prints that list and requires `--yes`; on a TTY it
  asks first. `kurctctl config set` keeps its save-only behaviour and gains
  `--apply` to take the same path.
- The TUI's reload confirmation dialog lists the disruptive items before the
  user confirms, and the existing routing/mode dialogs stay unchanged.

### 5. Truthful apply state

`APPLIED` now means the running daemon really uses the new values.
`RESTART_REQUIRED` is reserved for `logging.format` and `daemon.auto_connect`,
with the reason naming the setting.

### 6. Failure and rollback

- Validation or component-build failure: nothing applied, previous config and
  components untouched, error returned to the caller.
- Core reload/start failure after the swap: restore the previous config and
  rebuild the previous components, then fail closed exactly as the existing
  reconcile path does. The daemon never reports `APPLIED` for a failed apply.
- A core replacement keeps the old core alive until the new one starts
  successfully; on failure the old core and config are retained.

### 7. Persistence

A confirmed, successful apply writes the candidate atomically to the config
file with the existing `config.WriteFile` (0600, private directory). An
unconfirmed or failed apply writes nothing.

## Non-goals

- Hot-swapping the RPC server, its socket, or the event stream.
- Hot-changing `daemon.auto_connect` or `logging.format` (reported instead).
- Reloading the configuration file automatically on file change; reload stays
  an explicit operator action.
- Changing the existing rule that policy/mode changes never implicitly reload
  the core. This design adds an explicit operator-initiated reload, not an
  automatic one.

## Risks

- **Connection loss on listener change** is real and is why it is gated behind
  an explicit confirmation naming it.
- **Component swap races** are contained by running the whole reconfigure on
  the control-loop goroutine and stopping the old scheduler before the swap.
- **Core replacement** is the riskiest path; it keeps the old core until the new
  one is ready and rolls back on failure.

## Testing

- Unit: change classification for every setting, including the disruptive and
  restart-only cases.
- Unit: confirmation gate returns nothing applied and names each disruptive item.
- Integration: apply a healthcheck interval change and observe the scheduler use
  it; apply a selector change and observe the new timeout.
- Integration: apply a listener change, verify the core reloads and a new
  connection works on the new port.
- Integration: failed apply (invalid core binary) leaves the previous config,
  components and connection intact.
- Integration: unconfirmed disruptive reload changes nothing on disk or in
  memory.
