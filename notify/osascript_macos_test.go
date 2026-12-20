//go:build darwin

package notify

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// This test runs only on a macOS machine (the CI macOS runner). It proves that
// osascript hands option-like title/message to "on run argv" unchanged. It uses
// the same "-" stdin form as sendOsaScript, but a script that returns the
// values instead of showing a notification, so no permission is needed.
func TestOsascriptArgvRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("osascript not found")
	}
	const echo = "on run argv\nreturn (item 1 of argv) & \"|\" & (item 2 of argv) & \"|\" & (item 3 of argv)\nend run\n"
	cases := [][3]string{
		{"-x", "=y", "app"},
		{"--", "-e", "-app"},
		{"=t", `say "hi" \ <b>`, `=a"b'c`},
		{"-l", "-s o", "-l"},
		{"t", "m", "--"},
	}
	for _, c := range cases {
		out := Run(context.Background(), Command{
			Name:  "osascript",
			Args:  []string{"-l", "AppleScript", "-", c[0], c[1], c[2]},
			Stdin: echo,
		})
		if !out.Launched || out.ExitCode != 0 {
			t.Fatalf("%q: launched=%v exit=%d stderr=%q", c, out.Launched, out.ExitCode, out.Stderr)
		}
		if got := strings.TrimSuffix(out.Stdout, "\n"); got != c[0]+"|"+c[1]+"|"+c[2] {
			t.Errorf("%q: osascript returned %q", c, got)
		}
	}
}
