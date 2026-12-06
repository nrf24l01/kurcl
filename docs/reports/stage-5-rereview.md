# Stage 5 scoped re-review — node redaction centralization

Status: **RESOLVED in `b873e25`.** Final disposition:
`docs/reports/stage-5-final-review.md`. This document records the original
finding and the acceptance criteria the fix satisfies. No implementation file
was edited by this reviewer.

Scope: only the node-redaction boundary between `internal/node` and the default
RPC serializer (`internal/rpc/convert.go`). Socket-ownership and header-regex
fixes are tracked separately in `docs/reports/stage-5-review.md` (P1-1/P1-2/P1-3).

## What landed in `cf2a19f`

`internal/node` now owns one redaction policy, documented in
`docs/reports/node-redaction.md`:

- `Node.Redacted()` (`internal/node/model.go:253`) → `redactNode`
  (`internal/node/redact.go:115-125`): clears `Credential`, omits opaque
  `Extensions` entirely, fully replaces sensitive header values, redacts
  credential-bearing transport paths, and redacts sensitive protocol options.
- Exported `node.RedactTransportPath(path) (string, bool)`
  (`internal/node/redact.go:19-43`): redacts on `?`, `#`, secret keywords
  (including `session=`), or a 24+ character token-like path segment.
- `node.sensitiveKey` (`redact.go:48-61`) and `node.sensitiveValue`
  (`redact.go:65-80`) cover `privatekey`, `session`, `bearer`, `auth`, and
  scheme-prefixed values (`Bearer …`, `Basic …`, `token=…`).

The contract explicitly says other layers should adopt `RedactTransportPath`
(`docs/reports/node-redaction.md:42-43`) and that the RPC layer still owned its
own shaping at that commit (`:78-79`).

## Finding — the default RPC serializer bypasses the centralized policy

`internal/rpc/convert.go` still defines and uses private copies instead of
`node.Redacted()` / `node.RedactTransportPath()`:

- `nodeDetailToProto` passes the **raw** `value.Node` into `connectionToProto`
  (`convert.go:334-343`); `Redacted()` is never called anywhere under
  `internal/rpc`.
- Local `redactTransportPath` (`convert.go:378-402`) is a divergent copy of
  `node.RedactTransportPath`. It omits the `?`/`#` rule and the `session=`
  marker. Therefore `/sub?id=opaque`, `/x#frag` and `/p/session=abc` are
  redacted by `node.Redacted()` but **returned verbatim** by the RPC detail
  response.
- Local `sensitiveKey` (`convert.go:691-703`) is missing `privatekey`,
  `session`, `bearer` and `auth`, which the node helper has
  (`redact.go:50-55`).
- `safeHeaders` (`convert.go:655-667`) and `safeProtocolOptions`
  (`convert.go:669-689`) only check the key/name; they do not apply
  `node.sensitiveValue`. A custom header such as `X-Custom: Bearer <token>` or
  `X-Session: <id>` is not caught by the local key list, and `sanitizeMessage`
  does not catch it either: the new `authHeaderPattern`
  (`errors.go`, working tree) matches header **names**
  `authorization`/`proxy-authorization`/`cookie`/`set-cookie`, not arbitrary
  header values. The whole value survives. `node.Redacted()` would replace it
  because `sensitiveValue` recognises the `bearer ` prefix.

Net: `GetNode` (the only RPC surface that carries `NodeConnection`) is weaker
than the documented node policy for paths, custom auth-bearing headers and
`session`/`auth` options. This is the same class of defect as review P1-3 but on
the structured-detail path rather than the free-form message path; the
`errors.go` regex fix does not close it.

Opaque `Extensions` do not leak through RPC because `NodeConnection` has no
extension field, so that part is safe by omission — but it is safe by accident,
not because the serializer consulted `Redacted()`.

## Acceptance criteria for the RPC worker fix

1. `nodeDetailToProto` (or `connectionToProto`) must serialize
   `value.Node.Redacted()`; the redacted copy is display-only and is never fed
   back into selection, which matches its documented contract
   (`node-redaction.md:45-52`).
2. Delete the local `tokenLikePathSegment` / `redactTransportPath`
   (`convert.go:378-402`), and reduce `safeHeaders` / `safeProtocolOptions` /
   `sensitiveKey` (`convert.go:655-703`) to pure DTO mapping of the already
   redacted node. `sanitizeMessage` may stay as defense-in-depth on values, but
   it must not be the primary secret policy.
3. Add RPC-level regression tests in `internal/rpc/service_test.go` that seed:
   - a path with a query (`/sub?id=opaque`) and a `session=` path,
   - a custom header `X-Custom: Bearer <token>`,
   - a `session`-named protocol option,
   and assert `protojson.Marshal(GetNode)` contains none of the seeded values and
   shows `<redacted-path>` / `<redacted>` exactly as `node.Redacted()` does.
4. Ideally assert equivalence: for a representative node, the RPC detail's
   path/header/option values equal the values from `node.Redacted()`.

## Status

- Centralized helpers: **present and tested** (`internal/node/redact_test.go`).
- Default RPC serializer adoption: **done in `b873e25`** —
  `nodeDetailToProto` serializes `node.Node.Redacted()`, the private helpers are
  deleted, and `TestNodeDetailRedactionParityWithNodeRedacted` proves parity and
  non-leakage.
- `errors.go` header-regex fix: **done in `b873e25`** (P1-3).
- Final review: `docs/reports/stage-5-final-review.md` (accepted, with minor
  residuals R-1..R-5).
