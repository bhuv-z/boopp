package notify

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNsCommandArgv(t *testing.T) {
	c := nsCommand("-title", `a\b <i>&</i>`, "my app")
	want := []string{"--app-name=my app", "--", "-title", `a\\b &lt;i&gt;&amp;&lt;/i&gt;`}
	if c.Name != "notify-send" || !reflect.DeepEqual(c.Args, want) || c.Marker != "" || c.Stdin != "" {
		t.Fatalf("got %+v, want args %q", c, want)
	}
}

func TestNsEscapesBodyOnly(t *testing.T) {
	c := nsCommand(`<b>&\`, `<b>&\`, "-a=b")
	if c.Args[0] != "--app-name=-a=b" {
		t.Errorf("app arg = %q", c.Args[0])
	}
	if c.Args[2] != `<b>&\` {
		t.Errorf("summary escaped: %q", c.Args[2])
	}
	if c.Args[3] != `&lt;b&gt;&amp;\\` {
		t.Errorf("body = %q", c.Args[3])
	}
}

// Undo g_strcompress (\\ -> \) and the markup entities, as the receiver would.
func unescapeBody(s string) string {
	s = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
	return strings.ReplaceAll(s, `\\`, `\`)
}

func TestNsBodyRoundTrip(t *testing.T) {
	for _, m := range []string{
		`plain`, `a\b`, `\\`, `\n`, `<b>x</b>`, `&amp;`, `&lt;`, `a & b > c < d`, `C:\dir\file`, `\&<>`,
	} {
		got := nsCommand("t", m, "a").Args[3]
		if back := unescapeBody(got); back != m {
			t.Errorf("round trip %q -> %q -> %q", m, got, back)
		}
	}
}

// noQueryTool makes both D-Bus query tools look absent, so only notify-send runs.
func noQueryTool(t *testing.T) {
	t.Helper()
	old := nsLookPath
	nsLookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { nsLookPath = old })
}

func fakeNs(t *testing.T, out Outcome) *Command {
	t.Helper()
	noQueryTool(t)
	var got Command
	old := nsRun
	nsRun = func(_ context.Context, c Command) Outcome { got = c; return out }
	t.Cleanup(func() { nsRun = old })
	return &got
}

const testBus = "unix:path=/run/user/1000/bus"

// The child must see exactly the validated address, nothing else.
func TestSendNotifySendSetsOnlyValidatedBusEnv(t *testing.T) {
	got := fakeNs(t, Outcome{Launched: true})
	if r := sendNotifySend(context.Background(), "t", "m", "app", testBus); r.Status != StatusShown {
		t.Fatalf("got %+v", r)
	}
	want := []string{"DBUS_SESSION_BUS_ADDRESS=" + testBus}
	if !reflect.DeepEqual(got.Env, want) {
		t.Errorf("Env = %q, want %q", got.Env, want)
	}
}

func TestSendNotifySendMapping(t *testing.T) {
	cases := []struct {
		name string
		out  Outcome
		want Status
	}{
		{"ok", Outcome{Launched: true}, StatusShown},
		{"missing", Outcome{ExitCode: -1, Err: &exec.Error{Name: "notify-send", Err: exec.ErrNotFound}}, StatusUnsupported},
		{"cannot start", Outcome{ExitCode: -1, Err: os.ErrPermission}, StatusFailed},
		{"exit1", Outcome{Launched: true, ExitCode: 1, Stderr: "Failed to show notification\n"}, StatusFailed},
		{"timeout", Outcome{Launched: true, TimedOut: true, ExitCode: -1}, StatusFailed},
		{"overflow", Outcome{Launched: true, Overflowed: true, ExitCode: -1}, StatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeNs(t, tc.out)
			r := sendNotifySend(context.Background(), "t", "m", "app", testBus)
			if r.Status != tc.want {
				t.Fatalf("status = %q (%q), want %q", r.Status, r.Reason, tc.want)
			}
			if r.Status != StatusShown && r.Reason == "" {
				t.Error("empty reason")
			}
		})
	}
	fakeNs(t, Outcome{ExitCode: -1, Err: exec.ErrNotFound})
	if r := sendNotifySend(context.Background(), "t", "m", "a", testBus); r.Reason != "notify-send not installed" {
		t.Errorf("reason = %q", r.Reason)
	}
}

// stubNotifySend writes a shell stub that records its argv, one element per
// line, to argv.txt next to it, then exits with code. It returns the stub path
// and the record path.
func stubNotifySend(t *testing.T, code int) (stub, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub needs a POSIX sh")
	}
	dir := t.TempDir()
	stub = filepath.Join(dir, "notify-send")
	record = filepath.Join(dir, "argv.txt")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > '%s'\necho 'stub says no' >&2\nexit %d\n", record, code)
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return stub, record
}

// useStub points the runner at the stub, keeping the real argv.
func useStub(t *testing.T, stub string) {
	t.Helper()
	noQueryTool(t)
	old := nsRun
	nsRun = func(ctx context.Context, c Command) Outcome {
		c.Name = stub
		return Run(ctx, c)
	}
	t.Cleanup(func() { nsRun = old })
}

func TestNotifySendWithStub(t *testing.T) {
	for _, tc := range []struct {
		code int
		want Status
	}{{0, StatusShown}, {1, StatusFailed}} {
		stub, record := stubNotifySend(t, tc.code)
		useStub(t, stub)
		r := sendNotifySend(context.Background(), "-t", `b\ <x>`, "app", testBus)
		if r.Status != tc.want {
			t.Fatalf("exit %d: status %q (%q), want %q", tc.code, r.Status, r.Reason, tc.want)
		}
		if tc.code == 1 && !strings.Contains(r.Reason, "stub says no") {
			t.Errorf("reason lacks stderr: %q", r.Reason)
		}
		data, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		want := "--app-name=app\n--\n-t\nb\\\\ &lt;x&gt;\n"
		if string(data) != want {
			t.Errorf("stub argv = %q, want %q", data, want)
		}
	}
}

func TestNotifySendMissingBinaryWithRealRun(t *testing.T) {
	noQueryTool(t)
	old := nsRun
	nsRun = func(ctx context.Context, c Command) Outcome {
		c.Name = "boopp-no-such-notify-send-binary"
		return Run(ctx, c)
	}
	t.Cleanup(func() { nsRun = old })
	r := sendNotifySend(context.Background(), "t", "m", "a", testBus)
	if r.Status != StatusUnsupported || r.Reason != "notify-send not installed" {
		t.Errorf("got %+v", r)
	}
}

// svcFake answers the D-Bus queries with canned outcomes and records every
// command, including notify-send.
type svcFake struct {
	owner, activatable Outcome
	nsOut              Outcome
	cmds               []Command
	nsCalls            int
}

func fakeService(t *testing.T, tools map[string]bool, f *svcFake) {
	t.Helper()
	oldLook, oldRun := nsLookPath, nsRun
	nsLookPath = func(n string) (string, error) {
		if tools[n] {
			return "/usr/bin/" + n, nil
		}
		return "", exec.ErrNotFound
	}
	nsRun = func(_ context.Context, c Command) Outcome {
		f.cmds = append(f.cmds, c)
		switch {
		case c.Name == "notify-send":
			f.nsCalls++
			return f.nsOut
		case strings.Contains(strings.Join(c.Args, " "), "NameHasOwner"):
			return f.owner
		case strings.Contains(strings.Join(c.Args, " "), "ListActivatableNames"):
			return f.activatable
		}
		t.Errorf("unexpected command %+v", c)
		return Outcome{}
	}
	t.Cleanup(func() { nsLookPath, nsRun = oldLook, oldRun })
}

func okOut(s string) Outcome { return Outcome{Launched: true, Stdout: s} }

const (
	ownerTrue    = "method return time=1 sender=:1.1 -> destination=:1.2 serial=3 reply_serial=2\n   boolean true\n"
	ownerFalse   = "method return time=1 sender=:1.1 -> destination=:1.2 serial=3 reply_serial=2\n   boolean false\n"
	actWith      = "   array [\n      string \"org.a.B\"\n      string \"org.freedesktop.Notifications\"\n   ]\n"
	actWithout   = "   array [\n      string \"org.a.B\"\n      string \"org.freedesktop.Notifications.Fake\"\n   ]\n"
	nsExit1Stder = "Failed to show notification\n"
)

func TestServiceDecisionBranches(t *testing.T) {
	failedQuery := Outcome{Launched: true, ExitCode: 1, Stderr: "bus error"}
	cases := []struct {
		name        string
		f           svcFake
		want        Status
		wantReason  string
		wantNsCalls int
		wantQueries int
	}{
		{"a owner present, shown", svcFake{owner: okOut(ownerTrue), nsOut: okOut("")}, StatusShown, "", 1, 1},
		{"a owner present, exit1 failed", svcFake{owner: okOut(ownerTrue), nsOut: Outcome{Launched: true, ExitCode: 1, Stderr: nsExit1Stder}}, StatusFailed, "notify-send failed: Failed to show notification", 1, 1},
		{"b query exit error", svcFake{owner: failedQuery, nsOut: Outcome{Launched: true, ExitCode: 1, Stderr: nsExit1Stder}}, StatusFailed, "notify-send failed: Failed to show notification", 1, 1},
		{"b query timeout", svcFake{owner: Outcome{Launched: true, TimedOut: true, ExitCode: -1}, nsOut: okOut("")}, StatusShown, "", 1, 1},
		{"b query not launched", svcFake{owner: Outcome{ExitCode: -1, Err: exec.ErrNotFound}, nsOut: okOut("")}, StatusShown, "", 1, 1},
		{"b activatable query error", svcFake{owner: okOut(ownerFalse), activatable: failedQuery, nsOut: okOut("")}, StatusShown, "", 1, 2},
		{"c no owner, activatable", svcFake{owner: okOut(ownerFalse), activatable: okOut(actWith), nsOut: okOut("")}, StatusShown, "", 1, 2},
		{"d no owner, not activatable", svcFake{owner: okOut(ownerFalse), activatable: okOut(actWithout)}, StatusUnsupported, "no notification service", 0, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			fakeService(t, map[string]bool{"dbus-send": true}, &f)
			r := sendNotifySend(context.Background(), "-title", "body", "app", testBus)
			if r.Status != tc.want || (tc.wantReason != "" && r.Reason != tc.wantReason) {
				t.Fatalf("got %+v, want %q %q", r, tc.want, tc.wantReason)
			}
			if f.nsCalls != tc.wantNsCalls {
				t.Errorf("notify-send calls = %d, want %d", f.nsCalls, tc.wantNsCalls)
			}
			if got := len(f.cmds) - f.nsCalls; got != tc.wantQueries {
				t.Errorf("queries = %d, want %d", got, tc.wantQueries)
			}
		})
	}
}

func TestServiceQueryArgvFixedNoUserText(t *testing.T) {
	f := svcFake{owner: okOut(ownerFalse), activatable: okOut(actWithout)}
	fakeService(t, map[string]bool{"dbus-send": true}, &f)
	sendNotifySend(context.Background(), "UNIQ-TITLE", "UNIQ-BODY", "UNIQ-APP", testBus)
	wantOwner := []string{"--bus=" + testBus, "--print-reply", "--dest=org.freedesktop.DBus", "/org/freedesktop/DBus",
		"org.freedesktop.DBus.NameHasOwner", "string:org.freedesktop.Notifications"}
	wantList := []string{"--bus=" + testBus, "--print-reply", "--dest=org.freedesktop.DBus", "/org/freedesktop/DBus",
		"org.freedesktop.DBus.ListActivatableNames"}
	if len(f.cmds) != 2 {
		t.Fatalf("cmds = %+v", f.cmds)
	}
	for i, want := range [][]string{wantOwner, wantList} {
		c := f.cmds[i]
		if c.Name != "dbus-send" || !reflect.DeepEqual(c.Args, want) || c.Stdin != "" {
			t.Errorf("query %d = %+v, want args %q", i, c, want)
		}
		if strings.Contains(c.Name+strings.Join(c.Args, " ")+c.Stdin, "UNIQ") {
			t.Errorf("query %d carries user text: %+v", i, c)
		}
	}
}

func TestServiceNotifySendKeepsEnvAfterQuery(t *testing.T) {
	f := svcFake{owner: okOut(ownerTrue), nsOut: okOut("")}
	fakeService(t, map[string]bool{"dbus-send": true}, &f)
	sendNotifySend(context.Background(), "t", "m", "a", testBus)
	last := f.cmds[len(f.cmds)-1]
	if last.Name != "notify-send" || !reflect.DeepEqual(last.Env, []string{"DBUS_SESSION_BUS_ADDRESS=" + testBus}) {
		t.Errorf("notify-send cmd = %+v", last)
	}
}

func TestServiceGdbusFallback(t *testing.T) {
	f := svcFake{owner: okOut("(false,)\n"), activatable: okOut("(['org.a.B'],)\n")}
	fakeService(t, map[string]bool{"gdbus": true}, &f)
	r := sendNotifySend(context.Background(), "t", "m", "a", testBus)
	if r.Status != StatusUnsupported || r.Reason != "no notification service" || f.nsCalls != 0 {
		t.Fatalf("got %+v ns=%d", r, f.nsCalls)
	}
	want := []string{"call", "--address=" + testBus, "--dest", "org.freedesktop.DBus", "--object-path", "/org/freedesktop/DBus",
		"--method", "org.freedesktop.DBus.NameHasOwner", "org.freedesktop.Notifications"}
	if f.cmds[0].Name != "gdbus" || !reflect.DeepEqual(f.cmds[0].Args, want) {
		t.Errorf("gdbus cmd = %+v", f.cmds[0])
	}

	g := svcFake{owner: okOut("(false,)\n"), activatable: okOut("(['org.freedesktop.Notifications'],)\n"), nsOut: okOut("")}
	fakeService(t, map[string]bool{"gdbus": true}, &g)
	if r := sendNotifySend(context.Background(), "t", "m", "a", testBus); r.Status != StatusShown || g.nsCalls != 1 {
		t.Fatalf("got %+v ns=%d", r, g.nsCalls)
	}
}

func TestServiceNoQueryToolRunsNotifySend(t *testing.T) {
	f := svcFake{nsOut: okOut("")}
	fakeService(t, map[string]bool{}, &f)
	if r := sendNotifySend(context.Background(), "t", "m", "a", testBus); r.Status != StatusShown {
		t.Fatalf("got %+v", r)
	}
	if len(f.cmds) != 1 || f.nsCalls != 1 {
		t.Errorf("cmds = %+v", f.cmds)
	}
}

func fakeProbeRunner(t *testing.T, run func(context.Context, Command) Outcome) {
	t.Helper()
	oldLook, oldRun := nsLookPath, nsRun
	t.Cleanup(func() { nsLookPath, nsRun = oldLook, oldRun })
	nsLookPath = func(string) (string, error) { return "/usr/bin/dbus-send", nil }
	nsRun = run
}

func TestSendNotifySendProbeSubDeadline(t *testing.T) {
	for _, budget := range []time.Duration{DefaultTimeout, 400 * time.Millisecond} {
		t.Run(budget.String(), func(t *testing.T) {
			parent := ctxFor(t, budget)
			parentDeadline, _ := parent.Deadline()
			start := time.Now()
			var probeDeadlines []time.Time
			var deliveryDeadline time.Time
			fakeProbeRunner(t, func(ctx context.Context, c Command) Outcome {
				deadline, ok := ctx.Deadline()
				if !ok || deadline.After(parentDeadline) || ctx.Err() != nil {
					t.Fatalf("%s got unusable deadline %v (parent %v): %v", c.Name, deadline, parentDeadline, ctx.Err())
				}
				if c.Name == "notify-send" {
					deliveryDeadline = deadline
					return okOut("")
				}
				probeDeadlines = append(probeDeadlines, deadline)
				if strings.Contains(strings.Join(c.Args, " "), "NameHasOwner") {
					return okOut(ownerFalse)
				}
				return okOut(actWith)
			})
			if r := sendNotifySend(parent, "t", "m", "a", testBus); r.Status != StatusShown {
				t.Fatalf("got %+v, want shown", r)
			}
			if !deliveryDeadline.Equal(parentDeadline) {
				t.Errorf("delivery deadline = %v, want parent deadline %v", deliveryDeadline, parentDeadline)
			}
			if len(probeDeadlines) != 2 || !probeDeadlines[0].Equal(probeDeadlines[1]) {
				t.Fatalf("want both queries to share one deadline, got %v", probeDeadlines)
			}
			// The quarter-budget deadline moves later as setup consumes time.
			// Using the return time bounds it without assuming fast setup.
			end := time.Now()
			latest := end.Add(parentDeadline.Sub(end) / 4)
			if probeDeadlines[0].After(latest) || !probeDeadlines[0].After(start) {
				t.Errorf("probe deadline %v outside (%v, %v]", probeDeadlines[0], start, latest)
			}
		})
	}
}

const senderRecordEnv = "BOOPP_TEST_NOTIFY_SEND_RECORD"

// Dispatch before testing parses the real notify-send arguments as flags.
func TestMain(m *testing.M) {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if record := os.Getenv(senderRecordEnv); name == "notify-send" && record != "" {
		f, err := os.OpenFile(record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_, writeErr := fmt.Fprintln(f, "invoked")
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			fmt.Fprintln(os.Stderr, writeErr, closeErr)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func useSenderHelper(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	name := "notify-send"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), binary, 0o700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "invocations")
	t.Setenv("PATH", dir)
	t.Setenv(senderRecordEnv, record)
	return record
}

func TestSendNotifySendStalledProbeBudget(t *testing.T) {
	for _, member := range []string{"NameHasOwner", "ListActivatableNames"} {
		t.Run(member, func(t *testing.T) {
			record := useSenderHelper(t)
			realRun := nsRun
			stalls := 0
			fakeProbeRunner(t, func(ctx context.Context, c Command) Outcome {
				if c.Name != "dbus-send" && c.Name != "gdbus" {
					return realRun(ctx, c)
				}
				if strings.Contains(strings.Join(c.Args, " "), member) {
					stalls++
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("stalled query has no deadline")
					}
					<-ctx.Done()
					return Outcome{Launched: true, TimedOut: true, ExitCode: -1, Err: ctx.Err()}
				}
				return okOut(ownerFalse)
			})
			start := time.Now()
			absent := serviceAbsent(ctxFor(t, DefaultTimeout), testBus)
			probeElapsed := time.Since(start)
			if absent || stalls != 1 || probeElapsed > 750*time.Millisecond {
				t.Errorf("serviceAbsent = %t after %v (%d stalls), want false within 750ms after one stall", absent, probeElapsed, stalls)
			}

			start = time.Now()
			r := sendNotifySend(context.Background(), "t", "m", "a", testBus)
			elapsed := time.Since(start)
			data, err := os.ReadFile(record)
			t.Logf("serviceAbsent returned in %v; fallback status %q after %v; recorded sender invocations: %d",
				probeElapsed, r.Status, elapsed, strings.Count(string(data), "invoked\n"))
			if r.Status != StatusShown || stalls != 2 || elapsed > 2200*time.Millisecond {
				t.Errorf("got %+v after %v (%d total stalls), want shown within 2.2s after one stall", r, elapsed, stalls)
			}
			if err != nil || string(data) != "invoked\n" {
				t.Errorf("sender record = %q, error = %v; want exactly one invocation", data, err)
			}
		})
	}
}

func TestSendNotifySendPreCanceled(t *testing.T) {
	fakeProbeRunner(t, func(_ context.Context, c Command) Outcome {
		t.Fatalf("ran %s with pre-canceled context", c.Name)
		return Outcome{}
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	r := sendNotifySend(ctx, "t", "m", "a", testBus)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond || r.Status == StatusShown {
		t.Errorf("got %+v after %v, want no delivery within 200ms", r, elapsed)
	}
}

// Strict recognition: only an explicit false owner plus a recognized list
// without the exact service is absent; everything else runs notify-send.
func TestServiceRecognitionStrict(t *testing.T) {
	const dbusFalse = "   boolean false\n"
	cases := []struct {
		name         string
		tool         string
		owner, list  string
		wantNsCalled bool
	}{
		{"dbus empty owner", "dbus-send", "", "", true},
		{"dbus malformed owner", "dbus-send", "garbage\n", actWithout, true},
		{"dbus owner not false word", "dbus-send", "   boolean falsey\n", actWithout, true},
		{"dbus empty list", "dbus-send", dbusFalse, "", true},
		{"dbus malformed list", "dbus-send", dbusFalse, "array [\n string \"a\"\n", true},
		{"dbus list junk entry", "dbus-send", dbusFalse, "array [\n   uint32 1\n]\n", true},
		{"dbus non-array", "dbus-send", dbusFalse, "   boolean true\n", true},
		{"dbus recognized empty array", "dbus-send", dbusFalse, "   array [\n   ]\n", false},
		{"dbus list without service", "dbus-send", dbusFalse, actWithout, false},
		{"dbus list with service", "dbus-send", dbusFalse, actWith, true},
		{"gdbus empty owner", "gdbus", "", "", true},
		{"gdbus malformed owner", "gdbus", "(maybe,)\n", "(['a'],)\n", true},
		{"gdbus empty list", "gdbus", "(false,)\n", "", true},
		{"gdbus malformed list", "gdbus", "(false,)\n", "(['a',\n", true},
		{"gdbus unquoted entries", "gdbus", "(false,)\n", "([a],)\n", true},
		{"gdbus recognized empty array", "gdbus", "(false,)\n", "(@as [],)\n", false},
		{"gdbus empty brackets", "gdbus", "(false,)\n", "([],)\n", false},
		{"gdbus list without service", "gdbus", "(false,)\n", "(['org.a.B', 'org.freedesktop.Notifications.Fake'],)\n", false},
		{"gdbus list with service", "gdbus", "(false,)\n", "(['org.a.B', 'org.freedesktop.Notifications'],)\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := svcFake{owner: okOut(tc.owner), activatable: okOut(tc.list), nsOut: okOut("")}
			fakeService(t, map[string]bool{tc.tool: true}, &f)
			r := sendNotifySend(context.Background(), "t", "m", "a", testBus)
			if tc.wantNsCalled {
				if f.nsCalls != 1 || r.Status != StatusShown {
					t.Fatalf("got %+v ns=%d, want notify-send run", r, f.nsCalls)
				}
				return
			}
			if f.nsCalls != 0 || r.Status != StatusUnsupported || r.Reason != "no notification service" {
				t.Fatalf("got %+v ns=%d, want unsupported", r, f.nsCalls)
			}
		})
	}
}

// The bus address, GUID included, reaches the query argv and the notify-send
// env byte for byte.
func TestBusAddressWithGUIDFlowsUnchanged(t *testing.T) {
	const addr = "unix:path=/tmp/bus,guid=0123456789abcdef0123456789abcdef"
	for _, member := range []string{"NameHasOwner", "ListActivatableNames"} {
		if c := nsQueryCommand("dbus-send", addr, member); c.Args[0] != "--bus="+addr {
			t.Errorf("%s dbus-send arg = %q", member, c.Args[0])
		}
		if g := nsQueryCommand("gdbus", addr, member); g.Args[1] != "--address="+addr {
			t.Errorf("%s gdbus arg = %q", member, g.Args[1])
		}
	}
	f := svcFake{owner: okOut(ownerTrue), nsOut: okOut("")}
	fakeService(t, map[string]bool{"dbus-send": true}, &f)
	sendNotifySend(context.Background(), "t", "m", "a", addr)
	if got := f.cmds[0].Args[0]; got != "--bus="+addr {
		t.Errorf("query arg = %q", got)
	}
	last := f.cmds[len(f.cmds)-1]
	if last.Name != "notify-send" || !reflect.DeepEqual(last.Env, []string{"DBUS_SESSION_BUS_ADDRESS=" + addr}) {
		t.Errorf("notify-send cmd = %+v", last)
	}
}
