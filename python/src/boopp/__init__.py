"""Thin wrapper around the bundled boopp notifier binary."""

from __future__ import annotations

import json
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

__all__ = ["Result", "notify"]

_TITLE_LIMIT = 100
_MESSAGE_LIMIT = 500
_APP_NAME_LIMIT = 50
_ELLIPSIS = "…"
_TIMEOUT_SECONDS = 3.0
_MAX_OUTPUT_BYTES = 4096
_STATUSES = frozenset({"shown", "unsupported", "failed"})


@dataclass(frozen=True)
class Result:
    status: str
    reason: str = ""


_WHITESPACE_CONTROLS = {ord("\r"): " ", ord("\n"): " ", ord("\t"): " "}
# Unicode Cc: U+0000-U+001F and U+007F-U+009F; plus bidi U+202A-U+202E and
# U+2066-U+2069. Mirrors notify/sanitize.go.
_REMOVED = {
    cp: None
    for cp in (
        *range(0x00, 0x20),
        *range(0x7F, 0xA0),
        *range(0x202A, 0x202F),
        *range(0x2066, 0x206A),
    )
}
_STRIP_TABLE = {**_REMOVED, **_WHITESPACE_CONTROLS}


def _sanitize(text: str, limit: int) -> str:
    """Same contract as Go Sanitize: map CR/LF/tab to a space, drop Cc and
    bidi controls, then cut to limit runes with the ellipsis inside the limit."""
    clean = text.translate(_STRIP_TABLE)
    if len(clean) <= limit:
        return clean
    return clean[: limit - 1] + _ELLIPSIS


def _locate_binary() -> Path | None:
    """Return the bundled executable next to this package, or None."""
    name = "boopp.exe" if sys.platform == "win32" else "boopp"
    path = Path(__file__).resolve().parent / name
    return path if path.is_file() else None


def _parse(stdout: bytes) -> Result:
    if not stdout.strip():
        return Result("failed", "empty output")
    if len(stdout) > _MAX_OUTPUT_BYTES:
        return Result("failed", "oversized output")
    try:
        data = json.loads(stdout.decode("utf-8"))
    except (UnicodeDecodeError, ValueError):
        return Result("failed", "malformed output")
    if not isinstance(data, dict):
        return Result("failed", "malformed output")
    status = data.get("status")
    if not isinstance(status, str) or status not in _STATUSES:
        return Result("failed", "missing or unknown status")
    reason = data.get("reason", "")
    if not isinstance(reason, str):
        return Result("failed", "malformed output")
    return Result(status, reason)


def notify(title: str, message: str, app_name: str | None = None) -> Result:
    """Show a desktop notification. Never raises."""
    try:
        binary = _locate_binary()
        if binary is None:
            return Result("failed", "bundled boopp binary not found")
        argv = [
            str(binary),
            "--title",
            _sanitize(title, _TITLE_LIMIT),
            "--message",
            _sanitize(message, _MESSAGE_LIMIT),
        ]
        if app_name is not None:
            argv += ["--app-name", _sanitize(app_name, _APP_NAME_LIMIT)]
        try:
            proc = subprocess.run(
                argv,
                stdin=subprocess.DEVNULL,
                capture_output=True,
                timeout=_TIMEOUT_SECONDS,
                check=False,
            )
        except subprocess.TimeoutExpired:
            return Result("failed", "timeout")
        return _parse(proc.stdout)
    except Exception as exc:  # noqa: BLE001 - contract: never raise
        return Result("failed", f"{type(exc).__name__}: {exc}"[:200])
