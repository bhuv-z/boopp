package notify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testMarker = "BOOPP_TOAST_ACCEPTED"

// helperCmd re-executes the test binary as a simulated child. The mode and its
// arguments follow a "--" and a sentinel; no environment is changed.
func helperCmd(marker string, mode string, args ...string) Command {
	a := []string{"-test.run=^TestHelperProcess$", "--", "boopp-helper", mode}
	return Command{Name: os.Args[0], Args: append(a, args...), Marker: marker}
}

// TestHelperProcess is the simulated child. It does nothing in a normal run.
func TestHelperProcess(t *testing.T) {
	i := 0
	for i < len(os.Args) && os.Args[i] != "--" {
		i++
	}
	if i+2 >= len(os.Args) || os.Args[i+1] != "boopp-helper" {
		return
	}
	mode, args := os.Args[i+2], os.Args[i+3:]
	switch mode {
	case "marker-now":
		fmt.Println(args[0])
	case "marker-crlf":
		fmt.Print(args[0] + "\r\n")
	case "marker-late": // sleep args[1] ms, then print the marker
		ms, _ := strconv.Atoi(args[1])
		time.Sleep(time.Duration(ms) * time.Millisecond)
		fmt.Println(args[0])
	case "marker-embedded":
		fmt.Println("prefix " + args[0])
	case "print-env": // print os.Getenv(args[0])
		fmt.Println(os.Getenv(args[0]))
	case "no-marker":
	case "exit":
		code, _ := strconv.Atoi(args[0])
		os.Exit(code)
	case "echo-argv":
		for _, a := range args {
			fmt.Printf("%q\n", a)
		}
	case "flood-stdout":
		fmt.Println(args[0])
		buf := []byte(strings.Repeat("x", 4096))
		for {
			if _, err := os.Stdout.Write(buf); err != nil {
				os.Exit(0)
			}
		}
	case "flood-stderr":
		buf := []byte(strings.Repeat("y", 4096))
		for {
			if _, err := os.Stderr.Write(buf); err != nil {
				os.Exit(0)
			}
		}
	case "grand": // descendant: write a file after a delay, if still alive
		ms, _ := strconv.Atoi(args[1])
		time.Sleep(time.Duration(ms) * time.Millisecond)
		_ = os.WriteFile(args[0], []byte("alive"), 0o600)
	case "spawn": // args: file, grandMs, leaderMs (0 = leader exits at once)
		self := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$", "--",
			"boopp-helper", "grand", args[0], args[1])
		self.Stdout, self.Stderr = os.Stdout, os.Stderr // hold the pipes
		if err := self.Start(); err != nil {
			os.Exit(2)
		}
		ms, _ := strconv.Atoi(args[2])
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	os.Exit(0)
}

func ctxFor(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestRunMarkerBeforeDeadlineIsAccepted(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "marker-now", testMarker))
	if !out.Launched || !out.Accepted || out.TimedOut || out.Err != nil {
		t.Fatalf("outcome = %+v, want launched+accepted, no timeout, no error", out)
	}
}

func TestRunMarkerWithCRLF(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "marker-crlf", testMarker))
	if !out.Accepted {
		t.Fatalf("CRLF-terminated marker not accepted: %+v", out)
	}
}

func TestRunMarkerMustBeWholeLine(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "marker-embedded", testMarker))
	if out.Accepted {
		t.Fatalf("marker inside a longer line was accepted: %+v", out)
	}
}

func TestRunMarkerAfterDeadlineIsNotAccepted(t *testing.T) {
	start := time.Now()
	out := Run(ctxFor(t, 300*time.Millisecond), helperCmd(testMarker, "marker-late", testMarker, "3000"))
	if out.Accepted {
		t.Fatalf("late marker accepted: %+v", out)
	}
	if !out.TimedOut {
		t.Errorf("TimedOut = false, want true: %+v", out)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("returned after %v, want about the 300ms deadline", d)
	}
}

