package notify

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// nsRun is the command runner; tests replace it.
var nsRun = Run

// bodyEscaper escapes the notify-send BODY only. notify-send passes the body
// through g_strcompress, so a literal backslash must be sent as "\\". The body
// is also markup, so & < > become entities. The SUMMARY is neither
// g_strcompress'd nor markup in notify-send, so it is passed raw.
// (research/packaging.md section 5.)
var bodyEscaper = strings.NewReplacer(
	`\`, `\\`,
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
)

// nsCommand builds the notify-send argv-only command. "--" ends option parsing
// so a title starting with "-" is not read as an option. The app name uses the
// joined form so its value is never a separate argv element.
func nsCommand(title, message, appName string) Command {
	return Command{
		Name: "notify-send",
		Args: []string{"--app-name=" + appName, "--", title, bodyEscaper.Replace(message)},
	}
}

// nsLookPath finds the D-Bus query tool; tests replace it.
var nsLookPath = exec.LookPath

const (
	nsService = "org.freedesktop.Notifications"
	dbusDest  = "org.freedesktop.DBus"
	dbusPath  = "/org/freedesktop/DBus"
)

// nsQueryCommand builds a fixed-argv D-Bus daemon query. It carries no user
// text. tool is "dbus-send" or "gdbus"; member is NameHasOwner or
// ListActivatableNames.
func nsQueryCommand(tool, busAddr, member string) Command {
	full := dbusDest + "." + member
	if tool == "gdbus" {
		args := []string{"call", "--address=" + busAddr, "--dest", dbusDest, "--object-path", dbusPath, "--method", full}
		if member == "NameHasOwner" {
			args = append(args, nsService)
		}
		return Command{Name: "gdbus", Args: args}
	}
	args := []string{"--bus=" + busAddr, "--print-reply", "--dest=" + dbusDest, dbusPath, full}
	if member == "NameHasOwner" {
		args = append(args, "string:"+nsService)
	}
	return Command{Name: "dbus-send", Args: args}
}

// nsQuery runs one daemon query. ok is false when the query itself failed.
func nsQuery(ctx context.Context, tool, busAddr, member string) (stdout string, ok bool) {
	out := nsRun(ctx, nsQueryCommand(tool, busAddr, member))
	if !out.Launched || out.TimedOut || out.Overflowed || out.ExitCode != 0 {
		return "", false
	}
	return out.Stdout, true
}

// ownerIsFalse reports whether the NameHasOwner reply is an explicit false:
// a "boolean false" line (dbus-send) or exactly "(false,)" (gdbus). Anything
// else, including empty or malformed output, is not an explicit false.
func ownerIsFalse(tool, stdout string) bool {
	if tool == "gdbus" {
		return strings.TrimSpace(stdout) == "(false,)"
	}
	for _, line := range strings.Split(stdout, "\n") {
		if strings.TrimSpace(line) == "boolean false" {
			return true
		}
	}
	return false
}

// parseNames extracts the names from a ListActivatableNames reply. ok is
// false unless the reply is a recognized array: for dbus-send an "array [" line
// followed only by `string "..."` lines and a closing "]" line; for gdbus
// "([...],)" or "(@as [],)" holding only single-quoted names.
func parseNames(tool, stdout string) (names []string, ok bool) {
	if tool == "gdbus" {
		s := strings.TrimSpace(stdout)
		if s == "(@as [],)" {
			return nil, true
		}
		if !strings.HasPrefix(s, "([") || !strings.HasSuffix(s, "],)") {
			return nil, false
		}
		inner := strings.TrimSpace(s[2 : len(s)-3])
		if inner == "" {
			return nil, true
		}
		for _, part := range strings.Split(inner, ",") {
			part = strings.TrimSpace(part)
			if len(part) < 2 || part[0] != '\'' || part[len(part)-1] != '\'' {
				return nil, false
			}
			names = append(names, part[1:len(part)-1])
		}
		return names, true
	}
	in := false
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case !in && line == "array [":
			in = true
		case !in && line == "array []":
			return nil, true
		case !in:
		case line == "]":
			return names, true
		case len(line) >= 9 && strings.HasPrefix(line, `string "`) && strings.HasSuffix(line, `"`):
			names = append(names, line[8:len(line)-1])
		default:
			return nil, false
		}
	}
	return nil, false
}

// serviceAbsent reports true only when the owner reply is an explicit false
// AND the activatable reply is a recognized list without the exact service
// name. Any query problem, empty or unrecognized output, or no query tool
// returns false so notify-send decides.
func serviceAbsent(ctx context.Context, busAddr string) bool {
	parentDeadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil {
		return false
	}
	tool := "dbus-send"
	if _, err := nsLookPath(tool); err != nil {
		tool = "gdbus"
		if _, err := nsLookPath(tool); err != nil {
			return false
		}
	}
	// Both optional queries share at most a quarter of the remaining budget.
	probeDeadline := time.Now().Add(time.Until(parentDeadline) / 4)
	probeCtx, cancel := context.WithDeadline(ctx, probeDeadline)
	defer cancel()
	owner, ok := nsQuery(probeCtx, tool, busAddr, "NameHasOwner")
	if !ok || !ownerIsFalse(tool, owner) {
		return false
	}
	reply, ok := nsQuery(probeCtx, tool, busAddr, "ListActivatableNames")
	if !ok {
		return false
	}
	names, ok := parseNames(tool, reply)
	if !ok {
		return false
	}
	for _, n := range names {
		if n == nsService {
			return false
		}
	}
	return true
}

// sendNotifySend shows a Linux desktop notification through notify-send.
// busAddr is the validated single bus address from Detect; the child sees only
// it, never the parent's DBUS_SESSION_BUS_ADDRESS. A live bus with no
// notification service (no owner, not activatable) is unsupported, decided by
// fixed-argv queries before notify-send runs. The queries can use at most a
// quarter of the remaining delivery budget (2 s overall by default). A missing
// binary is unsupported. Any other exit 1 is failed with stderr.
func sendNotifySend(ctx context.Context, title, message, appName, busAddr string) Result {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	if serviceAbsent(ctx, busAddr) {
		return Result{Status: StatusUnsupported, Reason: "no notification service"}
	}
	if ctx.Err() != nil {
		return Result{Status: StatusFailed, Reason: "notify-send could not start"}
	}
	c := nsCommand(title, message, appName)
	c.Env = []string{"DBUS_SESSION_BUS_ADDRESS=" + busAddr}
	out := nsRun(ctx, c)
	switch {
	case !out.Launched && errors.Is(out.Err, exec.ErrNotFound):
		return Result{Status: StatusUnsupported, Reason: "notify-send not installed"}
	case !out.Launched:
		return Result{Status: StatusFailed, Reason: "notify-send could not start"}
	case out.TimedOut:
		return Result{Status: StatusFailed, Reason: "notify-send timed out"}
	case out.Overflowed:
		return Result{Status: StatusFailed, Reason: "notify-send output too large"}
	case out.ExitCode != 0:
		return Result{Status: StatusFailed, Reason: stderrReason("notify-send", out)}
	}
	return Result{Status: StatusShown}
}
