# Stage 3 Report — Storage, Parsers, Subscriptions, Config

Date: 2026-12-05
Status: **Stage 3 complete** (TASK §17 item 3). The Kurcl MVP is **not** complete.

## Scope delivered

- `internal/storage`: neutral persistence contract (no SQL, daemon or core-adapter
  imports).
- `internal/storage/sqlite`: pure-Go SQLite implementation, private DB/WAL files,
  versioned embedded migrations, pool/source semantics, desired state, last
  selection and health persistence.
- `migrations/`: versioned SQL (`0001_initial.sql`, `0002_health.sql`) embedded with
  `go:embed` and recorded in `schema_migrations` (schema version 2).
- `internal/subscription/parser`: URI-list, base64 and allowlisted Clash/Mihomo YAML
  parsing into `internal/node` connections.
- `internal/subscription`: bounded HTTP fetching, retry policy, transactional
  refresh, refresh-all concurrency, manual import and redacted views.
- `internal/config`: strict YAML, XDG paths, documented defaults, validation,
  atomic private writes and redacted view.
- `configs/config.sample.yaml`: complete example matching TASK defaults.
- Tests for migrations, permissions, dedup, source removal, transactional failure,
  persisted disconnect, parser fixtures (including malformed/unknown/escaped/base64/
  YAML cases), fetch limits and redaction.

Explicitly **not** implemented here: daemon reconciliation, refresh scheduling
(Stage 4), RPC server/client (Stage 5), CLI/TUI (Stages 5–6), systemd/install
(Stage 7). No remote protocol interoperability claim is made.

## Public APIs

### `internal/storage`

Types: `DesiredConnectivity` (`DesiredConnected`, `DesiredDisconnected`, `Valid`),
`Subscription` (`RedactedURL`, `Redacted`), `NodeRecord`, `RefreshCommit`,
`DeleteSubscriptionResult`, `HealthRecord`, `Store`.

Functions: `RedactURL`; sentinels `ErrNotFound`, `ErrConflict`, `ErrInvalid`.

`Store` methods: `Close`, `SchemaVersion`, `InitDesiredConnectivity`,
`DesiredConnectivity`, `SetDesiredConnectivity`, `LastSelectedNode`,
`SetLastSelectedNode`, `CreateSubscription`, `GetSubscription`,
`ListSubscriptions`, `SetSubscriptionEnabled`, `DeleteSubscription`,
`RecordSubscriptionRefresh`, `ApplySubscriptionRefresh`, `AddManualNode`,
`ListNodes`, `Pool`, `GetNode`, `SetNodeEnabled`, `DeleteNode`, `RecordHealth`,
`ListHealth`.

### `internal/storage/sqlite`

`Open(ctx, path, Options) (*DB, error)`, `LatestSchemaVersion`, `DB` methods
implementing `storage.Store`.

Semantics:
- Parent directory is created/enforced `0700`; DB, `-wal` and `-shm` files are
  enforced `0600`.
- SQLite uses WAL, `foreign_keys=ON`, `busy_timeout`, immediate transactions and
  `secure_delete`.
- Migrations apply in one transaction per file and refuse a database newer than the
  binary.
- `InitDesiredConnectivity` uses `INSERT OR IGNORE`, so `auto_connect` applies only
  on first initialization; persisted explicit state always wins.
- Canonical `node.ID` is the deduplication key across sources. `node_sources` is
  many-to-many; a node stays in the effective pool while `manual=1` or an enabled
  subscription references it.
- Refresh validates every node before the transaction, replaces the source's
  associations, upserts nodes, collects orphaned non-manual nodes and clears an
  invalidated last selection atomically. Failure rolls back and preserves the last
  known good membership.
- `ListNodes` materializes and closes its result set before per-node association
  lookups. This is required with `MaxOpenConns=1`; the earlier nested query caused a
  600 s deadlock in `TestSubscriptionRefreshDeduplicatesAndPreservesSourceAssociations`.
- Health results store one latest row per `(node_id, check_type)`; failures keep
  latency absent rather than zero.

### `internal/subscription/parser`

