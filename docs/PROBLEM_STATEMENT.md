# Problem statement

## The problem

Automated tools sometimes need a person. A browser agent hits a login page, a long build finishes, or a job needs approval. The tool can only wait. The person is often looking at another window and doesn't know.

Desktop notifications fix this, but there is no single way to raise one that works everywhere:

- Each desktop OS has its own notification system with its own rules.
- WSL is the hardest case. A Linux process runs there, but the person sees the Windows desktop. The standard Linux notification path does nothing visible on a plain WSL install.
- Existing cross-platform notifiers pick a backend from the OS name. Inside WSL the OS name is "Linux", so they take the Linux path and the person sees nothing.
- Some platforms drop notifications silently. Windows ignores notifications from an app it doesn't recognise. macOS needs permission for the app that sends them.

## Goal

One small, dependable tool that raises a desktop notification from macOS, Windows, Linux and WSL. The caller gives it a title and a message. The person sees a notification on the desktop they are actually using.

The first consumer is a browser-automation server. It needs to tell a person "a hand-off is waiting for you" while its agent may be hidden inside nested sub-tasks and its windows may be behind other windows.

## Good enough for v1

v1 is fire-and-forget. It shows a notification and reports what happened. It does not wait for the person to react.

### Platforms

| Platform | Expected result |
|---|---|
| macOS | Notification in Notification Center |
| Windows 10 and 11 | Toast notification, kept in the notification center |
| Linux desktop | Notification through the desktop's standard notification service |
| WSL 2 | Toast on the Windows desktop, not a Linux notification |
| No desktop (SSH session, CI, container) | Nothing shown; reports "unsupported" |

### Behaviour

- **Input:** title and message as plain text, plus an optional app name. Nothing else.
- **Detection:** works out the platform itself, and tells WSL apart from native Linux. The caller passes no flags.
- **Fast:** returns within a short, fixed time limit (about 2 seconds) even if the notification system hangs.
- **Never breaks the caller:** never crashes or raises an error into the caller. Every outcome comes back as a result value.
- **Honest result:** returns one of `shown`, `unsupported` or `failed`, with a short reason when it isn't `shown`. `shown` means the OS accepted the notification. It does not mean the person saw it.
- **Usable two ways:** as a command-line tool and as a library call, with the same behaviour.

### Security

- Title and message are data. They must never be interpreted as a command, script or markup on any platform. Quotes, newlines, shell characters and very long input must not change what runs.
- Long text is cut to a documented limit. Control characters are removed.
- No network access. Nothing leaves the machine.
- No background service, no admin rights, no files left behind.
- WSL needs no install step on the Windows side. Use only what a standard Windows install already has.

### Known pitfalls v1 must handle

- **Windows drops notifications from unknown apps without an error.** Send under an app identity Windows already knows, so the notification appears on a clean machine.
- **Do Not Disturb and Focus modes** can hide a notification after the OS accepted it. Document this. v1 does not try to detect it.
- **macOS permission** belongs to the app that sends the notification. Missing permission cannot be detected: `osascript` reports success either way. `shown` means `osascript` accepted the request, not that macOS displayed it.
- **Linux without a notification service** (minimal window managers, headless sessions) returns `unsupported`, not a hang.

### Acceptance checks

1. WSL 2 and Windows are checked manually with screenshots. Linux and macOS are checked through automated CI runs. Manual Linux and macOS screenshots are deferred until hardware is available.
2. Automated tests cover platform detection (including WSL against native Linux), the time limit, each result value, and hostile input (quotes, shell characters, newlines, very long text, non-Latin text).
3. With no desktop, the tool returns `unsupported` within the time limit.
4. Release builds come from CI with checkable provenance, so consumers can pin an exact version.

## Out of scope for v1

These are the parts that make a "universal notifier" grow fast. Leave them out until a real consumer needs one.

- **Action buttons, click handling and replies.** On WSL, getting a click back to the Linux side needs a registered Windows handler or a long-running Windows process. That breaks "no install, no service".
- Waiting for the person to dismiss the notification, and any other callback.
- Updating, replacing or withdrawing a notification after it is sent.
- Custom icons, images, sounds and urgency levels.
- Notification history or persistence.
- Phone push, email or any remote channel.
- Scheduled or delayed notifications.
- Detecting whether the person actually saw it.

## Possible later versions

- Optional icon and app name shown on the notification.
- A single "open this" click action where the platform supports it without extra setup.
- Urgency hints that the platform respects.
