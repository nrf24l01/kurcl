"""Secret and terminal-injection scanning for capture artifacts.

The UI is expected to redact secrets before it renders them.  This module is a
second line of defence: if a raw subscription URL, UUID, proxy URI, token,
private key or unsafe OSC sequence reaches an artifact, the capture fails
instead of publishing it.

Metadata is sanitized (secrets replaced with ``[REDACTED:<rule>]``); captured
terminal content is *not* rewritten, because a screenshot must show what the
terminal actually contained.  A violation there aborts the artifact write.
"""

from __future__ import annotations

import os
import re
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional, Pattern, Sequence, Tuple
from urllib.parse import parse_qsl, urlsplit

REDACTED = "[REDACTED:{rule}]"

# Safe public health-check endpoints and fixture-only hosts.  A screenshot may
# show these; anything else must be explicitly allowed by the caller.
DEFAULT_ALLOWED_HOSTS = {
    "localhost",
    "127.0.0.1",
    "::1",
    "www.gstatic.com",
    "cp.cloudflare.com",
    "example.com",
    "example.net",
    "example.org",
    # Canonical fixture subscription origin (FIXTURE-CONTRACT.md §8).
    "provider.example",
    "backup.example",
}
DEFAULT_ALLOWED_SUFFIXES = (
    ".example",
    ".example.com",
    ".example.net",
    ".example.org",
    ".test",
    ".invalid",
    ".localhost",
)

_SENSITIVE_QUERY_KEYS = re.compile(
    r"(?i)^(token|access_token|refresh_token|auth|authorization|key|api_key|"
    r"apikey|secret|password|passwd|uuid|sub|subscription|sig|signature)$"
)
_URL_RE = re.compile(r"https?://[^\s\x00-\x1f\x7f]+", re.IGNORECASE)
_UUID_RE = re.compile(
    r"\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-5][0-9a-fA-F]{3}-"
    r"[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}\b"
)
_PROXY_URI_RE = re.compile(
    r"\b(?:vless|vmess|ss|ssr|trojan|hysteria2?|hy2|tuic)://", re.IGNORECASE
)
_BEARER_RE = re.compile(r"\bBearer\s+[A-Za-z0-9._~+/=-]{16,}", re.IGNORECASE)
_JWT_RE = re.compile(
    r"\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b"
)
_PRIVATE_KEY_RE = re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----")
_LONG_BASE64_RE = re.compile(r"(?<![A-Za-z0-9+/])[A-Za-z0-9+/]{32,}={0,2}(?![A-Za-z0-9+/])")
# A slash-separated run of path-safe segments is a filesystem path, not a
# base64 secret. Paths share the base64 alphabet, so they must be excluded
# explicitly or every absolute path would be flagged.
_PATH_SHAPED_RE = re.compile(r"/?(?:[A-Za-z0-9._-]+/)*[A-Za-z0-9._-]+")
_ASSIGNMENT_RE = re.compile(
    r"(?i)\b[\"']?(password|passwd|token|secret|api[_-]?key|access[_-]?key|"
    r"private[_-]?key|uuid)[\"']?\s*[:=]\s*[\"']?([^\s,;}\"']+)"
)
_OSC52_RE = re.compile(r"\x1b\]52;")
_OSC8_RE = re.compile(r"\x1b\]8;[^;\x07\x1b]*;([^\x07\x1b]*)(?:\x07|\x1b\\)")


@dataclass(frozen=True)
class Violation:
    rule: str
    context: str
    preview: str

    def to_dict(self) -> Dict[str, str]:
        # Never publish even a prefix of the offending value.  Rule and
        # context are enough to fix the UI or fixture.
        return {
            "rule": self.rule,
            "context": self.context,
            "preview": "<redacted>",
        }


class SanitizationError(RuntimeError):
    def __init__(self, violations: Sequence[Violation]) -> None:
        self.violations = list(violations)
        super().__init__(
            "capture artifacts contain forbidden material: "
            + ", ".join(sorted({v.rule for v in self.violations}))
        )


def _preview(value: str, limit: int = 0) -> str:
    # Keep the full match internally so sanitization can replace it.  The
    # public manifest/error representation is truncated by to_dict().
    del limit
    return value.replace("\n", "\\n").replace("\r", "\\r")


def _host_allowed(host: str, allowed_hosts: Iterable[str], suffixes: Iterable[str]) -> bool:
    host = host.lower().strip(".")
    if host in {h.lower() for h in allowed_hosts}:
        return True
    return any(host.endswith(suffix.lower()) for suffix in suffixes)


_RESERVED_HOSTS = {"example.com", "example.net", "example.org", "example.edu"}


def _reserved_host(host: str) -> bool:
    """True for documentation/reserved hosts that are safe to partially reveal."""
    host = host.lower().strip(".")
    if host in _RESERVED_HOSTS:
        return True
    return any(
        host.endswith(suffix)
        for suffix in (".example", ".test", ".invalid", ".localhost")
    )


