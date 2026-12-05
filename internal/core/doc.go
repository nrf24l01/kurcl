// Package core defines Kurcl's backend-neutral proxy core contracts.
//
// A Core is a single managed proxy engine. Domain services depend only on this
// package plus internal/node; concrete adapters (for example internal/core/mihomo)
// implement these contracts and are imported only by the composition root.
//
// Lifecycle semantics:
//   - Validate is side-effect free. It checks a RuntimeConfig without mutating
//     the running core.
//   - Start blocks until the core is ready to serve production traffic or the
//     context ends. Readiness includes a usable, verified production listener.
//     A nil error means Status reports StateReady. Start is not called twice.
//   - Reload validates first. Unless Capabilities.Reload.Atomic is true and
//     ReloadDisruptsSessions is false, callers must assume existing application
//     sessions may be disrupted. On error the last working config remains active.
//   - Stop is idempotent, stops owned subprocesses, closes production listeners
//     and closes all Watch channels. Stop must be safe after a failed Start.
//   - Status is a point-in-time snapshot and never blocks on network I/O.
//   - Select/Selected/Reject operate on production routing. Reject means
//     fail-closed: application traffic must not be routed directly. If a backend
//     cannot safely reject, Capabilities.Reject.Supported is false and the
//     adapter must stop the listener instead (Capabilities.Reject.StopsListener).
//
// Cancellation and channel semantics:
//   - Every context-aware method honors ctx. Cancellation returns an error for
//     which IsCanceled is true; deadline expiry returns an error for which
//     IsTimeout is true.
//   - Probe returns a ProbeResult for target-level failures (timeout, TLS, DNS,
//     unexpected status) and a Go error only for core/contract failures.
//     ProbeResult.Failure carries the safe category. Probe never changes the
//     production selection.
//   - Watch channels are bounded by the adapter. If a consumer cannot keep up,
//     the adapter may drop samples, close the channel, or emit a resync signal;
//     it must never block the core. Channels close when ctx ends or the core
//     stops. Callers must resnapshot after a closed stream.
//   - Select is not complete until Selected reports the same node ID. Callers
//     must call Reject if confirmation fails.
//   - Unsupported optional capabilities return ErrUnsupported and must be visible
//     in Capabilities. They are never silently simulated.
package core
