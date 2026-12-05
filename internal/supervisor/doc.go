// Package supervisor owns the generic lifecycle of a managed subprocess.
//
// It is deliberately backend-neutral: it knows nothing about proxy YAML,
// controller APIs or protocol adapters. It provides:
//
//   - start/stop with process-group termination (SIGTERM, then SIGKILL),
//   - a readiness callback that runs after every spawn,
//   - bounded exponential restart backoff, reset after sustained uptime,
//   - bounded, redacted and length-limited stdout/stderr handling,
//   - best-effort lifecycle events for observers.
//
// Events and output are bounded. Consumers must resnapshot state after a gap;
// the supervisor never blocks a child process on a slow observer.
package supervisor