func TestRunExitZeroWithoutMarkerIsNotAccepted(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "no-marker"))
	if !out.Launched || out.Accepted || out.ExitCode != 0 || out.Err != nil {
		t.Fatalf("outcome = %+v, want launched, exit 0, not accepted", out)
	}
}

func TestRunEmptyMarkerNeverAccepts(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd("", "marker-now", testMarker))
	if out.Accepted {
		t.Fatalf("accepted with empty marker: %+v", out)
	}
}

func TestRunNonZeroExitIsPostLaunchFailure(t *testing.T) {
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "exit", "3"))
	if !out.Launched || out.ExitCode != 3 || out.Err == nil || out.Accepted {
		t.Fatalf("outcome = %+v, want launched, exit 3, error, not accepted", out)
	}
}

func TestRunMissingBinaryIsNotLaunched(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "no-such-binary")
	for name, c := range map[string]Command{
		"bare name": {Name: "boopp-no-such-binary-xyz"},
		"abs path":  {Name: missingPath},
	} {
		t.Run(name, func(t *testing.T) {
			out := Run(ctxFor(t, 2*time.Second), c)
			if out.Launched || out.Accepted || out.Err == nil {
				t.Fatalf("outcome = %+v, want not launched with error", out)
			}
			if !errors.Is(out.Err, exec.ErrNotFound) && !errors.Is(out.Err, os.ErrNotExist) {
				t.Errorf("err = %v, want ErrNotFound or ErrNotExist", out.Err)
			}
		})
	}
}

func TestRunNotExecutableIsNotLaunched(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec permission bits do not apply")
	}
	p := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(p, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := Run(ctxFor(t, 2*time.Second), Command{Name: p})
	if out.Launched || out.Err == nil {
		t.Fatalf("outcome = %+v, want not launched with error", out)
	}
}

func TestRunArgvIsNeverInterpreted(t *testing.T) {
	dir := t.TempDir()
	pwned := filepath.Join(dir, "pwned")
	hostile := []string{
		"$(touch " + pwned + ")",
		"`touch " + pwned + "`",
		"; touch " + pwned,
		"& touch " + pwned,
		"| touch " + pwned,
		"%PATH% $HOME ~ *",
		`"quoted" 'single' \ backslash`,
		"-x",
		"--",
		"line1\nline2",
	}
	out := Run(ctxFor(t, 2*time.Second), helperCmd(testMarker, "echo-argv", hostile...))
	if out.Err != nil {
		t.Fatalf("run failed: %+v", out)
	}
	var want strings.Builder
	for _, h := range hostile {
		fmt.Fprintf(&want, "%q\n", h)
	}
	if out.Stdout != want.String() {
		t.Errorf("argv changed in transit.\n got: %q\nwant: %q", out.Stdout, want.String())
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Error("hostile argv was executed by a shell")
	}
}

// Command.Env overrides an inherited key, adds a new one, and nil Env
// inherits unchanged. The parent env is set with t.Setenv (restored on exit).
func TestRunEnvOverridesInherited(t *testing.T) {
	t.Setenv("BOOPP_TEST_INHERITED", "parent")
	t.Setenv("BOOPP_TEST_KEPT", "kept")
	get := func(env []string, key string) string {
		c := helperCmd("", "print-env", key)
		c.Env = env
		out := Run(ctxFor(t, 2*time.Second), c)
		if out.Err != nil {
			t.Fatalf("run failed: %+v", summary(out))
		}
		return strings.TrimSpace(out.Stdout)
	}
	env := []string{"BOOPP_TEST_INHERITED=override", "BOOPP_TEST_NEW=added=with=equals"}
	if got := get(env, "BOOPP_TEST_INHERITED"); got != "override" {
		t.Errorf("overridden key = %q, want %q", got, "override")
	}
	if got := get(env, "BOOPP_TEST_NEW"); got != "added=with=equals" {
		t.Errorf("added key = %q, want %q", got, "added=with=equals")
	}
	if got := get(env, "BOOPP_TEST_KEPT"); got != "kept" {
		t.Errorf("untouched key = %q, want %q", got, "kept")
	}
	if got := get(nil, "BOOPP_TEST_INHERITED"); got != "parent" {
		t.Errorf("nil Env key = %q, want %q", got, "parent")
	}
}

func TestRunStdinReachesChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses cat")
	}
	out := Run(ctxFor(t, 2*time.Second), Command{Name: "cat", Stdin: "hello\n"})
	if out.Stdout != "hello\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "hello\n")
	}
}

func TestRunCaptureIsBounded(t *testing.T) {
	for _, mode := range []string{"flood-stdout", "flood-stderr"} {
		t.Run(mode, func(t *testing.T) {
			start := time.Now()
			out := Run(ctxFor(t, 5*time.Second), helperCmd(testMarker, mode, testMarker))
			if !out.Overflowed {
				t.Errorf("Overflowed = false: %+v", summary(out))
			}
			if len(out.Stdout) > MaxCapture || len(out.Stderr) > MaxCapture {
				t.Errorf("capture sizes %d/%d exceed cap %d", len(out.Stdout), len(out.Stderr), MaxCapture)
			}
			if out.TimedOut {
				t.Errorf("overflow should stop the run before the deadline: %+v", summary(out))
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("flood took %v to stop", d)
			}
			if mode == "flood-stdout" && !out.Accepted {
				t.Error("marker printed before the flood was lost")
			}
		})
	}
}

// summary avoids dumping 16 KiB of captured output into a failure message.
func summary(o Outcome) string {
	return fmt.Sprintf("{Launched:%v Accepted:%v TimedOut:%v Overflowed:%v ExitCode:%d stdout:%dB stderr:%dB Err:%v}",
		o.Launched, o.Accepted, o.TimedOut, o.Overflowed, o.ExitCode, len(o.Stdout), len(o.Stderr), o.Err)
}

// A descendant that holds the pipes open must neither hang Run nor survive it.
func TestRunKillsDescendantHoldingPipes(t *testing.T) {
	tests := []struct {
		name     string
		leaderMs string // "0": leader exits at once and the descendant is orphaned
		skipWin  bool
	}{
		{"leader still running at deadline", "30000", false},
		{"leader exited, orphan holds pipes", "0", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipWin && runtime.GOOS == "windows" {
				t.Skip("orphans of an exited leader are not reachable by taskkill; WaitDelay still bounds Run")
			}
			sentinel := filepath.Join(t.TempDir(), "descendant-alive")
			start := time.Now()
			Run(ctxFor(t, 300*time.Millisecond),
				helperCmd(testMarker, "spawn", sentinel, "1500", tc.leaderMs))
			if d := time.Since(start); d > time.Second {
				t.Fatalf("Run took %v with a pipe-holding descendant", d)
			}
			time.Sleep(2 * time.Second) // the descendant would have written by now
			if _, err := os.Stat(sentinel); err == nil {
				t.Error("descendant survived Run")
			}
		})
	}
}

// With the real 2 s budget, a hung child plus a pipe-holding descendant must
// still return within about 2.2 s.
func TestRunBudgetWithPipeHoldingDescendant(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "descendant-alive")
	start := time.Now()
	out := Run(context.Background(), helperCmd(testMarker, "spawn", sentinel, "30000", "30000"))
	d := time.Since(start)
	t.Logf("returned after %v", d)
	if !out.TimedOut {
		t.Errorf("TimedOut = false: %+v", summary(out))
	}
	fmt.Printf("TestRunBudgetWithPipeHoldingDescendant elapsed: %v\n", d)
	if d > 2200*time.Millisecond {
		t.Errorf("Run took %v, want <= 2.2s", d)
	}
}
