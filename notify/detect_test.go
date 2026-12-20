package notify

import (
	"errors"
	"testing"
)

// TestDetect is the detection contract: one table of injected environments,
// each with the backend it must select or the reason it is unsupported.
func TestDetect(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		env     map[string]string
		release string // content of /proc/sys/kernel/osrelease
		readErr error  // injected osrelease read failure; nil means success
		want    Target // expected backend
		reason  string // expected Result.Reason when want is TargetUnsupported
	}{
		// SSH: unsupported on every OS, ahead of every other check.
		{name: "ssh connection on linux", goos: "linux", env: map[string]string{"SSH_CONNECTION": "192.0.2.10 52222 192.0.2.20 22"}, want: TargetUnsupported, reason: "ssh session"},
		{name: "ssh tty on windows", goos: "windows", env: map[string]string{"SSH_TTY": "/dev/pts/0"}, want: TargetUnsupported, reason: "ssh session"},
		{name: "ssh on darwin", goos: "darwin", env: map[string]string{"SSH_TTY": "/dev/pts/1"}, want: TargetUnsupported, reason: "ssh session"},
		{name: "empty ssh connection is not ssh", goos: "linux", env: map[string]string{"SSH_CONNECTION": ""}, want: TargetUnsupported, reason: "no display"},
		{name: "ssh wins over wsl", goos: "linux", env: map[string]string{"SSH_CONNECTION": "192.0.2.10 52222 192.0.2.20 22"}, release: "5.15.167.4-microsoft-standard-WSL2", want: TargetUnsupported, reason: "ssh session"},

		// CI: unsupported on every OS.
		{name: "ci on linux", goos: "linux", env: map[string]string{"CI": "true"}, want: TargetUnsupported, reason: "ci environment"},
		{name: "ci on windows", goos: "windows", env: map[string]string{"CI": "true"}, want: TargetUnsupported, reason: "ci environment"},
		{name: "ci on darwin", goos: "darwin", env: map[string]string{"CI": "true"}, want: TargetUnsupported, reason: "ci environment"},
		{name: "ci one is truthy", goos: "linux", env: map[string]string{"CI": "1"}, want: TargetUnsupported, reason: "ci environment"},
		{name: "ci wins over wsl", goos: "linux", env: map[string]string{"CI": "true"}, release: "4.4.0-19041-Microsoft", want: TargetUnsupported, reason: "ci environment"},
		{name: "ci false is not ci", goos: "linux", env: map[string]string{"CI": "false", "DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, want: TargetLinux},

		// WSL: osrelease content is the only basis.
		{name: "wsl1 osrelease", goos: "linux", release: "4.4.0-19041-Microsoft", want: TargetWSL},
		{name: "wsl2 osrelease", goos: "linux", release: "5.15.167.4-microsoft-standard-WSL2", want: TargetWSL},
		{name: "wsl osrelease uppercase", goos: "linux", release: "4.4.0-19041-MICROSOFT", want: TargetWSL},
		{name: "wsl without display", goos: "linux", release: "5.15.167.4-microsoft-standard-WSL2", want: TargetWSL},
		{name: "wsl under env -i", goos: "linux", release: "5.15.167.4-microsoft-standard-WSL2", want: TargetWSL},
		{name: "wsl distro name only is not wsl", goos: "linux", env: map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, release: "6.8.0-45-generic", want: TargetLinux},
		{name: "wsl distro name without display is not wsl", goos: "linux", env: map[string]string{"WSL_DISTRO_NAME": "Ubuntu"}, release: "6.8.0-45-generic", want: TargetUnsupported, reason: "no display"},
		{name: "osrelease read error is not wsl", goos: "linux", env: map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, readErr: errors.New("open /proc/sys/kernel/osrelease: no such file or directory"), want: TargetLinux},

		// Native Linux: display plus a local session bus.
		{name: "linux with display and bus", goos: "linux", env: map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, want: TargetLinux},
		{name: "wayland only", goos: "linux", env: map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, want: TargetLinux},
		{name: "x11 only with abstract bus", goos: "linux", env: map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:abstract=/tmp/dbus-abc123,guid=0123456789abcdef0123456789abcdef"}, want: TargetLinux},
		{name: "linux with bare user bus path", goos: "linux", env: map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "/run/user/1000/bus"}, want: TargetLinux},
		{name: "linux without display", goos: "linux", env: map[string]string{"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus"}, want: TargetUnsupported, reason: "no display"},
		{name: "linux without bus", goos: "linux", env: map[string]string{"DISPLAY": ":0"}, want: TargetUnsupported, reason: "no local session bus"},
		{name: "linux with empty bus", goos: "linux", env: map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": ""}, want: TargetUnsupported, reason: "no local session bus"},
		{name: "linux with tcp bus", goos: "linux", env: map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "tcp:host=localhost,port=16068"}, want: TargetUnsupported, reason: "no local session bus"},

		// OS name decides the rest.
		{name: "windows", goos: "windows", want: TargetWindows},
		{name: "darwin", goos: "darwin", want: TargetMacOS},
		{name: "unknown os", goos: "plan9", want: TargetUnsupported, reason: "unknown operating system plan9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := Inputs{
				GOOS: tc.goos,
				LookupEnv: func(key string) (string, bool) {
					v, ok := tc.env[key]
					return v, ok
				},
				ReadFile: func(string) ([]byte, error) {
					if tc.readErr != nil {
						return nil, tc.readErr
					}
					return []byte(tc.release), nil
				},
			}
			got, bus, res := Detect(in)
			if got != TargetLinux && bus != "" {
				t.Errorf("Detect bus = %q for target %q, want empty", bus, got)
			}
			if got != tc.want {
				t.Errorf("Detect target = %q, want %q", got, tc.want)
			}
			if tc.want == TargetUnsupported {
				if res.Status != StatusUnsupported {
					t.Errorf("Detect result status = %q, want %q", res.Status, StatusUnsupported)
				}
				if res.Reason != tc.reason {
					t.Errorf("Detect reason = %q, want %q", res.Reason, tc.reason)
				}
			}
		})
	}
}

