package notify

import (
	"regexp"
	"strings"
)

// Target names the notification backend Detect selected.
type Target string

const (
	// TargetWindows is the native Windows toast backend.
	TargetWindows Target = "windows"
	// TargetWSL is the Windows toast backend reached through WSL interop.
	TargetWSL Target = "wsl"
	// TargetMacOS is the macOS Notification Center backend.
	TargetMacOS Target = "macos"
	// TargetLinux is the desktop notification-service backend.
	TargetLinux Target = "linux"
	// TargetUnsupported means the environment cannot show notifications.
	TargetUnsupported Target = "unsupported"
)

// Inputs carries every signal Detect reads. Detect never touches the real
// machine: the production caller wires runtime.GOOS, os.LookupEnv and
// os.ReadFile (a later step); tests inject fakes. Function fields must be
// non-nil.
type Inputs struct {
	// GOOS is the OS name: "linux", "windows" or "darwin".
	GOOS string
	// LookupEnv reports an environment variable's value and whether it is
	// set, like os.LookupEnv.
	LookupEnv func(key string) (string, bool)
	// ReadFile reads a whole file, like os.ReadFile. Detect reads it with
	// the path "/proc/sys/kernel/osrelease".
	ReadFile func(path string) ([]byte, error)
}

// Detect decides which backend should show a notification, from in only.
// When the environment cannot show one — SSH, CI, no display, no local
// session bus, unknown OS — it returns TargetUnsupported with a Result
// carrying StatusUnsupported and a short reason. Otherwise it returns the
// chosen Target and the zero Result: the send step reports the real outcome.
// The string result is the validated, normalised session bus address for
// TargetLinux (see validateBusAddress) and "" for every other target; the
// Linux backend must pass exactly that address to its child.
//
// Checks run in this order, earlier wins: SSH, CI, WSL, OS name, Linux
// display, Linux session bus. WSL is decided by the osrelease content
// alone. WSL_DISTRO_NAME is never consulted: it is lost under sudo and
// env -i and cannot override osrelease, so it could never change a correct
// decision.
func Detect(in Inputs) (Target, string, Result) {
	// 1. SSH: a remote session has no local desktop.
	if ssh, _ := in.LookupEnv("SSH_CONNECTION"); ssh != "" {
		return unsupported("ssh session")
	}
	if tty, _ := in.LookupEnv("SSH_TTY"); tty != "" {
		return unsupported("ssh session")
	}
	// 2. CI: headless runners have no desktop.
	if ci, _ := in.LookupEnv("CI"); ciTruthy(ci) {
		return unsupported("ci environment")
	}
	// 3. WSL: osrelease is the authoritative signal.
	if in.GOOS == "linux" && isWSL(in) {
		return TargetWSL, "", Result{}
	}
	// 4. OS name.
	switch in.GOOS {
	case "windows":
		return TargetWindows, "", Result{}
	case "darwin":
		return TargetMacOS, "", Result{}
	case "linux":
		// 5. No X11 or Wayland display: nothing to notify on.
		display, _ := in.LookupEnv("DISPLAY")
		wayland, _ := in.LookupEnv("WAYLAND_DISPLAY")
		if display == "" && wayland == "" {
			return unsupported("no display")
		}
		// 6. The session bus must be one local endpoint.
		raw, _ := in.LookupEnv("DBUS_SESSION_BUS_ADDRESS")
		bus, ok := validateBusAddress(raw)
		if !ok {
			return unsupported("no local session bus")
		}
		return TargetLinux, bus, Result{}
	}
	return unsupported("unknown operating system " + in.GOOS)
}

// unsupported builds the decision for an environment that cannot notify.
func unsupported(reason string) (Target, string, Result) {
	return TargetUnsupported, "", Result{Status: StatusUnsupported, Reason: reason}
}

// isWSL reports whether the machine is WSL. Only the osrelease content
// counts; a read error means not WSL.
func isWSL(in Inputs) bool {
	data, err := in.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(data)), "microsoft")
}

// userBus matches the bare session-bus path form /run/user/<uid>/bus.
var userBus = regexp.MustCompile(`^/run/user/[0-9]+/bus$`)

// validateBusAddress checks a DBUS_SESSION_BUS_ADDRESS value and returns the
// single local address the child must use. ok is false unless the value is
// exactly one endpoint that is local: unix:path=<p>, unix:abstract=<a> or the
// bare /run/user/<uid>/bus path (normalised to unix:path=...).
//
// libdbus tries a ";"-separated list in order and falls back to the next
// endpoint, so every segment is checked: an empty segment or any non-local
// one (tcp, unixexec, launchd, autolaunch, nonunix, unknown) rejects the whole
// value. A list is rejected even when every segment is local: the child then
// gets one unambiguous address, and the decision never depends on which
// endpoint libdbus would try first.
//
// The unix transport is parsed field by field ("unix:key=value,key=value").
// Every field must be key=value with exactly one "=" and a nonempty key and
// value. Exactly one of path or abstract is required; guid is optional, at
// most once; any other key, a duplicate key or an empty field rejects the
// value.
//
// guid (docs/research/dbus.md, D-Bus spec "UUIDs"): optional; when present it
// must be exactly 32 hex digits [0-9a-fA-F]{32}, else the value is rejected.
// It is PRESERVED in the result: it tells address/socket reuse apart, so
// dropping it could route to a different bus than the caller meant. The
// result is unix:path=<p> or unix:abstract=<a>, with ,guid=<32hex> appended
// when present.
func validateBusAddress(addr string) (string, bool) {
	if addr == "" {
		return "", false
	}
	segs := strings.Split(addr, ";")
	if len(segs) != 1 {
		return "", false
	}
	seg := segs[0]
	if userBus.MatchString(seg) {
		return "unix:path=" + seg, true
	}
	rest, ok := strings.CutPrefix(seg, "unix:")
	if !ok {
		return "", false
	}
	var kind, value, guid string
	seen := map[string]bool{}
	for _, f := range strings.Split(rest, ",") {
		k, v, found := strings.Cut(f, "=")
		if !found || k == "" || v == "" || strings.Contains(v, "=") || seen[k] {
			return "", false
		}
		seen[k] = true
		switch k {
		case "path", "abstract":
			if kind != "" {
				return "", false
			}
			kind, value = k, v
		case "guid":
			if !guidHex.MatchString(v) {
				return "", false
			}
			guid = v
		default:
			return "", false
		}
	}
	if kind == "" {
		return "", false
	}
	out := "unix:" + kind + "=" + value
	if guid != "" {
		out += ",guid=" + guid
	}
	return out, true
}

// guidHex matches a D-Bus guid value: exactly 32 hex digits.
var guidHex = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// ciTruthy reports whether a CI value means "running in CI". "true" in any
// case and "1" are truthy; every other value is not.
func ciTruthy(v string) bool {
	return strings.EqualFold(v, "true") || v == "1"
}
