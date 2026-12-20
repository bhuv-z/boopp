# Service absence on Linux: `unsupported` vs `failed`

Scope: finding F4. On Linux with a live session bus but no notification daemon, `notify-send` exits 1, which currently maps to `failed`. The spec requires `unsupported` there. This note gives the bus queries that tell "no service" apart from a real failure, within a ~2 s shared deadline.

Status of evidence: static research only. The sandbox shell was denied, so no command below was run locally. Every output format and exit code marked **UNVERIFIED** must be checked on a real bus before code relies on it.

## 1. Bus-level ownership query

`org.freedesktop.DBus.NameHasOwner(in STRING name) → BOOLEAN` is a standard method on `org.freedesktop.DBus` at `/org/freedesktop/DBus`. It returns true when a connection owns the name. [1]

Fixed argv, dbus-send:

```
dbus-send --bus=<VALIDATED_ADDR> --dest=org.freedesktop.DBus --print-reply --reply-timeout=1000 /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.freedesktop.Notifications
```

Fixed argv, gdbus:

```
gdbus call --address <VALIDATED_ADDR> --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus --method org.freedesktop.DBus.NameHasOwner org.freedesktop.Notifications
```

- `dbus-send --print-reply` blocks for the reply; `--reply-timeout=MSEC` bounds it. [2]
- `dbus-send` exits non-zero on any error, including a timeout or an error reply. [2]
- `gdbus call` takes `--address address` as an explicit bus address. [3]
- Output for "owned" vs "not owned" is **UNVERIFIED**. Expected, from the BOOLEAN type: dbus-send prints a `boolean true` / `boolean false` line; gdbus prints `(true,)` / `(false,)`. The gdbus tuple form is shown in its man page for a `(uint32 12,)` reply. [3]
- Exit code for "not owned" is **0** in both tools. `NameHasOwner` returns `false` as a normal reply, not an error. **UNVERIFIED**, derived from the protocol, not from a tested run. So the answer must be parsed from stdout, not read from the exit code.

## 2. Activatability

`NameHasOwner` alone is not enough. A name with no owner but a `.service` file can be auto-started by the bus. In that case a `notify-send` call activates the daemon and succeeds. [4]

`org.freedesktop.DBus.ListActivatableNames() → ARRAY of STRING` returns every name that can be activated. [4]

Fixed argv, gdbus:

```
gdbus call --address <VALIDATED_ADDR> --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus --method org.freedesktop.DBus.ListActivatableNames
```

Fixed argv, dbus-send:

```
dbus-send --bus=<VALIDATED_ADDR> --dest=org.freedesktop.DBus --print-reply --reply-timeout=1000 /org/freedesktop/DBus org.freedesktop.DBus.ListActivatableNames
```

Parsing:
- Output is a list of bus names. Match the fixed string `org.freedesktop.Notifications` as a whole token. Do not match a substring: `org.freedesktop.Notifications.Foo` must not count. **UNVERIFIED** exact print format (gdbus: `(['a', 'b'],)`; dbus-send: `array [ string "a" ... ]`).
- No user text enters the command. The name is a constant.
- `dbus-send` and `gdbus` each print the full array. Filter in Go by splitting on the printed quotes, or check the exact quoted token `'org.freedesktop.Notifications'` / `"org.freedesktop.Notifications"`. **UNVERIFIED**.

## 3. Which tool

- `gdbus` (GLib): ships in `libglib2.0-bin` on Debian/Ubuntu. The Ubuntu man page for `gdbus` names that package. [3][5]
- `dbus-send`: ships in `dbus-bin` on Debian/Ubuntu. The Ubuntu man page for `dbus-send` names that package. [2][6]
- Fedora and Alpine package names: **not verified**. Fedora is expected to ship `dbus-send` in `dbus` tools and `gdbus` in `glib2`. Alpine is expected to ship `dbus` and `glib`. Confirm before relying on either.

Recommendation: use `dbus-send`.
- It is part of the reference D-Bus implementation, so it is present wherever a session bus runs. [2]
- Its only job is the fixed argv above. No GLib dependency.
- Its `--bus=ADDRESS` flag takes the validated address directly. [2]
- Its exit code is non-zero on errors, which gives a second signal besides stdout. [2]

Fallback: `gdbus`, same logic, when `dbus-send` is absent. Probe with `exec.LookPath` and choose one tool; do not mix.

## 4. Ordering within ~2 s

Query the bus before `notify-send`. Reasons:
- Each query is one local round trip, far below the budget. The two queries together need a reply-timeout budget of roughly 1000 ms each, so cap total at ~2 s. **UNVERIFIED** latency numbers.
- Querying after exit 1 means a second round trip after a failure, and the failed run has already spent time.
- A pre-check returning `unsupported` avoids sending a notification at all.

Race and risk:
- Owner can disappear between the check and `notify-send`. Then `notify-send` fails and maps to `failed`. Acceptable.
- Owner can appear between the check and `notify-send`. `notify-send` succeeds. Acceptable.
- Activatable-and-will-succeed: the bus would start the service on `notify-send`. So a pre-emptive `unsupported` is wrong when the name is activatable. The rule below checks `ListActivatableNames`, so this case is not returned as `unsupported`.
- If the activatable service fails to start, `notify-send` exits 1 → `failed`. Correct, because a service exists but is broken.

