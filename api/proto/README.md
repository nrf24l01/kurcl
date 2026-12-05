# kurcl.v1 API

The daemon, CLI and TUI share this protobuf package over a Unix-domain socket.

Files:

| File | Services / purpose |
|---|---|
| `common.proto` | Shared node, subscription, health, event, traffic, log, error types |
| `daemon.proto` | `DaemonService`: status/snapshot and connect lifecycle |
| `node.proto` | `NodeService`: list/get/add/select/enable/disable and streaming test |
| `subscription.proto` | `SubscriptionService`: CRUD, enable/disable and streaming refresh |
| `core.proto` | `CoreService`: status, version, capabilities, restart |
| `config.proto` | `ConfigService`: redacted config and reload |
| `monitor.proto` | `MonitorService`: sequenced events, traffic and logs |

Wire package: `kurcl.v1`.
Generated Go package: `github.com/Technik12345/kurcl/api/gen/kurcl/v1`.

## Typed errors

Methods return standard gRPC status codes. An `ErrorDetail` (with stable
`ErrorCode`, operation, retryability and optional field errors) may be attached
as a status detail. Clients must switch on code, never parse message text.

`FieldError.rejected_value` must never contain raw credentials, tokens,
subscription URLs or URIs. Omit it and set `redacted = true` when the rejected
value is sensitive. `NodeConnection.headers` and `protocol_options` are display
metadata; servers must redact sensitive values before populating them.

## Streams and resync

`MonitorService` streams start from `EventCursor`. If replay is unavailable or a
sequence gap is detected, the server emits `ResyncRequired`; clients call
`DaemonService.GetSnapshot` and resume from the snapshot cursor. Server-streaming
operations (`NodeService.Test`, `SubscriptionService.Refresh`, monitor watches)
honor client cancellation.

## Generation

Committed bindings were generated with:

- `protoc` 36.1
- `protoc-gen-go` v1.36.9
- `protoc-gen-go-grpc` v1.5.1

From the repository root:

```sh
make generate
```

The equivalent command is in the `Makefile`. `make tools` installs the pinned Go
plugins. Generated files must not be edited by hand.
