package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "boopp-cli-")
	if err != nil {
		panic(err)
	}
	name := "boopp"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binPath = filepath.Join(dir, name)
	if out, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		panic("build failed: " + err.Error() + "\n" + string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type out struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// runBin runs the binary in a fresh working dir and returns the parsed single
// JSON line, the raw stdout, stderr and the exit code.
func runBin(t *testing.T, env []string, args ...string) (out, string, string, int) {
	t.Helper()
	wd := t.TempDir()
	// False positive: binPath is the test's own freshly built binary; args is fixed test data; no shell.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.Command(binPath, args...)
	cmd.Dir = wd
	cmd.Env = env
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(wd); len(entries) != 0 {
		t.Fatalf("residue in working dir: %v", entries)
	}
	raw := so.String()
	if strings.Count(raw, "\n") != 1 || !strings.HasSuffix(raw, "\n") {
		t.Fatalf("stdout is not exactly one line: %q", raw)
	}
	var o out
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatalf("invalid JSON %q: %v", raw, err)
	}
	if strings.Contains(se.String(), "goroutine") || strings.Contains(raw, "goroutine") {
		t.Fatalf("stack trace: %s", se.String())
	}
	return o, raw, se.String(), code
}

// skipUnlessNativeLinux skips the test unless it runs on native Linux. WSL
// routes notifications to PowerShell and every other OS uses another backend.
func skipUnlessNativeLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	if b, _ := os.ReadFile("/proc/sys/kernel/osrelease"); strings.Contains(strings.ToLower(string(b)), "microsoft") {
		t.Skip("WSL routes to PowerShell")
	}
}

// linuxEnv builds the environment that reaches the native-Linux backend: a
// display, a local session-bus address that is never dialled, and a PATH
// holding only fakeDir, so dbus-send and gdbus are absent and the backend
// falls back to running notify-send (the fake in fakeDir). runBin replaces the
// whole child environment, so CI, SSH_CONNECTION, SSH_TTY and WSL_DISTRO_NAME
// are absent and cannot short-circuit detection.
func linuxEnv(fakeDir string) []string {
	return []string{
		"PATH=" + fakeDir,
		"DISPLAY=:0",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/tmp/fake-bus",
	}
}

// writeFakeNotifySend writes a fake notify-send script into a fresh temp dir
// and returns that dir. The script ignores its argv: it optionally prints one
// line to stderr, then exits with exitCode. Its "#!/bin/sh" shebang is an
// absolute path resolved by the kernel, never through PATH; the tests using it
// run only on native Linux.
func writeFakeNotifySend(t *testing.T, exitCode int, stderrLine string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n"
	if stderrLine != "" {
		script += "echo '" + stderrLine + "' >&2\n"
	}
	script += "exit " + strconv.Itoa(exitCode) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUnsupportedSSH(t *testing.T) {
	start := time.Now()
	o, raw, _, code := runBin(t, []string{"SSH_CONNECTION=1"}, "--title", "t", "--message", "m")
	if code != 2 || o.Status != "unsupported" || o.Reason != "ssh session" {
		t.Fatalf("code=%d out=%q", code, raw)
	}
	if time.Since(start) > 2200*time.Millisecond {
		t.Fatalf("too slow: %v", time.Since(start))
	}
}

func TestEmptyTitle(t *testing.T) {
	o, raw, _, code := runBin(t, []string{"SSH_CONNECTION=1"}, "--title", "   ", "--message", "m")
	if code != 1 || o.Status != "failed" || o.Reason != "empty title" {
		t.Fatalf("code=%d out=%q", code, raw)
	}
	if raw != `{"status":"failed","reason":"empty title"}`+"\n" {
		t.Fatalf("raw=%q", raw)
	}
}

func TestMissingBackendFails(t *testing.T) {
	skipUnlessNativeLinux(t)
	env := []string{"PATH=" + t.TempDir(), "DISPLAY=:0", "DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent"}
	o, raw, _, code := runBin(t, env, "--title", "t", "--message", "m")
	if code != 2 || o.Status != "unsupported" || o.Reason == "" {
		t.Fatalf("code=%d out=%q", code, raw)
	}
}

// TestNotifySendShown asserts the CLI success path: a notify-send that exits 0
// makes the CLI exit 0 and print {"status":"shown"}.
func TestNotifySendShown(t *testing.T) {
	skipUnlessNativeLinux(t)
	dir := writeFakeNotifySend(t, 0, "")
	o, raw, _, code := runBin(t, linuxEnv(dir), "--title", "t", "--message", "m")
	if code != 0 || o.Status != "shown" {
		t.Fatalf("code=%d out=%q", code, raw)
	}
	if raw != `{"status":"shown"}`+"\n" {
		t.Fatalf("raw=%q", raw)
	}
}

// TestNotifySendFailed asserts a generic backend failure: a notify-send that
// exits 1 after printing a stderr line makes the CLI exit 1 and print
// {"status":"failed","reason":"..."}.
func TestNotifySendFailed(t *testing.T) {
	skipUnlessNativeLinux(t)
	dir := writeFakeNotifySend(t, 1, "fake failure")
	o, raw, _, code := runBin(t, linuxEnv(dir), "--title", "t", "--message", "m")
	if code != 1 || o.Status != "failed" || o.Reason == "" {
		t.Fatalf("code=%d out=%q", code, raw)
	}
}

// TestHostileArgvShown runs the success path with hostile text in title,
// message and app-name. The fake notify-send ignores its argv and exits 0, so
// exit 0 and {"status":"shown"} prove no shell interpretation reached it;
// runBin additionally fails on any residue in the working dir, catching an
// injected file write such as "$(touch pwned)".
func TestHostileArgvShown(t *testing.T) {
	skipUnlessNativeLinux(t)
	dir := writeFakeNotifySend(t, 0, "")
	texts := []string{
		`"quoted" 'single'`,
		"$(touch pwned) `touch pwned2` ${HOME}",
		"line1\nline2\r\nline3\t\x1b[31m",
		"emoji 🔔 ✅ 日本語",
		"; rm -rf / # && | > out.txt",
		"--title",
	}
	for _, s := range texts {
		o, raw, _, code := runBin(t, linuxEnv(dir), "--title", s, "--message", s, "--app-name", s)
		if code != 0 || o.Status != "shown" {
			t.Fatalf("%q: code=%d out=%q", s, code, raw)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		{"--title", "t"},
		{"--message", "m"},
		{},
		{"--title", "t", "--message", "m", "--bogus"},
		{"--title", "t", "--message", "m", "extra"},
	}
	for _, args := range cases {
		o, raw, _, code := runBin(t, []string{"SSH_CONNECTION=1"}, args...)
		if code != 64 || o.Status != "failed" || o.Reason == "" {
			t.Fatalf("args %v: code=%d out=%q", args, code, raw)
		}
	}
}

func TestHostileArgv(t *testing.T) {
	texts := []string{
		`"quoted" 'single'`,
		"$(touch pwned) `touch pwned2` ${HOME}",
		"line1\nline2\r\nline3\t\x1b[31m",
		"emoji 🔔 ✅ 日本語",
		"; rm -rf / # && | > out.txt",
		"--title",
	}
	for _, s := range texts {
		_, _, _, code := runBin(t, []string{"SSH_CONNECTION=1"}, "--title", s, "--message", s, "--app-name", s)
		// runBin already asserts one valid JSON line and no residue.
		if code != 0 && code != 1 && code != 2 {
			t.Fatalf("%q: exit %d", s, code)
		}
	}
}