## 5. Transport caveat

Both queries and `notify-send` must use the same validated bus address. Do not rely on `--session` auto-discovery, which reads `DBUS_SESSION_BUS_ADDRESS` and may differ from the validated value.

- `dbus-send`: `--bus=ADDRESS`. Note `--bus` implies a message bus connection and calls Hello; `--peer` does not. Use `--bus`. [2]
- `gdbus`: `--address address`. [3]
- `notify-send`: no documented address flag. It uses the libnotify/GDBus session connection. To force the same bus, set `DBUS_SESSION_BUS_ADDRESS=<VALIDATED_ADDR>` in the child environment. **UNVERIFIED** against libnotify source; check with the project's own test.

## 6. Recommended rule

Inputs: `<VALIDATED_ADDR>` (the address the notifier already validated), the fixed constant `org.freedesktop.Notifications`.

Step A, owner check (dbus-send):
```
dbus-send --bus=<VALIDATED_ADDR> --dest=org.freedesktop.DBus --print-reply --reply-timeout=1000 /org/freedesktop/DBus org.freedesktop.DBus.NameHasOwner string:org.freedesktop.Notifications
```
If exit non-zero (bus unreachable, timeout, error reply): do not guess. Run Step C anyway; its exit 1 maps to `failed`. Reason: a broken query must not produce `unsupported`.
If exit 0 and stdout contains `boolean true` (UNVERIFIED format): owner present → go to Step C.

Step B, activatability (dbus-send), only when Step A reports no owner:
```
dbus-send --bus=<VALIDATED_ADDR> --dest=org.freedesktop.DBus --print-reply --reply-timeout=1000 /org/freedesktop/DBus org.freedesktop.DBus.ListActivatableNames
```
If exit 0 and stdout contains the quoted token `"org.freedesktop.Notifications"` (UNVERIFIED): activatable → go to Step C.
Otherwise → **return `unsupported`, do not run `notify-send`.**

Step C, send:
```
notify-send --app-name=boopp --urgency=normal <title> <body>
```
Run with `DBUS_SESSION_BUS_ADDRESS=<VALIDATED_ADDR>` in the environment. Exit 0 → success. Exit 1 → `failed`.

Mapping:
| Case | Result |
|---|---|
| owner present | run notify-send; exit 1 → `failed` |
| no owner, activatable | run notify-send; exit 1 → `failed` |
| no owner, not activatable | `unsupported`, no notify-send |

Argv rules: every element above is a fixed constant or a validated address. User text (title, body) goes only as argv after `--`-style separation, never into a shell. Check that `notify-send` accepts `--` before the summary; **UNVERIFIED**, not in the cited man page. Otherwise, pass summary and body as separate argv elements with no leading `-`.

Deadline: each query `--reply-timeout=1000`; `notify-send` runs under the remaining budget. Total ≤ 2 s.

## 7. Open questions (not answered authoritatively)

- Exact stdout of `dbus-send --print-reply` for BOOLEAN and ARRAY replies. Not in the cited pages. Test on a private bus (`dbus-daemon --session --fork --print-address`).
- Exact exit codes of `gdbus call` on an error reply. Not documented in `gdbus(1)`.
- Fedora and Alpine package names for `dbus-send` and `gdbus`.
- Whether `notify-send` accepts `--` before the summary.
- Whether `DBUS_SESSION_BUS_ADDRESS` is honored by libnotify for the same bus. Not checked against libnotify source.
- dbus-broker (not dbus-daemon) behavior for `ListActivatableNames`. Not checked.
- Notification-spec text for the server's bus name and activation expectations. The fetched summary page did not contain the D-Bus protocol section.

## Sources

[1] https://dbus.freedesktop.org/doc/dbus-specification.html (NameHasOwner, ListActivatableNames, auto-starting, NO_AUTO_START)
[2] https://dbus.freedesktop.org/doc/dbus-send.1.html (--bus, --print-reply, --reply-timeout, exit status)
[3] https://manpages.ubuntu.com/manpages/noble/en/man1/gdbus.1.html (--address, call, wait, tuple output example)
[4] https://dbus.freedesktop.org/doc/dbus-specification.html#message-bus-starting-services (activation, ListActivatableNames)
[5] https://manpages.ubuntu.com/manpages/noble/en/man1/gdbus.1.html ("Provided by: libglib2.0-bin")
[6] https://manpages.ubuntu.com/manpages/noble/en/man1/dbus-send.1.html ("Provided by: dbus-bin")
[7] https://dbus.freedesktop.org/doc/dbus-daemon.1.html (session bus, service directories)
[8] https://manpages.ubuntu.com/manpages/noble/en/man1/notify-send.1.html (exit codes not documented; --app-name, --urgency)
[9] https://specifications.freedesktop.org/notification-spec/latest/ (Desktop Notifications Specification 1.3)
