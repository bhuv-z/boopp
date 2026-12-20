# Implementation notes

Implementation guidance for the notifier. This is not part of the spec:
`PROBLEM_STATEMENT.md` names no tools on purpose.

## Build vs. depend

Do not take a third-party notifier library as a dependency. Write a small
dispatcher that calls each OS's built-in notification command directly, using
only the language's standard library.

Why not an existing cross-platform notifier library:

- **They get WSL wrong.** Common libraries (e.g. desktop-notifier, notify-py)
  pick a backend from the OS name. Inside WSL that is "Linux", so they take the
  D-Bus / notify-send path and nothing visible appears on the Windows desktop.
  WSL is the primary case, so we would have to detect and patch it anyway.
- **Dependency weight for a tiny job.** They pull in per-platform native
  bindings (D-Bus, macOS Objective-C bridges, Windows runtime bindings). That is
  a lot of supply-chain surface for "send two strings to the OS".
- **We'd own the hard part regardless.** Wrapping a library plus a custom WSL
  path means carrying the dependency *and* the custom code.
- **What libraries do better** (click callbacks, action buttons, native app
  identity) is out of scope for v1.

## Language and packaging

- Go, standard library only. Go's stdlib covers subprocess with deadline and
  kill (`os/exec` + `context`), JSON output and cross-compilation.
- CLI-first. The binary is the integration surface for every language:
  arguments in, one JSON line on stdout, fixed exit codes. Language wrappers
  (Python first) run the binary and parse the JSON, so CLI and library behave
  the same.
- Python distribution: platform wheels that contain the binary plus a thin
  wrapper module, built by a small CI script.
- Releases from CI: per-platform binaries on GitHub Releases with artifact
  attestations; wheels to PyPI via trusted publishing.

## Approach

A thin dispatcher with zero runtime dependencies. For each platform, run the
OS's built-in notifier as a subprocess.

### 1. Detect the platform

Checks run in this order; the first match wins:

1. SSH (`SSH_CONNECTION` or `SSH_TTY` set) or CI (`CI` is `true` in any case, or `1`): return `unsupported` on every platform.
2. WSL: OS name is `linux` AND `/proc/sys/kernel/osrelease` contains "microsoft" (case-insensitive). Route to the Windows toast, even with `DISPLAY` unset. osrelease is authoritative. `WSL_DISTRO_NAME` is not consulted: it is lost under `sudo` and `env -i` and cannot override osrelease. A read error means not WSL.
3. OS name: `windows` and `darwin` (macOS) are chosen from the OS name.
4. Linux: no display (`DISPLAY` and `WAYLAND_DISPLAY` both unset) returns `unsupported`. The session bus `DBUS_SESSION_BUS_ADDRESS` must be local: `unix:path=`, `unix:abstract=`, or `/run/user/<uid>/bus`. Any other transport (for example `tcp:`) or no bus returns `unsupported`.
5. Any other OS name returns `unsupported`.

### 2. Per-platform send

- **macOS:** `osascript` with `display notification`. Title and message go in
  as argv (`on run argv`), never spliced into the AppleScript source. The
  fixed script goes on stdin with `-` as the script-name placeholder; title is
  item 1 and message is item 2 of argv. The sanitized app name is item 3 and
  appears as the notification subtitle; an empty app name produces no subtitle.
  The app name is never spliced into the AppleScript source. No dummy argument
  is used. Leading `-`
  or `=` handling is not documented by Apple, so the darwin-only test
  `notify/osascript_macos_test.go` checks it on the CI macOS runner.
  - Known limit: `osascript` exits 0 even when notifications are turned off
    for it, so missing permission cannot be detected this way. Decision: on
    macOS, `shown` means `osascript` accepted the request; the README documents
    the permission limit. The spec wording is amended to match.
- **Windows and WSL:** `powershell.exe` (Windows PowerShell 5.1, which ships
  with every Windows install; not `pwsh`), with `-NoProfile -NonInteractive`.
  - Legacy `ToastText02` template.
  - Send under PowerShell's own AppUserModelID so Windows doesn't silently drop
    the toast from an unknown app. Confirmed ID:
    `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`
  - Fixed script via `-Command <constant>`. Title and message via **stdin**,
    base64-encoded, decoded inside the script. This avoids Windows argv
    re-quoting, WSL interop argv conversion, PowerShell 5.1 stdin encoding
    issues and the need for `WSLENV`.
  - Set text through the XML DOM (`CreateTextNode` / `InnerText`), never by
    building an XML string.
  - From WSL, `powershell.exe` is reachable through interop; nothing is
    installed on the Windows side. If it is not on `PATH`
    (`appendWindowsPath=false`), fall back to
    `/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe`. If interop
    is disabled, return `unsupported`.
  - PowerShell startup was measured at roughly 0.2 seconds in the spike. The
    first launch was not a controlled cold start, so cold-start time remains
    unmeasured. A timeout kill after Windows already accepted the toast
    would wrongly report `failed`.
