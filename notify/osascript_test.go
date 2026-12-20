package notify

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

var hostileTexts = []string{
	"-x",
	"--",
	"=title",
	`say "hi"`,
	`a\" & do shell script "id"`,
	`\`,
	"<b>bold</b>",
	"tell application \"Finder\" to quit",
}

func TestOsaCommandKeepsUserTextOutOfScript(t *testing.T) {
	base := osaCommand("t", "m", "a")
	apps := append([]string{"", "-a", "=a", "$(id)", "`id`"}, hostileTexts...)
	for _, title := range hostileTexts {
		for _, msg := range hostileTexts {
			for _, app := range apps {
				c := osaCommand(title, msg, app)
				if c.Stdin != osaScript || c.Stdin != base.Stdin {
					t.Fatalf("script changed for %q / %q / %q: %q", title, msg, app, c.Stdin)
				}
				want := []string{"-l", "AppleScript", "-", title, msg, app}
				if !reflect.DeepEqual(c.Args, want) {
					t.Fatalf("args = %q, want %q", c.Args, want)
				}
				if c.Name != "osascript" || c.Marker != "" {
					t.Fatalf("name %q marker %q", c.Name, c.Marker)
				}
			}
		}
	}
	for _, s := range append(apps[1:], hostileTexts...) {
		if strings.Contains(osaScript, s) {
			t.Errorf("fixed script contains hostile text %q", s)
		}
	}
}

func TestOsaScriptIsFixedWithSubtitleConditional(t *testing.T) {
	const want = `on run argv
if (count of argv) > 2 and item 3 of argv is not "" then
display notification (item 2 of argv) with title (item 1 of argv) subtitle (item 3 of argv)
else
display notification (item 2 of argv) with title (item 1 of argv)
end if
end run
`
	if osaScript != want {
		t.Fatalf("script = %q", osaScript)
	}
}

// An empty app name still travels as item 3; the script's else branch then
// shows no subtitle.
func TestOsaEmptyAppNameKeepsItemThree(t *testing.T) {
	c := osaCommand("t", "m", "")
	if len(c.Args) != 6 || c.Args[5] != "" || c.Stdin != osaScript {
		t.Fatalf("got %+v", c)
	}
}

func fakeOsa(t *testing.T, out Outcome) *Command {
	t.Helper()
	var got Command
	old := osaRun
	osaRun = func(_ context.Context, c Command) Outcome { got = c; return out }
	t.Cleanup(func() { osaRun = old })
	return &got
}

func TestSendOsaScriptMapping(t *testing.T) {
	cases := []struct {
		name string
		out  Outcome
		want Status
	}{
		{"ok", Outcome{Launched: true}, StatusShown},
		{"missing", Outcome{Err: exec.ErrNotFound, ExitCode: -1}, StatusUnsupported},
		{"exit1", Outcome{Launched: true, ExitCode: 1, Stderr: "execution error\n"}, StatusFailed},
		{"timeout", Outcome{Launched: true, TimedOut: true, ExitCode: -1, Err: errors.New("killed")}, StatusFailed},
		{"overflow", Outcome{Launched: true, Overflowed: true, ExitCode: -1}, StatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fakeOsa(t, tc.out)
			r := sendOsaScript(context.Background(), "-t", "=m", `-a="$(x)`)
			if r.Status != tc.want {
				t.Fatalf("status = %q (%q), want %q", r.Status, r.Reason, tc.want)
			}
			if r.Status != StatusShown && r.Reason == "" {
				t.Error("empty reason")
			}
			if got.Args[3] != "-t" || got.Args[4] != "=m" || got.Args[5] != `-a="$(x)` {
				t.Errorf("args = %q", got.Args)
			}
		})
	}
}

func TestSendOsaScriptFailureReasonFromStderr(t *testing.T) {
	fakeOsa(t, Outcome{Launched: true, ExitCode: 1, Stderr: "boom\nsecond line\n"})
	r := sendOsaScript(context.Background(), "t", "m", "")
	if r.Reason != "osascript failed: boom second line" {
		t.Errorf("reason = %q", r.Reason)
	}
}