def _url_violation(url: str, allowed_hosts: Iterable[str], suffixes: Iterable[str]) -> Optional[str]:
    try:
        parsed = urlsplit(url)
    except ValueError:
        return "malformed_url"
    if parsed.username or parsed.password:
        return "url_userinfo"
    host = (parsed.hostname or "").lower()
    if not host:
        return "url_without_host"
    if not _host_allowed(host, allowed_hosts, suffixes):
        # A narrow layout may truncate a safe origin mid-string, e.g.
        # "https://provider" or "https://provider.exa" for
        # "https://provider.example/…".  Accept only a strict prefix of a
        # reserved/documentation host, and only when nothing after the host
        # could carry a token.  Real provider hosts are never truncated-safe.
        truncated = (
            not parsed.username
            and not parsed.password
            and not parsed.query
            and parsed.path in ("", "/")
            and len(host) >= 4
            and any(
                allowed.lower().startswith(host)
                and _reserved_host(allowed)
                for allowed in allowed_hosts
                if "." in allowed
            )
        )
        if not truncated:
            # Any real provider host is not safe to publish, regardless of path.
            return "non_allowlisted_url"
    # Allowlisted fixture/public hosts may show a harmless path such as
    # /sub or /generate_204, but never credentials or token query keys.
    for key, _value in parse_qsl(parsed.query, keep_blank_values=True):
        if _SENSITIVE_QUERY_KEYS.match(key):
            return "sensitive_query"
    return None


def scan_text(
    text: str,
    *,
    context: str = "text",
    allowed_hosts: Iterable[str] = DEFAULT_ALLOWED_HOSTS,
    allowed_suffixes: Iterable[str] = DEFAULT_ALLOWED_SUFFIXES,
    extra_patterns: Sequence[Pattern[str]] = (),
) -> List[Violation]:
    violations: List[Violation] = []
    if not text:
        return violations

    for match in _UUID_RE.finditer(text):
        violations.append(Violation("uuid", context, _preview(match.group(0))))
    for match in _PROXY_URI_RE.finditer(text):
        violations.append(Violation("proxy_uri", context, _preview(match.group(0))))
    for match in _BEARER_RE.finditer(text):
        violations.append(Violation("bearer_token", context, _preview(match.group(0))))
    for match in _JWT_RE.finditer(text):
        violations.append(Violation("jwt", context, _preview(match.group(0))))
    for match in _PRIVATE_KEY_RE.finditer(text):
        violations.append(Violation("private_key", context, _preview(match.group(0))))
    for match in _LONG_BASE64_RE.finditer(text):
        token = match.group(0)
        if re.fullmatch(r"[0-9a-fA-F]+", token):
            # A long hex string may be a stable node ID, not a secret.
            continue
        if "/" in token and _PATH_SHAPED_RE.fullmatch(token):
            # Filesystem path (config/data/socket paths are shown by design).
            continue
        violations.append(Violation("long_base64", context, _preview(token)))
    for match in _ASSIGNMENT_RE.finditer(text):
        value = match.group(2)
        if value.lower() in {"none", "null", "false", "true", "-", "—", "n/a"}:
            continue
        if value.startswith(("[REDACTED", "••", "<redacted", "***")):
            continue
        violations.append(
            Violation("secret_assignment", context, _preview(match.group(0)))
        )

    for match in _URL_RE.finditer(text):
        url = match.group(0).rstrip(".,;:)]}'\"")
        rule = _url_violation(url, allowed_hosts, allowed_suffixes)
        if rule:
            violations.append(Violation(rule, context, _preview(url)))

    for pattern in extra_patterns:
        for match in pattern.finditer(text):
            violations.append(
                Violation(
                    f"custom:{pattern.pattern[:32]}",
                    context,
                    _preview(match.group(0)),
                )
            )

    # Deduplicate while preserving order.
    seen = set()
    unique = []
    for violation in violations:
        key = (violation.rule, violation.context, violation.preview)
        if key in seen:
            continue
        seen.add(key)
        unique.append(violation)
    return unique


def scan_raw_ansi(
    data: bytes,
    *,
    context: str = "ansi",
    allowed_hosts: Iterable[str] = DEFAULT_ALLOWED_HOSTS,
    allowed_suffixes: Iterable[str] = DEFAULT_ALLOWED_SUFFIXES,
    extra_patterns: Sequence[Pattern[str]] = (),
) -> List[Violation]:
    text = data.decode("utf-8", errors="replace")
    violations = scan_text(
        text,
        context=context,
        allowed_hosts=allowed_hosts,
        allowed_suffixes=allowed_suffixes,
        extra_patterns=extra_patterns,
    )
    if _OSC52_RE.search(text):
        violations.append(Violation("osc52_clipboard", context, "OSC 52"))
    for match in _OSC8_RE.finditer(text):
        url = match.group(1).strip()
        if not url:
            continue
        rule = _url_violation(url, allowed_hosts, allowed_suffixes)
        if rule:
            violations.append(
                Violation(f"osc8_{rule}", context, _preview(url))
            )
    return violations


