# Mihomo adapter traffic fix — native totals, not blips

Date: 2026-12-06 (UTC)
Owner scope: `internal/core/mihomo` traffic stream + tests and this report only.
Neutral `core.TrafficSample`, daemon pump/session counters, RPC and UI are owned
by the API/TUI worker. No proto/RPC/daemon/app/cli/tui/`go.mod` edits here.
Pinned core: `Mihomo Meta v1.19.34 linux amd64 with go1.26.11` (verified
`/tmp/opencode` binary; never the system `v1.19.3`).

## Defect (source-verified)

Pinned v1.19.34 `GET /traffic` emits one JSON object per ~1 s:

```json
{"up":123,"down":456,"upTotal":789012,"downTotal":345678}
```

- `hub/route/server.go` (`type Traffic`, `traffic()`): keys are exactly `up`,
  `down`, `upTotal`, `downTotal` (camelCase); the handler runs on its own
  `time.NewTicker(time.Second)` and reads `t.Now()` + `t.Total()`.
- `tunnel/statistic/manager.go`: `Now()` returns `uploadBlip`/`downloadBlip`,
  which `handle()` sets to the bytes accumulated in the last ~1 s window;
  `Total()` returns the true cumulative `uploadTotal`/`downloadTotal`. The
  handler ticker and the statistic ticker are independent, so a blip can be
  duplicated or skipped.

The adapter previously parsed only `up`/`down` and treated them as per-sample
deltas, discarding `upTotal`/`downTotal`. Summing blips drifts from the source
truth on duplicate/skipped ticks, and a blip paired with a larger real interval
under-reports the rate.

## Fix (aligned to `docs/redesign/TRAFFIC-CONTRACT.md`)

`internal/core/mihomo/streams.go` now:

- parses `upTotal`/`downTotal` as `*int64` so "key absent" is distinguishable
  from a real `0`;
- **primes** on the first valid sample: emits a metadata-only sample with
  `UpBytes=0`, `DownBytes=0`, `Interval=0`, `HasTotals=true`, `UpTotal`,
  `DownTotal`, `CounterEpoch` — never the process lifetime total as a delta;
- for later samples emits `UpBytes/DownBytes = total - prevTotal`, ignoring the
  `up`/`down` blips entirely (no double counting, no blip summing);
- keeps `Interval` as the real elapsed between emitted sample timestamps, so a
  skipped tick yields a larger interval and a correct rate, never a hardcoded
  1 s;
- on a counter decrease (core restart / statistic reset) sets
  `CounterReset=true`, increments `CounterEpoch` once per sample, and uses the
  new total as the delta (new baseline, no unsigned underflow);
- skips samples whose totals are missing or negative instead of guessing zero;
  the baseline is not advanced, so the next valid sample covers the gap with
  real bytes and a real interval;
- treats equal totals as a valid zero delta over a real interval (duplicate blip
  is not a reason to fabricate or drop data);
- leaves `SessionUpBytes`/`SessionDownBytes` at zero (daemon-owned).

## Measured-units proof (real pinned core, local Shadowsocks)

`TestMihomoTrafficTotalsMatchRealBytes` (opt-in, `MIHOMO_BINARY`) starts the
pinned binary with one local Shadowsocks node, selects it, opens the raw
`/traffic` stream and the adapter stream, then performs 3 HTTPS GETs through the
production SOCKS listener to a local counting TLS target returning 32 KiB each.

Measured (two identical `-race` runs):

```text
application_down = 98304 bytes        (3 x 32768)
raw downTotal delta = 106737 bytes    (backend bytes incl. TLS/HTTP overhead)
adapter DownBytes sum = 106737 bytes  (exactly the raw total delta)
adapter UpBytes sum = 4926 bytes
samples = 2
```

This proves the unit is backend byte counters (>= application payload, includes
core/protocol overhead), that the adapter derives deltas from the native totals,
and that the sum of emitted deltas equals the source total delta (no blip
drift). The test also asserts the priming sample is zero-delta with `Interval=0`
and every later sample has a positive real interval.

Source-shape and lifecycle unit tests (mock controller body):

- `TestTrafficDifferDiffsNativeTotals` — priming metadata, true deltas, blips
  ignored, duplicate totals as zero delta, real interval.
- `TestTrafficDifferSkipsMissingTotalsWithoutFakeZeros` — missing `upTotal`
  skipped; next sample spans the gap (300/300 over 3 s).
- `TestTrafficDifferHandlesCounterReset` — decrease yields new baseline,
  `CounterReset`, `CounterEpoch`, no underflow.
- `TestTrafficDifferRejectsInvalidTotals` — negative totals skipped.
- `TestTrafficDifferZeroTotalsAreValid` — present zero is real data.
- `TestTrafficStreamEmitsTotalDeltasAfterPriming` — priming then delta over the
  real HTTP stream; context cancel closes the channel.
- `TestTrafficStreamSkipsMalformedAndMissingTotals` — malformed/missing lines
  skipped, deltas still span them.
- `TestTrafficSampleFromPinnedSourceShape` — exact camelCase `upTotal`/
  `downTotal` keys.

## Scoped gates

```text
go vet ./internal/core/mihomo                                  PASS
go test -count=1 ./internal/core/mihomo                        PASS
go test -race -count=1 ./internal/core/mihomo                  PASS
MIHOMO_BINARY=... go test -race -count=2 \
  -run TestMihomoTrafficTotalsMatchRealBytes ./internal/core/mihomo   PASS
```

## Hand-off / limits

- `docs/redesign/TRAFFIC-CONTRACT.md` and the additive
  `core.TrafficSample` fields (`HasTotals`, `UpTotal`, `DownTotal`,
  `CounterReset`, `CounterEpoch`) are published and owned by the API worker;
  the adapter populates them as specified.
- Daemon session counters, the pump close-on-EOF fix (P2-A), RPC and the TUI
  sparkline remain API/TUI-owned. This change supplies correct deltas, totals
  and intervals; it does not edit those layers.
- Missing totals are treated as unknown (sample skipped), never guessed. The
  pinned version gate requires v1.19.34, which always sends both totals.
- No remote endpoint was contacted; the Hysteria2 pin work is untouched and
  remains fail-closed on the known user-pin mismatch.
- No real user values are used in tests; fixtures are synthetic.
