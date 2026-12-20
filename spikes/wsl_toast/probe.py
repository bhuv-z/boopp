"""Measure Windows PowerShell toast transport from WSL; emit JSON Lines."""

import argparse
import asyncio
import base64
import json
import shutil
import time


FALLBACK = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
MODES = ("-EncodedCommand", "-Command")
RUN_TIMEOUT_SECONDS = 15
STDERR_LIMIT = 2048

READ_PAYLOAD = """$ErrorActionPreference = 'Stop'
[byte[]]$title = [Convert]::FromBase64String([Console]::In.ReadLine())
[byte[]]$message = [Convert]::FromBase64String([Console]::In.ReadLine())
"""

SCRIPTS = {
    "toast": READ_PAYLOAD + r"""$null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType=WindowsRuntime]
$null = [Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType=WindowsRuntime]
$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent('ToastText02')
$nodes = $xml.GetElementsByTagName('text')
$null = $nodes.Item(0).AppendChild($xml.CreateTextNode([Text.Encoding]::UTF8.GetString($title)))
$null = $nodes.Item(1).AppendChild($xml.CreateTextNode([Text.Encoding]::UTF8.GetString($message)))
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
$aumid = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($aumid).Show($toast)
[Console]::Out.WriteLine('BOOPP_TOAST_ACCEPTED')
[Console]::Out.Flush()
""",
    "echo": READ_PAYLOAD + """[Console]::Out.WriteLine('BOOPP_ECHO_DECODED')
[Console]::Out.WriteLine($title.Length.ToString([Globalization.CultureInfo]::InvariantCulture))
[Console]::Out.Flush()
$stream = [Console]::OpenStandardOutput()
$stream.Write($title, 0, $title.Length)
$stream.Write($message, 0, $message.Length)
$stream.Flush()
""",
}

MARKERS = {"toast": b"BOOPP_TOAST_ACCEPTED", "echo": b"BOOPP_ECHO_DECODED"}
# (case name, title, message); only the first two cases also show toasts.
PAYLOADS = (
    ("syntax", '" \' $() `', ';|& literal </text>\nsecond line\n'),
    ("unicode", "🍵 漢字", "Emoji 🙂\n中文\nالعربية עברית"),
    ("large_10k", "Long body", "0123456789abcdef" * 640),
)


def elapsed_ms(start):
    return round((time.monotonic() - start) * 1000, 3)


async def read_stdout(stream, marker, start):
    line = await stream.readline()
    marker_ms = elapsed_ms(start) if line.rstrip(b"\r\n") == marker else None
    return marker_ms, await stream.read()


async def read_stderr(stream):
    kept = bytearray()
    truncated = False
    while chunk := await stream.read(4096):
        remaining = STDERR_LIMIT - len(kept)
        kept.extend(chunk[:remaining])
        truncated |= len(chunk) > remaining
    return kept.decode("utf-8", errors="replace"), truncated


async def wait_for_exit(process, start):
    await process.wait()
    return elapsed_ms(start)


def unpack_echo(output):
    # The title byte length frames the two raw UTF-8 strings without changing
    # any bytes, including trailing newlines.
    header, separator, body = output.partition(b"\n")
    header = header.removesuffix(b"\r")
    if not separator or not header.isdigit() or len(header) > 10:
        return None
    size = int(header)
    if size > len(body):
        return None
    return body[:size], body[size:]


async def measure(executable, lookup, fallback_resolves, phase, mode, variant, payload):
    name, title, message = payload
    expected = title.encode("utf-8"), message.encode("utf-8")
    stdin = b"\n".join(base64.b64encode(field) for field in expected) + b"\n"
    script = SCRIPTS[variant]
    argument = script
    if mode == "-EncodedCommand":
        argument = base64.b64encode(script.encode("utf-16le")).decode("ascii")
    record = {
        "payload": name,
        "phase": phase,
        "mode": mode,
        "variant": variant,
        "lookup": lookup,
        "fallback_resolves": fallback_resolves,
        "launch_to_marker_ms": None,
        "launch_to_exit_ms": None,
        "exit_code": None,
        "stderr": "",
        "stderr_truncated": False,
        "timed_out": False,
    }
    if variant == "echo":
        record.update(echo=None, echo_byte_exact=False)

    if executable is None:
        record["stderr"] = "powershell.exe not found on PATH or at the /mnt/c fallback"
        return record

    argv = [executable, "-NoProfile", "-NonInteractive", mode, argument]
    start = time.monotonic()
    try:
        process = await asyncio.create_subprocess_exec(
            *argv, stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
        )
    except OSError as exc:
        record["stderr"] = str(exc)[:STDERR_LIMIT]
        record["stderr_truncated"] = len(str(exc)) > STDERR_LIMIT
        return record

    process.stdin.write(stdin)
    process.stdin.close()
    finished = asyncio.gather(
        read_stdout(process.stdout, MARKERS[variant], start),
        read_stderr(process.stderr),
        wait_for_exit(process, start),
    )
    try:
        await asyncio.wait_for(asyncio.shield(finished), RUN_TIMEOUT_SECONDS)
    except asyncio.TimeoutError:
        record["timed_out"] = True
        try:
            process.kill()
        except ProcessLookupError:
            pass
    (marker_ms, output), (stderr, truncated), exit_ms = await finished
    record.update(
        launch_to_marker_ms=marker_ms, launch_to_exit_ms=exit_ms,
        exit_code=process.returncode, stderr=stderr, stderr_truncated=truncated,
    )
    if variant == "echo" and marker_ms is not None:
        fields = unpack_echo(output)
        if fields is not None:
            record["echo"] = {
                key: value.decode("utf-8", errors="replace")
                for key, value in zip(("title", "message"), fields)
            }
            record["echo_byte_exact"] = fields == expected
    return record


async def run(smoke):
    fallback = shutil.which(FALLBACK)
    on_path = shutil.which("powershell.exe")
    executable = on_path or fallback
    lookup = "PATH" if on_path else "/mnt/c" if fallback else None
    # Start the full batch with a toast so the first observation measures Show().
    cases = [] if smoke else [("toast", p) for p in PAYLOADS[:2]]
    cases += [("echo", p) for p in (PAYLOADS[:2] if smoke else PAYLOADS)]
    first = True
    launched = False
    for variant, payload in cases:
        for mode in MODES:
            record = await measure(
                executable, lookup, fallback is not None,
                "first" if first else "subsequent", mode, variant, payload,
            )
            print(json.dumps(record), flush=True)
            if record["exit_code"] is not None:
                first = False
                launched = True
    # Child failures are measurements too; only no launched child fails the CLI.
    return 0 if launched else 1


def main():
    parser = argparse.ArgumentParser(
        description=__doc__,
        epilog="Default: four toast attempts and six echoes. Start after idle. "
        "'first' means the first launch in this batch, not a controlled cold start. "
        "A toast marker confirms Show() returned, not that the toast was visible.",
    )
    parser.add_argument(
        "--smoke", action="store_true",
        help="run two short echo cases in both modes; no toasts",
    )
    args = parser.parse_args()
    return asyncio.run(run(args.smoke))


if __name__ == "__main__":
    raise SystemExit(main())