- **Linux desktop:** `notify-send`, with `--` before title and message.
  The body goes through `g_strcompress`, so a literal `\` is sent as `\\`.
  Also escape `<`, `>` and `&` in the body: the freedesktop spec lets servers
  render basic markup there. The summary (title) and app name are passed raw.
  Before `notify-send`, query the session bus with `dbus-send` or `gdbus`.
  If `org.freedesktop.Notifications` has no owner and is not activatable, return
  `unsupported` with `no notification service` without running `notify-send`.
  If neither query tool is available, or a query fails, run `notify-send`
  instead. A missing `notify-send` binary returns `unsupported`; a launched
  `notify-send` process that exits non-zero returns `failed` with its stderr.
  - No `gdbus`-based notification send. Fixed-argv `gdbus` and `dbus-send`
    queries without user text detect service absence only; they never deliver
    the notification.

### 3. Common rules for every path

- The script/command text is fixed. User text goes in only as data (argv or
  stdin). Never build a command string from user text; never use a shell.
- Strip control characters and truncate to a documented limit first.
- Hard timeout (~2 s) on the subprocess, then kill it.
- Catch everything; never raise into the caller. Return
  `shown` | `unsupported` | `failed` plus a short reason. `shown` means the OS
  accepted it, not that a person saw it.

## Trade-offs we accept

- We own the per-OS quirks (Windows unknown-app drops, macOS permission tied to
  the sending app, Do Not Disturb hiding things) and must test on every
  platform by hand.
- No click/reply support. Getting a click back from a Windows toast to a Linux
  process needs a registered handler or a long-running Windows process, which
  breaks "no install, no service". Deferred past v1.

## Test coverage available

Development machine: WSL 2 (Ubuntu 24.04) on Windows.

| Platform | Manual check | Automated tests |
|---|---|---|
| WSL 2 | Executed on this machine; screenshot available | Executed locally |
| Windows (native) | Executed on this machine; screenshot available | Executed locally |
| Linux desktop | Deferred; no native Linux desktop | Unit tests executed with faked platform signals; CI pending |
| macOS | Deferred; no Mac | Unit tests executed with faked platform signals; CI pending |
| No desktop | Executed with WSL detection faked | Executed locally |

### Executed vs configured

Executed checks cover WSL 2 and Windows on this machine, with screenshots.
The CI matrix for Ubuntu, macOS, and Windows is configured but not executed.
The macOS `osascript` argv test runs only on the CI macOS runner and remains
pending. Native Linux desktop checks are configured in CI but not executed.
Native Linux and macOS manual screenshots are deferred.

## Spike results

The S1b spike measured PowerShell toast and stdin transport from WSL. A
standard-library Python probe (`spikes/wsl_toast/probe.py`) launched
`powershell.exe -NoProfile -NonInteractive` with a fixed `ToastText02` script.
The script set text through the XML DOM. The probe sent payload as base64 lines
on stdin and printed an accepted marker only after `Show()` returned. An echo
variant checked byte-exact round trips. The probe emitted JSON lines.

Each run exited with code 0, empty stderr, and no timeout. Executable lookup
used `PATH`; the `/mnt/c` fallback resolved.

| Run | Payload | Launch mode | Launch to marker (ms) | Launch to exit (ms) |
|---|---|---|---:|---:|
| Toast, first | syntax | `-EncodedCommand` | 231 | 243 |
| Toast, subsequent | syntax | `-Command` | 220 | 233 |
| Toast, subsequent | unicode | `-EncodedCommand` | 214 | 226 |
| Toast, subsequent | unicode | `-Command` | 217 | 229 |
| Echo | syntax | `-EncodedCommand` | 184 | 200 |
| Echo | syntax | `-Command` | 183 | 199 |
| Echo | unicode | `-EncodedCommand` | 186 | 202 |
| Echo | unicode | `-Command` | 185 | 201 |
| Echo | `large_10k` | `-EncodedCommand` | 190 | 207 |
| Echo | `large_10k` | `-Command` | 185 | 203 |

All six echo runs set `echo_byte_exact` to `true`. Both `-Command <constant>`
and `-EncodedCommand` returned the accepted marker and round-tripped the
hostile set byte-exact. The set included quotes, `$()`, backticks, `;|&`,
literal `</text>`, embedded newlines, emoji, CJK, RTL text, and 10 KB input.
The runs showed no latency winner.

The `first` label means the first launch in the batch after idle, not a
controlled cold start. The roughly 0.2-second timings are likely warm
PowerShell timings. The spike measured no cold-start time.

The user confirmed that all four toasts appeared and Windows attributed them
to Windows PowerShell. No security warnings appeared. Multilingual text and
emoji rendered. Hostile strings appeared as readable symbols, with no mojibake,
truncation, or reordering.

`Show()` accepted the AUMID
`{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`,
and Windows attributed the toast to Windows PowerShell.

Decision D2: use fixed `-Command <constant>` transport. Keep the fixed script
as a literal command string and send payload as base64 lines on stdin. S1
proved exact transport and byte-exact acceptance for both modes. Prefer
`-Command` because it avoids the UTF-16LE base64 encoding step.