// TestValidateBusAddress covers local-only delivery: exactly one local
// endpoint passes; a mixed or multi-endpoint list (libdbus falls back through
// it) and every non-local scheme fail.
func TestValidateBusAddress(t *testing.T) {
	tests := []struct {
		name string
		addr string
		want string // normalised address; "" means rejected
	}{
		{"unix path", "unix:path=/run/user/1000/bus", "unix:path=/run/user/1000/bus"},
		{"unix path guid preserved", "unix:path=/a,guid=0123456789abcdef0123456789abcdef", "unix:path=/a,guid=0123456789abcdef0123456789abcdef"},
		{"unix abstract uppercase guid preserved", "unix:abstract=/a,guid=0123456789ABCDEF0123456789ABCDEF", "unix:abstract=/a,guid=0123456789ABCDEF0123456789ABCDEF"},
		{"unix path no guid", "unix:path=/a", "unix:path=/a"},
		{"guid non-hex", "unix:path=/a,guid=x", ""},
		{"guid contains g", "unix:path=/a,guid=0123456789abcdef0123456789abcdeg", ""},
		{"guid 33 chars", "unix:path=/a,guid=0123456789abcdef0123456789abcdef0", ""},
		{"guid 31 chars", "unix:path=/a,guid=0123456789abcdef0123456789abcde", ""},
		{"unix path only", "unix:path=/tmp/bus", "unix:path=/tmp/bus"},
		{"unix abstract only", "unix:abstract=/tmp/bus", "unix:abstract=/tmp/bus"},
		{"guid before path", "unix:guid=0123456789abcdef0123456789abcdef,path=/a", "unix:path=/a,guid=0123456789abcdef0123456789abcdef"},
		{"empty path with guid", "unix:path=,guid=0123456789abcdef0123456789abcdef", ""},
		{"empty abstract with guid", "unix:abstract=,guid=0123456789abcdef0123456789abcdef", ""},
		{"conflicting endpoints", "unix:path=/a,abstract=/b", ""},
		{"duplicate path", "unix:path=/a,path=/b", ""},
		{"unknown key", "unix:path=/a,foo=bar", ""},
		{"empty guid", "unix:path=/a,guid=", ""},
		{"duplicate guid", "unix:path=/a,guid=x,guid=y", ""},
		{"trailing comma", "unix:path=/a,", ""},
		{"empty middle field", "unix:path=/a,,guid=x", ""},
		{"field without equals", "unix:path=/a,guid", ""},
		{"guid only", "unix:guid=x", ""},
		{"unix no fields", "unix:", ""},
		{"value with extra equals", "unix:path=/a=b", ""},
		{"empty key", "unix:=x,path=/a", ""},
		{"bare user bus normalised", "/run/user/1000/bus", "unix:path=/run/user/1000/bus"},
		{"empty", "", ""},
		{"unix path no value", "unix:path=", ""},
		{"unix abstract no value", "unix:abstract=", ""},
		{"tcp", "tcp:host=1.2.3.4,port=5555", ""},
		{"mixed local then tcp", "unix:path=/x;tcp:host=1.2.3.4,port=5555", ""},
		{"mixed tcp then local", "tcp:host=1.2.3.4,port=5555;unix:path=/x", ""},
		{"multiple local", "unix:path=/x;unix:path=/y", ""},
		{"trailing empty endpoint", "unix:path=/x;", ""},
		{"leading empty endpoint", ";unix:path=/x", ""},
		{"empty middle endpoint", "unix:path=/x;;unix:path=/y", ""},
		{"only separator", ";", ""},
		{"autolaunch", "autolaunch:", ""},
		{"unixexec", "unixexec:path=/bin/sh,argv1=-c", ""},
		{"launchd", "launchd:env=DBUS_LAUNCHD_SESSION_BUS_SOCKET", ""},
		{"nonunix", "nonunix:abstract=/x", ""},
		{"session scheme", "session:", ""},
		{"dbus scheme", "dbus:path=/x", ""},
		{"unknown scheme", "foo:bar=baz", ""},
		{"bare path wrong shape", "/tmp/bus", ""},
		{"bare path with extra", "/run/user/1000/bus;tcp:host=1.2.3.4,port=1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := validateBusAddress(tc.addr)
			if ok != (tc.want != "") || got != tc.want {
				t.Errorf("validateBusAddress(%q) = %q, %v; want %q", tc.addr, got, ok, tc.want)
			}
		})
	}
}