Types: `Format` (`FormatURIList`, `FormatBase64`, `FormatClash`), `Options`,
`DefaultOptions`, `EntryError`, `Result`.
Functions: `Parse(body, opts)`, `ParseURI(raw, opts)`, `ParseClash(body, opts)`.
Errors: `ErrEmptyPayload`, `ErrUnsupportedFormat`, `ErrLimitExceeded`.

Accepted inputs:
- Plain URI lists (`vless`, `vmess`, `trojan`, `ss`, `hysteria2`/`hy2`, `tuic`).
- Base64 lists: standard/URL-safe and padded/raw variants.
- Clash/Mihomo `proxies:` YAML, including documents with unrelated leading keys.

Normalization/preservation:
- VLESS: UUID, flow, encryption, transport (tcp/ws/grpc/http/h2/xhttp/quic/kcp),
  XHTTP path/host/mode, headers, SNI, ALPN order, fingerprint, `allow_insecure`,
  REALITY public key/short ID/`spx`.
- Hysteria2: escaped single-password credentials, SNI, ALPN, `insecure`,
  `salamander`/`gecko` obfuscation with password, up/down Mbps, and mapped
  receive-window/cwnd/MTU/handshake/bbr options. `pinSHA256` and `user:pass`
  authentication are rejected because the pinned backend cannot apply them.
- VMess (base64 JSON), Trojan, Shadowsocks (SIP002 and legacy base64), TUIC
  (represented as TCP, matching the adapter).
- IPv6 brackets, percent-encoded userinfo/path/query, duplicate display names and
  canonical-ID deduplication.

Safety:
- Payload, line and node limits are enforced; control characters, header injection
  and oversized headers are rejected.
- Unknown or security/connectivity-affecting keys are explicit errors, never
  silently dropped (for example unknown XHTTP options, port hopping/ECH, inline
  certificates, Shadowsocks plugins, REALITY without SNI/public key).
- Error reasons never contain raw URIs or credentials.

### `internal/subscription`

Types: `Options`, `AddRequest`, `SubscriptionView`, `RefreshResult`,
`RefreshFailure`, `BatchRefreshResult`, `RefreshProgress`, `Fetcher`,
`FetchOptions`, `FetchResult`, `HTTPOptions`, `HTTPFetcher`.
Functions: `New(store, fetcher, opts) (*Manager, error)`, `NewHTTPFetcher(opts)`.
`Manager` methods: `AddSubscription`, `GetSubscription`, `ListSubscriptions`,
`SetSubscriptionEnabled`, `RemoveSubscription`, `Refresh`, `RefreshAll`,
`ListNodes`, `Pool`, `SetNodeEnabled`, `DeleteNode`, `AddManualNode`.

Semantics:
- `AddSubscription` validates absolute HTTP(S) URLs and stores the raw URL only in
  private storage. Views expose `RedactedURL` (scheme + host only).
- `Refresh` fetches with context/timeouts, bounded response size and bounded
  attempts; parses the complete payload before committing; retains last-known-good
  membership and records a sanitized error on empty/invalid/unsupported payloads.
  Failed attempts preserve the last successful `LastRefresh` timestamp.
- `RefreshAll` refreshes enabled sources with bounded concurrency and serialized
  progress callbacks.
- `AddManualNode` deduplicates against subscription nodes by canonical ID and marks
  the node manual.
- The package imports only `internal/node`, `internal/storage` and
  `internal/subscription/parser`; it has no daemon, core adapter or Mihomo import.

### `internal/config`

Types: `Config`, `DaemonConfig`, `CoreConfig`, `SOCKS5Config` (`Address`),
`SelectorConfig`, `CooldownConfig`, `SubscriptionsConfig`, `HealthcheckConfig`,
`ConnectivityCheck`, `PingCheck`, `LoggingConfig`, `Duration` (`Duration`,
`String`), `Paths`.
Functions: `Default`, `Load`, `LoadOrCreate`, `Parse`, `Marshal`,
`Config.Redacted`, `Config.RedactedYAML`, `WriteFile`, `DefaultPaths`,
`ResolvePaths`.

Semantics:
- Strict decoding rejects unknown fields and multiple YAML documents.
- XDG overrides are honored for config, data, state and runtime paths; relative XDG
  values are rejected.
- SOCKS5 must bind a literal loopback IP; non-loopback bindings are rejected until
  authentication exists.
