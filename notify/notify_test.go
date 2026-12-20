package notify

import (
	"context"
	"strings"
	"testing"
)

type calls struct {
	ps, osa, ns int
	title, msg  string
	app         string
	bus         string
}

// hook replaces detection and all backends; it restores them on cleanup.
func hook(t *testing.T, target Target, det Result, back Result, c *calls, panicIn bool) {
	t.Helper()
	od, op, oo, on := detectPlatform, sendPowerShell, sendOsaScriptFn, sendNotifySendFn
	t.Cleanup(func() {
		detectPlatform, sendPowerShell, sendOsaScriptFn, sendNotifySendFn = od, op, oo, on
	})
	detectPlatform = func(Inputs) (Target, string, Result) { return target, "unix:path=/run/user/1000/bus", det }
	rec := func(title, msg, app string) Result {
		if panicIn {
			panic("boom")
		}
		c.title, c.msg, c.app = title, msg, app
		return back
	}
	sendPowerShell = func(_ context.Context, ti, m string) Result { c.ps++; return rec(ti, m, "") }
	sendOsaScriptFn = func(_ context.Context, ti, m, a string) Result { c.osa++; return rec(ti, m, a) }
	sendNotifySendFn = func(_ context.Context, ti, m, a, bus string) Result {
		c.ns++
		c.bus = bus
		return rec(ti, m, a)
	}
}

// Send must hand the address Detect validated to the Linux backend.
func TestSendPassesBusAddressToLinuxBackend(t *testing.T) {
	var c calls
	hook(t, TargetLinux, Result{}, Result{Status: StatusShown}, &c, false)
	var want string
	detectPlatform = func(Inputs) (Target, string, Result) {
		want = "unix:path=/run/user/42/bus"
		return TargetLinux, want, Result{}
	}
	if got := Send(context.Background(), "t", "m", "a"); got.Status != StatusShown {
		t.Fatalf("got %+v", got)
	}
	if c.ns != 1 || c.bus != want {
		t.Fatalf("ns=%d bus=%q, want 1 call with %q", c.ns, c.bus, want)
	}
}

// Send must hand the sanitized app name to the macOS backend.
func TestSendPassesSanitizedAppNameToMacOSBackend(t *testing.T) {
	var c calls
	hook(t, TargetMacOS, Result{}, Result{Status: StatusShown}, &c, false)
	Send(context.Background(), "t", "m", "-app\tname")
	if c.osa != 1 || c.app != "-app name" {
		t.Fatalf("osa=%d app=%q", c.osa, c.app)
	}
}

func TestSendDispatch(t *testing.T) {
	shown := Result{Status: StatusShown}
	failed := Result{Status: StatusFailed, Reason: "backend broke"}
	tests := []struct {
		name   string
		target Target
		back   Result
		want   Result
		ps     int
		osa    int
		ns     int
	}{
		{"wsl shown", TargetWSL, shown, shown, 1, 0, 0},
		{"windows shown", TargetWindows, shown, shown, 1, 0, 0},
		{"macos shown", TargetMacOS, shown, shown, 0, 1, 0},
		{"linux shown", TargetLinux, shown, shown, 0, 0, 1},
		{"linux failed", TargetLinux, failed, failed, 0, 0, 1},
		{"wsl failed", TargetWSL, failed, failed, 1, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var c calls
			hook(t, tc.target, Result{}, tc.back, &c, false)
			got := Send(context.Background(), "t", "m", "a")
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
			if c.ps != tc.ps || c.osa != tc.osa || c.ns != tc.ns {
				t.Fatalf("calls ps=%d osa=%d ns=%d", c.ps, c.osa, c.ns)
			}
		})
	}
}

func TestSendUnsupportedVerbatim(t *testing.T) {
	var c calls
	det := Result{Status: StatusUnsupported, Reason: "ssh session"}
	hook(t, TargetUnsupported, det, Result{Status: StatusShown}, &c, false)
	got := Send(context.Background(), "t", "m", "")
	if got != det {
		t.Fatalf("got %+v want %+v", got, det)
	}
	if c.ps+c.osa+c.ns != 0 {
		t.Fatal("backend called")
	}
}

func TestSendEmptyTitle(t *testing.T) {
	for _, title := range []string{"", "   ", "\n\t \r", "\x00\x07"} {
		var c calls
		hook(t, TargetLinux, Result{}, Result{Status: StatusShown}, &c, false)
		got := Send(context.Background(), title, "m", "")
		want := Result{Status: StatusFailed, Reason: "empty title"}
		if got != want {
			t.Fatalf("title %q: got %+v", title, got)
		}
		if c.ps+c.osa+c.ns != 0 {
			t.Fatalf("title %q: backend called", title)
		}
	}
}

func TestSendRecoversPanic(t *testing.T) {
	for _, target := range []Target{TargetWSL, TargetMacOS, TargetLinux} {
		var c calls
		hook(t, target, Result{}, Result{}, &c, true)
		got := Send(context.Background(), "t", "m", "")
		if got.Status != StatusFailed {
			t.Fatalf("%s: got %+v", target, got)
		}
	}
}

func TestSendSanitisesBeforeDispatch(t *testing.T) {
	var c calls
	hook(t, TargetLinux, Result{}, Result{Status: StatusShown}, &c, false)
	Send(context.Background(), "a\nb\x07"+strings.Repeat("x", 200), "line1\r\nline2\x00", "app\tname")
	if strings.ContainsAny(c.title, "\n\x07") || len([]rune(c.title)) != TitleLimit || !strings.HasSuffix(c.title, "…") {
		t.Fatalf("title not sanitised: %q", c.title)
	}
	if c.msg != "line1  line2" {
		t.Fatalf("message not sanitised: %q", c.msg)
	}
	if c.app != "app name" {
		t.Fatalf("app not sanitised: %q", c.app)
	}
}

func TestSendWSLWithoutDisplayUsesPowerShell(t *testing.T) {
	var c calls
	od, op := detectPlatform, sendPowerShell
	t.Cleanup(func() { detectPlatform, sendPowerShell = od, op })
	detectPlatform = func(in Inputs) (Target, string, Result) {
		return Detect(Inputs{
			GOOS: "linux",
			LookupEnv: func(k string) (string, bool) {
				return "", false // DISPLAY and everything else unset
			},
			ReadFile: func(string) ([]byte, error) { return []byte("5.15.0-microsoft-standard-WSL2\n"), nil },
		})
	}
	sendPowerShell = func(context.Context, string, string) Result {
		c.ps++
		return Result{Status: StatusShown}
	}
	got := Send(context.Background(), "t", "m", "")
	if got.Status != StatusShown || c.ps != 1 {
		t.Fatalf("got %+v ps=%d", got, c.ps)
	}
}
