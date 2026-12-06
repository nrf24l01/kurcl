from __future__ import annotations

import json
from pathlib import Path

import pytest

from tui_capture.manifest import record_argv, record_env, sanitize_metadata_value
from tui_capture.sanitize import (
    SanitizationError,
    assert_artifacts_clean,
    sanitize_path,
    sanitize_text,
    scan_raw_ansi,
    scan_text,
)


def rules(text: str) -> set[str]:
    return {violation.rule for violation in scan_text(text)}


def test_uuid_and_proxy_uri_are_forbidden() -> None:
    found = rules(
        "node 11111111-1111-4111-8111-111111111111 "
        "vless://11111111-1111-4111-8111-111111111111@example.com:443"
    )
    assert "uuid" in found
    assert "proxy_uri" in found


def test_non_allowlisted_subscription_url_is_forbidden() -> None:
    found = rules("https://real-provider.com/sub/AbCdEf0123456789")
    assert "non_allowlisted_url" in found
    # .example hosts are safe fixture data.
    assert not rules("https://provider.example/sub")


def test_sensitive_query_and_userinfo_are_forbidden() -> None:
    assert "url_userinfo" in rules("https://user:pass@example.com/sub")
    assert "sensitive_query" in rules("https://example.com/sub?token=abc")


def test_truncated_safe_origin_is_allowed() -> None:
    # A narrow panel may render only the start of a safe .example origin.
    assert not rules("https://provider")
    assert not rules("https://provider.exa")
    assert not rules("https://provider.example/sub")
    # Truncation tolerance must not open the door to real hosts or tokens.
    assert "non_allowlisted_url" in rules("https://realprovider")
    assert "non_allowlisted_url" in rules("https://provider.io")
    assert "sensitive_query" in rules("https://provider.example/?token=x")


def test_bearer_jwt_private_key_and_base64_are_forbidden() -> None:
    assert "bearer_token" in rules("Authorization: Bearer abcdefghijklmnopqrstuvwxyz")
    assert "jwt" in rules("eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signature12345")
    assert "private_key" in rules("-----BEGIN OPENSSH PRIVATE KEY-----")
    assert "long_base64" in rules("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo=")


def test_long_hex_is_not_treated_as_a_secret() -> None:
    assert "long_base64" not in rules("0123456789abcdef" * 4)


def test_long_filesystem_paths_are_not_base64_secrets() -> None:
    path = "/tmp/opencode/final/daemon/xdg/config/kurcl/config.yaml"
    assert "long_base64" not in rules(path)
    assert "long_base64" not in rules(f"config path {path} (0600)")
    # A real base64 secret is still caught.
    assert "long_base64" in rules("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo=")
    assert "long_base64" in rules("QUJDREVGR0hJSktMTU5PUFFSU1RVVldY")


def test_sanitize_text_replaces_and_does_not_leak() -> None:
    secret = "11111111-1111-4111-8111-111111111111"
    clean, violations = sanitize_text(f"node {secret} failed")
    assert secret not in clean
    assert "[REDACTED:uuid]" in clean
    assert violations
    assert all(secret not in json.dumps(v.to_dict()) for v in violations)


def test_osc52_and_unsafe_osc8_are_forbidden() -> None:
    assert "osc52_clipboard" in {
        v.rule for v in scan_raw_ansi(b"\x1b]52;c;SGVsbG8=\x07")
    }
    assert "osc8_non_allowlisted_url" in {
        v.rule for v in scan_raw_ansi(b"\x1b]8;;https://real-provider.com/sub\x1b\\x\x1b]8;;\x1b\\")
    }
    assert not scan_raw_ansi(b"\x1b]8;;https://provider.example/sub\x1b\\x\x1b]8;;\x1b\\")


def test_sanitize_path_and_metadata() -> None:
    home = str(Path.home())
    assert sanitize_path(f"{home}/x") == "$HOME/x"
    value = {
        "command": ["tui", "--url", "https://real-provider.com/sub/abcdef"],
        "env": {"KURCL_FIXTURE_TOKEN": "secret", "TERM": "xterm"},
        "path": f"{home}/notes",
    }
    clean = sanitize_metadata_value(value)
    text = json.dumps(clean)
    assert "real-provider.com" not in text
    assert "secret" not in text
    assert clean["env"]["TERM"] == "xterm"
    assert clean["path"].startswith("$HOME")


def test_record_env_drops_sensitive_keys() -> None:
    recorded = record_env(
        {
            "TERM": "xterm-256color",
            "KURCL_THEME": "dark",
            "KURCL_FIXTURE_TOKEN": "nope",
            "HOME": "/home/alice",
            "PATH": "/usr/bin",
        }
    )
    assert recorded == {"TERM": "xterm-256color", "KURCL_THEME": "dark"}


def test_record_argv_redacts_secret_arguments() -> None:
    argv = record_argv(
        ["kurctctl", "sub", "add", "https://real-provider.com/sub/abcdef"]
    )
    text = json.dumps(argv)
    assert "real-provider.com" not in text
    assert "[REDACTED:non_allowlisted_url]" in text


def test_assert_artifacts_clean_raises() -> None:
    with pytest.raises(SanitizationError):
        assert_artifacts_clean(
            raw_ansi=b"safe",
            grid_text="safe",
            manifest_text='{"token": "abc"}',
        )