- Durations require explicit units; numeric durations are rejected.
- Validation covers selector strategy/failback/timeouts, refresh/fetch bounds,
  exactly three health checks, expected statuses, sample counts, aggregation and
  logging.
- `WriteFile` validates before writing, creates a `0700` directory, writes a
  temporary `0600` file, fsyncs and renames atomically; invalid input leaves the
  working file untouched.
- `RedactedYAML` removes the optional subscription proxy URL and is display-only.

## TDD evidence

Tests were written before implementation and observed failing:

- Parser: compile failures for undefined `Result`, `Parse`, `DefaultOptions`,
  `FormatURIList`, `FormatBase64`, `FormatClash`.
- Storage: `no required module provides package .../internal/storage`, then
  undefined `Open`, `LatestSchemaVersion`, storage types.
- Subscription manager: missing `New`, `Manager`, `Options`, `Fetcher`; after the
  first implementation, the test run exposed the `ListNodes` deadlock described
  above, which was fixed by closing rows before association lookups.
- Config: undefined `Default`, `Load`, `Parse`, `Config`, `Duration`, `Paths`.

Then implementation was added until focused tests passed.

## Verification (exact output)

Environment: Go `go1.27.4-X:nodwarf5 linux/amd64`; module directive `go 1.26.0`.

```text
$ go build ./internal/config ./internal/storage/... ./internal/subscription/...
exit 0

$ go test -count=1 -timeout 60s ./internal/config ./internal/storage/... ./internal/subscription/...
?   	github.com/Technik12345/kurcl/internal/storage	[no test files]
ok  	github.com/Technik12345/kurcl/internal/storage/sqlite	0.059s
ok  	github.com/Technik12345/kurcl/internal/subscription	0.366s
ok  	github.com/Technik12345/kurcl/internal/subscription/parser	0.009s
ok  	github.com/Technik12345/kurcl/internal/config	0.010s

$ go vet ./internal/config ./internal/storage/... ./internal/subscription/...
exit 0 (no output)

$ go test -race -count=1 -timeout 120s ./internal/config ./internal/storage/... ./internal/subscription/...
?   	github.com/Technik12345/kurcl/internal/storage	[no test files]
ok  	github.com/Technik12345/kurcl/internal/storage/sqlite	1.886s
ok  	github.com/Technik12345/kurcl/internal/subscription	1.940s
ok  	github.com/Technik12345/kurcl/internal/subscription/parser	1.048s
ok  	github.com/Technik12345/kurcl/internal/config	1.040s

$ go test ./internal/archtest
ok  	github.com/Technik12345/kurcl/internal/archtest	0.002s

$ go mod verify
all modules verified
```

Repository-wide `go test ./...` remains dependent on concurrently owned Stage 4/5
work and was not used as a Stage 3 gate.

## Tests added

Storage: `TestMigrationsAreVersionedAndIdempotent`,
`TestSchemaContainsDocumentedTables`, `TestOpenRejectsNewerSchemaVersion`,
`TestOpenRejectsEmptyPath`, `TestDatabaseAndWALArePrivate`,
`TestDesiredConnectivityInitializesAutoConnectOnce`,
`TestSubscriptionRefreshDeduplicatesAndPreservesSourceAssociations`,
`TestSourceEnableAndRemovalAffectPoolButKeepManualNodes`,
`TestRemovingLastSourcePreservesManualNode`, `TestDisablingNodeClearsLastSelected`,
`TestRefreshRollsBackOnFailureAndRetainsLastKnownGood`,
`TestLastSelectedPersistsAndClearsWhenInvalidated`,
`TestHealthResultsPersistLatestPerCheck`, `TestSubscriptionValidationAndRedaction`.

