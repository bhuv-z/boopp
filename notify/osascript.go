package notify

import (
	"context"
	"strings"
)

// osaScript is the fixed AppleScript source, sent on stdin. User text is never
// spliced into it: title and message arrive as the run handler's argv.
const osaScript = `on run argv
if (count of argv) > 2 and item 3 of argv is not "" then
display notification (item 2 of argv) with title (item 1 of argv) subtitle (item 3 of argv)
else
display notification (item 2 of argv) with title (item 1 of argv)
end if
end run
`

// osaRun is the command runner; tests replace it.
var osaRun = Run

// osaCommand builds the osascript argv-only command.
//
// Argument handling choice: argv via stdin script, not environment variables.
// Title, message and app name travel as argv data through "on run argv", never
// in the script text. The man page documents
// "-" as the script-name placeholder for a stdin-read script, and everything
// after it is passed to "on run argv". osascript stops option parsing at "-"
// (the first non-option operand), so title/message starting with "-" or "="
// are expected to arrive intact. That last point is not documented, so the
// darwin-only test (osascript_macos_test.go) checks it on the CI macOS runner.
// No "--" or dummy argument is used. Title goes first, message second, the
// sanitized app name third (shown as the subtitle when not empty).
func osaCommand(title, message, appName string) Command {
	return Command{
		Name:  "osascript",
		Args:  []string{"-l", "AppleScript", "-", title, message, appName},
		Stdin: osaScript,
	}
}

// sendOsaScript shows a macOS notification through osascript. Status shown
// means osascript accepted the request (exit 0). macOS permission belongs to
// the sending app, so a person may still see nothing.
//
// appName (already sanitized by Send) becomes the notification subtitle;
// empty means no subtitle.
func sendOsaScript(ctx context.Context, title, message, appName string) Result {
	out := osaRun(ctx, osaCommand(title, message, appName))
	switch {
	case !out.Launched:
		return Result{Status: StatusUnsupported, Reason: "osascript not available"}
	case out.TimedOut:
		return Result{Status: StatusFailed, Reason: "osascript timed out"}
	case out.Overflowed:
		return Result{Status: StatusFailed, Reason: "osascript output too large"}
	case out.ExitCode != 0:
		return Result{Status: StatusFailed, Reason: stderrReason("osascript", out)}
	}
	return Result{Status: StatusShown}
}

// stderrReason makes a short single-line reason from a failed run.
func stderrReason(tool string, out Outcome) string {
	msg := Sanitize(strings.TrimSpace(out.Stderr), 200)
	if msg == "" {
		return tool + " failed"
	}
	return tool + " failed: " + msg
}