def sanitize_text(
    text: str,
    *,
    allowed_hosts: Iterable[str] = DEFAULT_ALLOWED_HOSTS,
    allowed_suffixes: Iterable[str] = DEFAULT_ALLOWED_SUFFIXES,
    extra_patterns: Sequence[Pattern[str]] = (),
    extra_redactions: Sequence[Tuple[str, Pattern[str]]] = (),
) -> Tuple[str, List[Violation]]:
    """Replace forbidden material with an explicit marker."""
    violations = scan_text(
        text,
        allowed_hosts=allowed_hosts,
        allowed_suffixes=allowed_suffixes,
        extra_patterns=extra_patterns,
    )
    result = text
    for violation in violations:
        result = result.replace(
            violation.preview, REDACTED.format(rule=violation.rule)
        )
    for name, pattern in extra_redactions:
        result = pattern.sub(REDACTED.format(rule=name), result)
    # Re-scan; if anything remains, fail closed rather than emit it.
    remaining = scan_text(
        result,
        allowed_hosts=allowed_hosts,
        allowed_suffixes=allowed_suffixes,
        extra_patterns=extra_patterns,
    )
    if remaining:
        for violation in remaining:
            result = result.replace(
                violation.preview, REDACTED.format(rule=violation.rule)
            )
    return result, violations


def sanitize_path(value: str, *, repo_root: Optional[Path] = None) -> str:
    """Replace user-specific path prefixes with stable tokens."""
    if not value:
        return value
    result = value
    home = str(Path.home())
    if home and home != "/":
        result = result.replace(home, "$HOME")
    if repo_root is not None:
        try:
            result = result.replace(str(Path(repo_root).resolve()), "$REPO")
        except OSError:
            pass
    tmp = os.environ.get("TMPDIR") or "/tmp"
    for prefix in {tmp, "/tmp/opencode", "/tmp"}:
        if prefix and prefix != "/":
            result = result.replace(prefix, "$TMP")
    return result


def sanitize_metadata_value(
    value: Any,
    *,
    repo_root: Optional[Path] = None,
    allowed_hosts: Iterable[str] = DEFAULT_ALLOWED_HOSTS,
    allowed_suffixes: Iterable[str] = DEFAULT_ALLOWED_SUFFIXES,
    extra_patterns: Sequence[Pattern[str]] = (),
) -> Any:
    """Recursively sanitize a JSON-compatible metadata value."""
    if isinstance(value, str):
        value = sanitize_path(value, repo_root=repo_root)
        clean, _ = sanitize_text(
            value,
            allowed_hosts=allowed_hosts,
            allowed_suffixes=allowed_suffixes,
            extra_patterns=extra_patterns,
        )
        return clean
    if isinstance(value, list):
        return [
            sanitize_metadata_value(
                item,
                repo_root=repo_root,
                allowed_hosts=allowed_hosts,
                allowed_suffixes=allowed_suffixes,
                extra_patterns=extra_patterns,
            )
            for item in value
        ]
    if isinstance(value, dict):
        clean: Dict[str, Any] = {}
        for key, item in value.items():
            key_text = str(key)
            if any(
                part in key_text.upper()
                for part in ("TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "PRIVATE")
            ):
                clean[key_text] = REDACTED.format(rule="sensitive_key")
                continue
            clean[key_text] = sanitize_metadata_value(
                item,
                repo_root=repo_root,
                allowed_hosts=allowed_hosts,
                allowed_suffixes=allowed_suffixes,
                extra_patterns=extra_patterns,
            )
        return clean
    return value


def compile_custom_patterns(values: Sequence[str]) -> List[Pattern[str]]:
    patterns = []
    for value in values:
        try:
            patterns.append(re.compile(value))
        except re.error as exc:
            raise ValueError(f"invalid --redact regex {value!r}: {exc}") from exc
    return patterns


def assert_artifacts_clean(
    *,
    raw_ansi: bytes,
    grid_text: str,
    manifest_text: str,
    allowed_hosts: Iterable[str] = DEFAULT_ALLOWED_HOSTS,
    allowed_suffixes: Iterable[str] = DEFAULT_ALLOWED_SUFFIXES,
    extra_patterns: Sequence[Pattern[str]] = (),
) -> None:
    violations: List[Violation] = []
    violations.extend(
        scan_raw_ansi(
            raw_ansi,
            context="ansi",
            allowed_hosts=allowed_hosts,
            allowed_suffixes=allowed_suffixes,
            extra_patterns=extra_patterns,
        )
    )
    violations.extend(
        scan_text(
            grid_text,
            context="cells",
            allowed_hosts=allowed_hosts,
            allowed_suffixes=allowed_suffixes,
            extra_patterns=extra_patterns,
        )
    )
    violations.extend(
        scan_text(
            manifest_text,
            context="manifest",
            allowed_hosts=allowed_hosts,
            allowed_suffixes=allowed_suffixes,
            extra_patterns=extra_patterns,
        )
    )
    if violations:
        raise SanitizationError(violations)