Parser: `TestParseVLESSXHTTPRealityPreservesEffectiveOptions`,
`TestParseHysteria2EscapedCredentialsAndOptions`, `TestParseBase64Variants`,
`TestParseClashYAMLNormalizesAllowlistedMappings`,
`TestParseRejectsUnknownSecurityAffectingOptions`,
`TestParseRejectsMissingRealitySNI`, `TestParseMalformedAndEmptyPayloads`,
`TestParsePartialFailureReturnsValidNodesAndRejections`,
`TestParseDeduplicatesCanonicalIDs`, `TestParseEnforcesResourceLimits`,
`TestParseRejectsHeaderInjection`, `TestParseClashRejectsUnknownProxyKey`,
`TestParseClashRejectsUnknownXHTTPOption`, `TestParseClashRejectsPortHopping`,
`TestParseClashRejectsDuplicateKeys`, `TestParseClashWithLeadingUnrelatedKeys`,
`TestParseLegacyShadowsocksBase64URI`,
`TestParseVMessTrojanShadowsocksTUIC`, `TestParseURIIPv6AndEscaping`.

Subscription: `TestAddListRemoveSubscriptionRedactsURL`,
`TestRefreshCommitsParsedNodesAndReportsCounts`,
`TestRefreshRetainsLastKnownGoodOnEmptyOrInvalidPayload`,
`TestRefreshPartialPayloadFailsClosedAndRetainsLastKnownGood`,
`TestRefreshAllUsesBoundedConcurrency`,
`TestAddManualNodeDeduplicatesAgainstSubscriptionNodes`,
`TestHTTPFetcherRetriesBounded`,
`TestHTTPFetcherDoesNotRetryClientErrorsAndSanitizesErrors`,
`TestHTTPFetcherEnforcesSizeAndTimeout`,
`TestManagerErrorsAndLogsDoNotLeakSourceURL`,
`TestAddSubscriptionRejectsInvalidURL`,
`TestPersistedDesiredStateAndSelectionAvailableThroughStore`.

Config: `TestDefaultMatchesTaskDefaults`, `TestLoadSampleConfigStrictly`,
`TestParseRejectsUnknownFields`, `TestLoopbackSOCKSBindingIsMandatory`,
`TestDurationParsingAndMarshaling`,
`TestValidationRejectsUnsafeOrUnsupportedValues`,
`TestXDGPathsHonorEnvironmentOverrides`, `TestXDGPathsDefaults`,
`TestLoadOrCreateWritesDefaultsOnce`,
`TestWriteAtomicUsesPrivatePermissionsAndPreservesOnInvalid`,
`TestRedactedYAMLRemovesSecretProxyURL`.

## Decisions and assumptions

