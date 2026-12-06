# Traffic capability closure (real missing-core truthfulness)

Status: implemented; ready for independent review and a fresh real-daemon capture.

## Symptom

The real-daemon capture `D-REAL-overview-120x40` showed

```text
Traffic metrics not supported by this core
```

while `D-REAL-settings-diagnostics-120x40` simultaneously showed

```text
traffic   SUPPORTED   UNKNOWN   VERSION_DETECTION_FAILED: mihomo.VersionCheck: …
```

The same missing Mihomo binary was therefore classified as both
"unsupported" and "supported but unavailable".

## Root cause

`daemon.Service.Snapshot` read capabilities and then discarded the read error:

```go
capabilities, _ := s.core.Capabilities(ctx)
diagnostics, _ := s.CoreDiagnostics(ctx)
monitor, _ := s.monitorCapabilitiesWith(ctx, capabilities, diagnostics)
```

When `mihomo -v` fails, the Mihomo adapter cannot verify the pinned version and
`Capabilities` returns an error instead of a capability set. The zero-value
`core.Capabilities` has `Streams.Traffic == false`, so the legacy bool
projection produced `UNSUPPORTED / BLOCKED / CAPABILITY_UNSUPPORTED` for
`Status.TrafficStream`.

`CoreDiagnostics` uses the adapter's `DiagnosticsProvider` inventory instead,
which truthfully reports `SUPPORTED / UNKNOWN / VERSION_DETECTION_FAILED`.
That typed inventory is what the diagnostics page rendered, so the two
projections disagreed.

## Fix (typed inventory is the source of truth)

`internal/daemon/diagnostics.go`

- `typedCapabilityStatus(name, supported, diagnostics)` prefers the adapter's
  typed `Diagnostics.Capabilities` entry and falls back to the legacy bool only
  when the adapter did not report that stream.
- `monitorCapabilitiesWith` now projects `TrafficStatus` through that helper.
  `MonitorCapabilities.Traffic` is derived from the typed support
  (`!= UNSUPPORTED`) so an unreadable capability is not advertised as a hard
  unsupported stream, while a genuinely unsupported backend stays `UNSUPPORTED`.
- The core capability contract and wire fields are unchanged.

`internal/tui/pages/overview/model.go`

- `ratesLine` and `trafficPanel` now render typed unavailable states instead of
  falling through to "measuring… (first sample)":
  - `UNKNOWN` → `Traffic unavailable — <reason>`
  - `ERROR` → `Traffic error — <reason>`
  - `BLOCKED` → `Traffic blocked — <reason>` (already present in the panel,
    added to the compact line)
- `SUPPORTED` remains "measuring" only until a real positive-interval sample
  arrives. No rate or traffic data is synthesized for unknown/unavailable.

`internal/tui/viewmodel` required no production change: it already copies the
typed `Status.TrafficStream` into `Snapshot.Traffic`.

## Regression tests

Added red-before-green coverage:

- `internal/daemon/traffic_capability_test.go`
  - `TestSnapshotPreservesSupportedUnknownTrafficWhenCapabilitiesUnreadable`
    models the real missing-binary adapter (`Capabilities` errors, diagnostics
    reports `traffic SUPPORTED/UNKNOWN/VERSION_DETECTION_FAILED`) and asserts
    `Snapshot.Status.TrafficStream` and `MonitorCapabilities` preserve it.
  - `TestSnapshotKeepsUnsupportedTrafficForUnsupportedBackend` asserts a
    backend with `Streams.Traffic == false` still projects
    `UNSUPPORTED / BLOCKED / CAPABILITY_UNSUPPORTED`.
- `internal/tui/viewmodel/project_test.go`
  - `TestProjectPreservesSupportedUnknownTraffic` asserts the projection keeps
    `SUPPORTED/UNKNOWN` with the actionable reason and no valid rate.
- `internal/tui/pages/overview/model_test.go`
  - `TestTrafficUnknownAvailabilityShowsReasonNotMeasuring` asserts both the
    wide panel and stacked rates line say "Traffic unavailable" with the
    reason, and never "measuring" or "not supported by this core".

Commands:

```sh
go test ./internal/daemon ./internal/rpc/... ./internal/tui/viewmodel ./internal/tui/pages/overview ./internal/tui/fixtures ./internal/tui/pages/settings -count=1
go test -race ./internal/daemon ./internal/rpc ./internal/tui/viewmodel ./internal/tui/pages/overview ./internal/tui/fixtures -count=1
```

## Render and fixture impact

- Fixture golden renders are unchanged: no fixture uses
  `SUPPORTED/UNKNOWN`, and the unsupported (`F13`) and stopped traffic
  fixtures keep their existing branches.
- Real-daemon production render changes for the missing-core case: the overview
  now says `Traffic unavailable — mihomo.VersionCheck: unavailable: …` instead
  of `Traffic metrics not supported by this core`.
- Because this is a source change, the parent must recapture the real-daemon
  D-REAL artifacts; if the UI production render is considered changed, rebuild
  the fixture matrix after review.
