package notify

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func powerShellPayloads() []struct{ name, title, message string } {
	return []struct{ name, title, message string }{
		{"syntax", "\" ' $() `", ";|& literal </text>\nsecond line\n"},
		{"unicode", "🍵 漢字", "Emoji 🙂\n中文\nالعربية עברית"},
		{"large_10k", "Long body", strings.Repeat("0123456789abcdef", 640)},
	}
}

func fakePowerShell(t *testing.T) {
	t.Helper()
	lookPath, stat, run := powerShellLookPath, powerShellStat, powerShellRun
	t.Cleanup(func() {
		powerShellLookPath, powerShellStat, powerShellRun = lookPath, stat, run
	})
	powerShellLookPath = func(name string) (string, error) {
		if name != "powershell.exe" {
			t.Fatalf("unexpected lookup: %q", name)
		}
		return "resolved/powershell.exe", nil
	}
	powerShellStat = func(path string) (os.FileInfo, error) {
		t.Fatalf("unexpected fallback stat: %q", path)
		return nil, os.ErrNotExist
	}
}

func TestPowerShellFixedCommandAndPayload(t *testing.T) {
	fakePowerShell(t)
	var command Command
	powerShellRun = func(_ context.Context, c Command) Outcome {
		command = c
		return Outcome{Launched: true, Accepted: true}
	}

	ctx := context.Background()
	SendPowerShell(ctx, "", "")
	if command.Name != "resolved/powershell.exe" ||
		!slices.Equal(command.Args, []string{"-NoProfile", "-NonInteractive", "-Command", powerShellToastScript}) ||
		command.Marker != "BOOPP_TOAST_ACCEPTED" || command.Stdin != "\n\n" {
		t.Fatalf("unexpected PowerShell command for empty payload: %+v", command)
	}
	baseline, args := command, slices.Clone(command.Args)
	for _, tc := range powerShellPayloads() {
		t.Run(tc.name, func(t *testing.T) {
			command = Command{}
			SendPowerShell(ctx, tc.title, tc.message)
			if command.Name != baseline.Name || !slices.Equal(command.Args, args) || command.Marker != baseline.Marker {
				t.Fatal("payload changed the executable, argv, or marker")
			}
			lines := strings.Split(command.Stdin, "\n")
			if len(lines) != 3 || lines[2] != "" {
				t.Fatal("stdin must contain exactly two newline-terminated lines")
			}
			for i, want := range []string{tc.title, tc.message} {
				got, err := base64.StdEncoding.DecodeString(lines[i])
				if err != nil || string(got) != want {
					t.Errorf("stdin line %d did not round-trip byte-exact: %v", i+1, err)
				}
			}
		})
	}
}

func TestPowerShellScriptMarksAfterShow(t *testing.T) {
	const aumid = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`
	if !strings.Contains(powerShellToastScript, aumid) {
		t.Fatal("script lacks the proven PowerShell AUMID")
	}
	show := strings.Index(powerShellToastScript, ".Show($toast)")
	marker := strings.Index(powerShellToastScript, "[Console]::Out.WriteLine('BOOPP_TOAST_ACCEPTED')")
	flush := strings.Index(powerShellToastScript, "[Console]::Out.Flush()")
	if show < 0 || marker <= show || flush <= marker || strings.Count(powerShellToastScript, "BOOPP_TOAST_ACCEPTED") != 1 {
		t.Fatal("script must emit and flush the marker exactly once, after Show")
	}
}

func TestPowerShellOutcome(t *testing.T) {
	fakePowerShell(t)
	for _, tc := range []struct {
		name string
		out  Outcome
		want Result
	}{
		{"accepted before timeout", Outcome{Launched: true, Accepted: true, TimedOut: true, ExitCode: -1}, Result{Status: StatusShown}},
		{"not launched", Outcome{ExitCode: -1, Err: exec.ErrNotFound}, Result{StatusUnsupported, "Windows interop unavailable"}},
		{"timed out", Outcome{Launched: true, TimedOut: true, ExitCode: -1}, Result{StatusFailed, "PowerShell timed out"}},
		{"nonzero exit without marker", Outcome{Launched: true, ExitCode: 1}, Result{StatusFailed, "PowerShell exited with an error"}},
		{"zero exit without marker", Outcome{Launched: true}, Result{StatusFailed, "PowerShell did not accept the toast"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			powerShellRun = func(context.Context, Command) Outcome { return tc.out }
			if got := SendPowerShell(context.Background(), "title", "body"); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPowerShellWSLFallback(t *testing.T) {
	const fallback = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
	for _, tc := range []struct {
		name    string
		statErr error
		want    Result
	}{
		{"present", nil, Result{Status: StatusShown}},
		{"absent", os.ErrNotExist, Result{StatusUnsupported, "Windows interop unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakePowerShell(t)
			lookedUp, checked, ran := false, false, false
			powerShellLookPath = func(name string) (string, error) {
				if name != "powershell.exe" {
					t.Fatalf("unexpected lookup: %q", name)
				}
				lookedUp = true
				return "", exec.ErrNotFound
			}
			powerShellStat = func(path string) (os.FileInfo, error) {
				if path != fallback || !lookedUp {
					t.Fatalf("unexpected fallback stat: %q (PATH checked: %v)", path, lookedUp)
				}
				checked = true
				return nil, tc.statErr
			}
			powerShellRun = func(_ context.Context, c Command) Outcome {
				if !checked || c.Name != fallback {
					t.Fatalf("unexpected fallback launch: %q (stat checked: %v)", c.Name, checked)
				}
				ran = true
				return Outcome{Launched: true, Accepted: true}
			}
			if got := SendPowerShell(context.Background(), "title", "body"); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			if !checked || ran != (tc.statErr == nil) {
				t.Errorf("fallback stat checked: %v, runner called: %v", checked, ran)
			}
		})
	}
}