- Pure-Go driver pinned to `modernc.org/sqlite v1.49.1` (Go 1.25 directive, compatible
  with this module's `go 1.26.0`). `go mod tidy` was not run while Stage 2/4 work was
  still settling; `go get` updated `go.mod`/`go.sum` and `go mod verify` passes.
- Migrations are forward-only. A binary refuses to open a database with a newer
  schema version.
- The subscription service is neutral: it exposes a `Store` and `Fetcher` boundary
  so the daemon/RPC layer can use it without importing SQLite, Mihomo or daemon code.
- `AddSubscription` does not fetch. The daemon decides when to refresh, which keeps
  network I/O out of persistence and lets RPC progress reflect real work.
- `RemoveSubscription` always preserves manual nodes because TASK defines manual
  imports as pool members independent of sources; the RPC `keep_manual_nodes` flag is
  accepted for compatibility but does not delete manual nodes.
- Base64 detection only accepts decoded content that looks like a URI list or Clash
  document; arbitrary base64 text is rejected as unsupported.
- Advanced options that the node model cannot represent are rejected explicitly
  (Shadowsocks plugins, Hysteria2 port hopping/ECH/`pinSHA256`/`user:pass`,
  inline certificates, unknown XHTTP keys). This is intentional: no silent
  dropping. Mapped common options (`udp`, `tfo`, `mptcp`, `ip-version`,
  `interface-name`, `routing-mark`, `dialer-proxy`), `packetEncoding`, `spx`,
  Hysteria2 advanced options and TUIC options are preserved and covered by the
  parser→adapter contract.
- Intentional empty subscriptions are not supported: an empty or entirely invalid
  payload is a failed refresh and retains the last known good membership. A
  partially invalid payload is also a failed refresh (fail closed) so a transient
  malformed line cannot silently shrink a source. To remove all nodes from a
  source, disable or remove the source instead. The low-level
  `ApplySubscriptionRefresh` can commit an empty membership for tests or explicit
  administrative actions.

## Known limitations

- No refresh scheduler is implemented in this stage; Stage 4 owns periodic refresh.
- Remote VLESS XHTTP/Hysteria2 interoperability is unverified. Parser support is not
  proof of working protocol support.
- VMess/Trojan/Shadowsocks/TUIC mappings are unit-tested but not runtime-tested.
- Hysteria2 `ports`/hop, ECH, realm, `pinSHA256`, `user:pass` and advanced XHTTP
  fields outside the mapped subset are rejected rather than supported.
- No database downgrade or schema repair tooling.
- The `keep_manual_nodes` RPC flag does not delete manual nodes (see decisions).
- Full repository build/test/vet/race remains blocked by concurrently owned stages
  until they land; Stage 3 packages pass explicitly.

## Review remediation (2026-12-06)

Independent review: `docs/reports/stage-3-review.md` (reviewed `653194e`).
Fixed in Stage 3-owned packages only; no adapter/app/daemon/TUI edits.

| Review ID | Fix / evidence |
|---|---|
| P0-1 | Added `docs/reports/parser-adapter-contract.md` and `internal/subscription/parser/contract_test.go`, which parses every fixture, validates each node, and asserts no `Extra` key is outside the declared parser→adapter contract. Parser now emits only mapped common options (`udp`, `tfo`, `mptcp`, `ip-version`, `interface-name`, `routing-mark`, `dialer-proxy`), `packetEncoding`, `spx`, Hysteria2 advanced options, TUIC options and XHTTP extras. Adapter-side allowlist/render remains Stage 2-owned. |
| P0-2 | TUIC is represented as `TransportTCP` in both URI and Clash parsers, matching the adapter; `contract_test.go` asserts TUIC/Hysteria2 use TCP. |
| P0-3 | Stage 3 side: parser no longer emits options the adapter does not accept. `Supports`-implies-render is enforced by the Stage 2 adapter tests (out of Stage 3 scope). |
| P0-4 | `applyTransport` is now a strict per-transport allowlist (`transportAllowedOptions`). `quicSecurity`, `key`, `seed`, `headerType`, `serviceName`, `mode`, `extra` and XHTTP direct keys are rejected on transports where they do not apply. Tests: `TestApplyTransportRejectsInapplicableParameters`, `TestApplyTransportAcceptsApplicableParameters`. |
| P0-5 | Added `core.max_nodes` (default 128, validated 1–100000) to config and `configs/config.sample.yaml`; documented that the stored pool may exceed the runtime cap and must be partitioned by the daemon. Adapter wiring via `FactoryConfig`/`Capabilities.MaxNodes` is Stage 2/app-owned. |
| P1-1 | Hysteria2 `user:pass` userinfo is rejected as not representable; single-password form remains supported. Tests: `TestParseHysteria2RejectsUserPassUserinfo`, `TestParserAdapterContractFixtures`. |
| P1-2 | YAML decoder errors are converted to a safe category plus optional line number; offending backtick scalars are redacted. Manager errors and logs no longer carry YAML scalars. Tests: `TestParseClashDoesNotEchoSecretScalars`, `TestParseClashYAMLTypeErrorHasSafeCategory`, `TestParseClashDoesNotEchoSecretInSyntaxError`, `TestRefreshYAMLErrorDoesNotLeakSecretScalars`. |
| P1-3 | `socks5.listen` parsing now requires a bare literal or exactly one matched bracket pair around IPv6; malformed/nested brackets are rejected and `Address` preserves explicit brackets. Tests: `TestSocksListenRejectsMalformedBrackets`, `TestSocksListenAcceptsBracketedIPv6`. |
| P1-4 | SQLite requires an absolute path, resolves and enforces the parent directory `0700`, creates/chmods the DB file `0600` before opening, and tightens DB/WAL/SHM before and after migrations. Symlinked DB paths are rejected. Tests: `TestOpenRequiresAbsolutePath`, `TestOpenRejectsSymlinkDatabase`, `TestOpenTightensExistingDatabaseBeforeSchemaChecks`, `TestOpenCreatesPrivateWALFiles`. |
| P1-5 | Redirect policy rejects HTTPS→HTTP downgrade, non-HTTP(S) schemes and >5 hops before the target is contacted. Tests: `TestHTTPFetcherRejectsHTTPSDowngradeRedirect`, `TestHTTPFetcherRejectsUnsupportedRedirectScheme`. |
| P1-6 | `NewHTTPFetcherChecked` validates a configured SOCKS5 proxy; invalid proxy configuration fails every fetch and never falls back to direct. `NewHTTPFetcher` retains its signature but returns a fail-closed fetcher. Test: `TestHTTPFetcherRejectsInvalidProxyConfiguration`. |
| P1-7 | `Load` requires an absolute, non-symlink regular file, enforces `0600` on it and `0700` on the resolved parent before reading; oversized files are rejected by stat before reading. `WriteFile` rejects symlinks and relative paths. Tests: `TestLoadEnforcesPrivateExistingConfigAndParent`, `TestLoadRejectsSymlinkConfig`, `TestLoadAndWriteRequireAbsolutePaths`, `TestWriteFileRejectsSymlinkTarget`, `TestLoadRejectsOversizedFileBeforeReading`. |
| P1-8 | Migration `0003_health_in_progress.sql` adds a separate in-progress table. A completed result never overwrites the in-progress marker; an in-progress record never overwrites the last completed state; a later completed result clears the marker. `ListHealth` returns both with `InProgress` set. Test: `TestHealthInProgressIsIndependentOfLastCompleted`. |
| P1-9 | Refresh now fails closed when any entry is rejected; the last known good membership is retained. Test: `TestRefreshPartialPayloadFailsClosedAndRetainsLastKnownGood`. |
| P1-10 | Out of Stage 3 scope (`internal/node` is Stage 1-owned). Recorded as a cross-stage residual. |
| P2 | Typed SQLite unique-constraint detection; bounded keyed refresh locks (`TestKeyedLockerReleasesEntries`); `migrations.Latest` derived from embedded files; config stat-before-read; case-insensitive `vmess://`; UTF-8 BOM handling; Clash transport text control-character validation; `NodeRecord.InPool` reports effective-pool eligibility (`TestNodeRecordReportsEffectivePoolMembership`); `SetLastSelectedNode` rejects nodes outside the pool (`TestSetLastSelectedNodeRequiresPoolMember`). |

### Remediation verification (exact output)

```text
$ go build ./internal/config ./internal/storage/... ./internal/subscription/...
exit 0

$ go test -count=1 -timeout 90s ./internal/config ./internal/storage/... ./internal/subscription/...
?   	github.com/Technik12345/kurcl/internal/storage	[no test files]
ok  	github.com/Technik12345/kurcl/internal/storage/sqlite	0.304s
ok  	github.com/Technik12345/kurcl/internal/subscription	0.397s
ok  	github.com/Technik12345/kurcl/internal/subscription/parser	0.036s
ok  	github.com/Technik12345/kurcl/internal/config	0.028s

$ go vet ./internal/config ./internal/storage/... ./internal/subscription/...
exit 0 (no output)

$ go test -race -count=1 -timeout 180s ./internal/config ./internal/storage/... ./internal/subscription/...
ok  	github.com/Technik12345/kurcl/internal/config	1.021s
?   	github.com/Technik12345/kurcl/internal/storage	[no test files]
ok  	github.com/Technik12345/kurcl/internal/storage/sqlite	1.860s
ok  	github.com/Technik12345/kurcl/internal/subscription	1.782s
ok  	github.com/Technik12345/kurcl/internal/subscription/parser	1.032s
```

Repository-wide `go build ./...` is still blocked by concurrent WIP
(`internal/app` undefined `debugDumpGoroutines`), not by Stage 3 packages.

### Residual after remediation

- Adapter-side P0-1/P0-3 (allowlist/render agreement) and P0-5 factory wiring are
  Stage 2/app-owned; the contract document and parser tests define the required
  behavior.
- `Node.Redacted` path/header retention (P1-10) is `internal/node`, Stage 1-owned.
- `url.ParseQuery` still decodes `+` as space in URI query values; providers must
  percent-encode `+` in credentials. Documented, not changed, because raw `+` is
  ambiguous in query syntax.

## Commit

Stage 3 commit contains only Stage 3-owned paths plus `go.mod`/`go.sum` and the
ledger/report update. Concurrent Stage 2/4/5 files are not included.
