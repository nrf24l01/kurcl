# Traffic source contract (neutral core → daemon → RPC → UI)

Status: exact hand-off contract between the API/daemon owner and the Mihomo
adapter owner. This is additive; existing wire fields keep their meaning.

## Source facts (pinned Mihomo v1.19.34)

`GET /traffic` emits one JSON object per ~1 s with:

```json
{"up":123,"down":456,"upTotal":789012,"downTotal":345678}
```

- `up`/`down` are bytes accumulated in the last statistic window (~1 s). They
  are **not** deltas from the previous `/traffic` emission, and the endpoint and
  statistic manager use independent tickers, so a blip can be duplicated or
  skipped.
- `upTotal`/`downTotal` are true monotonic cumulative counters for the core
  process lifetime.

## Neutral `core.TrafficSample` fields

| Field | Set by | Meaning |
|---|---|---|
| `At` | adapter | Source/observation timestamp used for interval math. |
| `UpBytes` / `DownBytes` | adapter | **True delta** since the previous emitted sample. Never a raw 1 s blip. |
| `Interval` | adapter, else daemon | Actual elapsed between `At` values. `0` = unknown (first sample / stream restart). Daemon fills it only from sample timestamps when the adapter left it zero; it never substitutes client time. |
| `HasTotals` | adapter | True when `UpTotal`/`DownTotal` are valid monotonic counters. |
| `UpTotal` / `DownTotal` | adapter | Source-native cumulative counters. |
| `CounterReset` | adapter | True on the sample where the source counters restarted (core restart). |
| `CounterEpoch` | adapter | Monotonic epoch, incremented on each reset. Optional; daemon also detects decreases. |
| `SessionUpBytes` / `SessionDownBytes` | daemon | Coherent daemon session counters. Adapters leave zero. |
| `ActiveConnections` | adapter | Optional; zero when unknown. |

## Adapter rules (Mihomo)

1. Parse `upTotal`/`downTotal` as well as `up`/`down`.
2. Prime on stream start: remember the first totals; emit the first sample with
   `UpBytes/DownBytes = 0`, `HasTotals = true`, and `Interval = 0` (unless a
   previous sample exists in the same stream). Never emit the whole lifetime
   total as a delta.
3. For later samples: `UpBytes = upTotal - prevUpTotal`, same for down. If a
   total decreased, set `CounterReset = true`, increment `CounterEpoch`, and set
   the delta to the new total (bytes since reset).
4. Keep `Interval` as the actual elapsed between emitted samples (source tick or
   sample timestamps), never a hardcoded 1 s if a tick was skipped.
5. Do not derive session counters in the adapter.

## Daemon rules

- One pump; session counters are updated once per sample from totals when
  `HasTotals` (difference, with reset re-basing), else from the delta. Repeated
  identical totals add zero. First totals sample primes without adding the
  core-lifetime total.
- If the pump restarts within the same daemon and totals continued, the gap
  difference is counted once; if totals reset, the new total is added as a new
  epoch. Session counters never reset because a subscriber connected/cancelled.
- When the core stream ends, the pump closes every subscriber channel (RPC EOF)
  so clients resubscribe with bounded backoff; a later subscriber starts a new
  pump and resumes real data.

## UI rules

- Rate = `UpBytes / Interval` only when `Interval > 0`. If `Interval == 0`, show
  the sample as priming/unknown, never divide by a substitute value.
- Use `SessionUpBytes/SessionDownBytes` for session totals; never sum rates or
  blips client-side.

## Example fixture (source-shaped, synthetic)

```text
t=0.0  up=10   down=20   upTotal=100  downTotal=200   (prime)
t=1.0  up=10   down=20   upTotal=110  downTotal=220   delta 10/20, interval 1s
t=2.0  up=10   down=20   upTotal=120  downTotal=240   duplicate blip, delta 10/20
t=4.0  up=10   down=20   upTotal=130  downTotal=260   skipped tick, interval 2s, delta 10/20
t=5.0  up=5    down=5    upTotal=5    downTotal=5     counter reset, delta 5/5
```
