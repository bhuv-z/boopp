# boopp

[![CI](https://github.com/bhuv-z/boopp/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/bhuv-z/boopp/actions/workflows/ci.yml)
[![PyPI](https://img.shields.io/pypi/v/boopp)](https://pypi.org/project/boopp/)
[![GitHub release](https://img.shields.io/github/v/release/bhuv-z/boopp)](https://github.com/bhuv-z/boopp/releases/latest)
[![Python](https://img.shields.io/badge/python-%E2%89%A53.12-blue)](https://pypi.org/project/boopp/)
[![Go](https://img.shields.io/github/go-mod/go-version/bhuv-z/boopp)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![CodeQL](https://github.com/bhuv-z/boopp/actions/workflows/github-code-scanning/codeql/badge.svg)](https://github.com/bhuv-z/boopp/security/code-scanning)

[![macOS 13+](https://img.shields.io/badge/macOS-13%2B-000000?logo=apple&logoColor=white)](#requirements)
[![Windows 10 | 11](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D6?logo=windows&logoColor=white)](#requirements)
[![Linux](https://img.shields.io/badge/Linux-notify--send-FCC624?logo=linux&logoColor=black)](#requirements)
[![WSL 2](https://img.shields.io/badge/WSL%202-supported-4D4D4D?logo=ubuntu&logoColor=white)](#requirements)

boopp sends desktop notifications from command-line tools and Python automation, including WSL 2 users working on Windows.

## Install

### Build and run locally

From the repository root, build the CLI from the source tree:

```sh
go build -o boopp ./cmd/boopp
./boopp --title "Build complete" --message "Your report is ready"
```

The command prints one JSON line. Exit code `0` means the operating system accepted the notification.

The Python wrapper source does not include its platform binary. From the repository root, the following command runs, but returns `failed` with reason `bundled boopp binary not found`:

```sh
uv run --project python --python 3.13 python -c "import boopp; print(boopp.notify('t','m'))"
```

The wheel build script, `scripts/build_wheels.py`, bundles the binary in each wheel.

### From PyPI or a release

```sh
pip install boopp
```

pip picks the wheel for your platform; each wheel bundles the matching binary. Standalone binaries for each platform are on the [releases page](https://github.com/bhuv-z/boopp/releases/latest).

Verify a downloaded release binary with:

```sh
gh attestation verify ./boopp-bin-0.1.0-linux-amd64 -R bhuv-z/boopp
```

## Requirements

- Python `>=3.12` for the wrapper.
- Linux desktop: install `notify-send`, for example `sudo apt install libnotify-bin` on Debian or Ubuntu.
- Attestation verification: install `gh`. Public repositories do not require `gh auth login`.
- Windows: no extra software. boopp uses built-in `powershell.exe`.
- macOS 13 or later: boopp uses built-in `osascript`.

## Send a notification

The CLI accepts a title, a message, and an optional app name:

```sh
boopp --title "Build complete" --message "Your report is ready" --app-name "Build bot"
```

For example, this prints a JSON status line such as `{"status":"shown"}` and exits with code `0` when the operating system accepts the request.

It prints one JSON line. Exit code `0` means `shown`, `2` means `unsupported`, `1` means `failed`, and `64` means a usage error. `shown` means the operating system accepted the request, not that someone saw it.

Use the same notifier from Python:

```python
from boopp import notify

result = notify("Build complete", "Your report is ready", app_name="Build bot")
print(result.status, result.reason)
```

`notify` returns a `Result` with `status` and `reason`. The status is `shown`, `unsupported`, or `failed`.

The CLI requires both `--title` and `--message`. It returns a usage error if either flag is missing or an extra positional argument appears. An empty title is a notification failure, not a usage error.

## Detection and input

boopp returns `unsupported` in SSH sessions and CI. It detects WSL before native Linux and sends WSL notifications through the Windows toast backend. Native Linux needs an X11 or Wayland display and a local session bus. Unknown operating systems and Linux sessions without those requirements return `unsupported`.

boopp treats title, message, and app name as plain text. It limits them to 100, 500, and 50 runes. If text exceeds a limit, boopp cuts it at a rune boundary and adds an ellipsis within that limit. It replaces carriage returns, line feeds, and tabs with spaces. It removes other control characters and bidirectional control characters.

The CLI accepts text as flag values. The Python wrapper accepts strings and runs the bundled binary without a shell. Both interfaces return the same three status values.

The Go binary uses `powershell.exe` on Windows and WSL, `osascript` on macOS, and `notify-send` on Linux. The Python package bundles the matching binary in each wheel. No Windows-side install is needed for WSL.

## Known limits

- Do Not Disturb and Focus can hide a notification after the operating system accepts it.
- macOS permission belongs to the sending app. `shown` means `osascript` accepted the request, not that macOS displayed it.
- Linux shows the app name through `notify-send --app-name`. macOS shows it as a subtitle, but the notification remains attributed to Script Editor. Windows and WSL ignore the app name and show the toast under PowerShell.
- macOS requires version 13 or later.
- Linux needs `notify-send`. If the executable is missing, boopp reports `unsupported`.
- Windows and WSL use `powershell.exe`; WSL can use `/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe` when PATH lookup fails.

## Verification status

CI is configured to test automated behaviour, including exit codes, JSON output, detection, and sanitisation. Those tests do not prove that a desktop visibly delivered a notification.

Manual visible-toast checks for WSL 2 and Windows have screenshots. Native Linux and macOS desktops have not been manually checked; those screenshots wait until hardware is available. The macOS `osascript` argv test is configured to run on the CI macOS runner. It has not been run elsewhere.

## Further details

Read the [problem statement](docs/PROBLEM_STATEMENT.md) for acceptance checks and scope. See [implementation notes](docs/IMPLEMENTATION_NOTES.md) for backend details and trade-offs.

## License

[MIT](LICENSE)