// TestDetectBusAddress checks Detect end to end: rejected values give
// TargetUnsupported and no address, the accepted bare path comes back
// normalised.
func TestDetectBusAddress(t *testing.T) {
	detect := func(bus string) (Target, string, Result) {
		return Detect(Inputs{
			GOOS: "linux",
			LookupEnv: func(k string) (string, bool) {
				switch k {
				case "DISPLAY":
					return ":0", true
				case "DBUS_SESSION_BUS_ADDRESS":
					return bus, true
				}
				return "", false
			},
			ReadFile: func(string) ([]byte, error) { return []byte("6.8.0-generic"), nil },
		})
	}
	for _, bad := range []string{
		"", "tcp:host=1.2.3.4,port=5555",
		"unix:path=/missing;tcp:host=1.2.3.4,port=5555",
		"unix:path=/x;unix:path=/y", "unix:path=/x;", "unix:path=/x;;unix:path=/y",
		"autolaunch:", "unixexec:path=/bin/sh", "launchd:env=X",
		"unix:path=,guid=0123456789abcdef0123456789abcdef",
		"unix:abstract=,guid=0123456789abcdef0123456789abcdef",
		"unix:path=/a,abstract=/b", "unix:path=/a,path=/b", "unix:path=/a,foo=bar",
		"unix:path=/a,guid=", "unix:path=/a,guid=x,guid=y",
		"unix:path=/a,", "unix:path=/a,,guid=x", "unix:path=/a,guid",
		"unix:path=/a,guid=x", "unix:path=/a,guid=0123456789abcdef0123456789abcdeg",
		"unix:path=/a,guid=0123456789abcdef0123456789abcdef0",
	} {
		got, addr, res := detect(bad)
		if got != TargetUnsupported || addr != "" || res.Status != StatusUnsupported || res.Reason != "no local session bus" {
			t.Errorf("Detect(%q) = %q, %q, %+v; want unsupported, no address", bad, got, addr, res)
		}
	}
	got, addr, res := detect("unix:path=/tmp/bus,guid=0123456789abcdef0123456789abcdef")
	if got != TargetLinux || addr != "unix:path=/tmp/bus,guid=0123456789abcdef0123456789abcdef" || res != (Result{}) {
		t.Errorf("guid address: got %q, %q, %+v", got, addr, res)
	}
	got, addr, res = detect("/run/user/1000/bus")
	if got != TargetLinux || addr != "unix:path=/run/user/1000/bus" || res != (Result{}) {
		t.Errorf("bare path: got %q, %q, %+v", got, addr, res)
	}
}

// TestDetectReadsOsRelease pins the exact path Detect asks its injected
// reader for, so a typo cannot silently break WSL detection.
func TestDetectReadsOsRelease(t *testing.T) {
	var readPath string
	in := Inputs{
		GOOS:      "linux",
		LookupEnv: func(string) (string, bool) { return "", false },
		ReadFile: func(path string) ([]byte, error) {
			readPath = path
			return nil, errors.New("open /proc/sys/kernel/osrelease: no such file or directory")
		},
	}
	if got, _, _ := Detect(in); got != TargetUnsupported {
		t.Fatalf("Detect target = %q, want %q", got, TargetUnsupported)
	}
	if readPath != "/proc/sys/kernel/osrelease" {
		t.Errorf("osrelease path = %q, want %q", readPath, "/proc/sys/kernel/osrelease")
	}
}
