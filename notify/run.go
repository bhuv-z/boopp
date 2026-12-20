package notify

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTimeout is the overall budget for one Run. A shorter deadline on
	// the caller's context wins.
	DefaultTimeout = 2 * time.Second
	// MaxCapture caps the bytes kept from each of stdout and stderr. Output
	// beyond it kills the child.
	MaxCapture = 16 << 10
	// waitDelay bounds Wait after the child is killed or exits while a
	// descendant still holds a pipe. DefaultTimeout + waitDelay (+ the
	// Windows taskkill wait) stays at about 2.2 s.
	waitDelay = 100 * time.Millisecond
)

// Command describes one subprocess run. User text must only appear in Args or
// Stdin, never in Name and never in a shell string: Run never uses a shell.
type Command struct {
	Name string   // executable, looked up via PATH if it has no separator
	Args []string // argv after Name
	// Stdin is sent to the child's stdin. Empty means no input.
	Stdin string
	// Marker is a line the child prints on stdout to prove the OS accepted the
	// request. A line is the marker followed by "\n" or "\r\n". Exit code 0
	// never proves acceptance. Empty Marker means nothing is ever accepted.
	Marker string
	// Env entries are KEY=VALUE and override or add to the inherited
	// environment: Run starts from os.Environ(), drops every entry whose key
	// (the text before the first "=") matches a key in Env, then appends Env.
	// Nil Env inherits the environment unchanged.
	Env []string
}

// childEnv builds the child environment for override entries env.
func childEnv(env []string) []string {
	keys := make(map[string]bool, len(env))
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		keys[k] = true
	}
	var out []string
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); !keys[k] {
			out = append(out, e)
		}
	}
	return append(out, env...)
}

// Outcome is what Run observed.
type Outcome struct {
	// Launched is false when the process could not start: binary not found,
	// permission denied, bad executable format. Err then holds the cause
	// (errors.Is(err, exec.ErrNotFound) works). It is true for every failure
	// after launch.
	Launched bool
	// Accepted is true only if the marker line arrived before the deadline.
	Accepted bool
	// TimedOut is true if the deadline ended the run.
	TimedOut bool
	// Overflowed is true if stdout or stderr exceeded MaxCapture and the
	// child was killed for it.
	Overflowed bool
	// ExitCode is the exit status, or -1 if killed or never started.
	ExitCode int
	// Stdout and Stderr hold at most MaxCapture bytes each.
	Stdout, Stderr string
	// Err is the start or wait error, if any.
	Err error
}

// Run starts c via argv, waits for it within DefaultTimeout (or ctx's earlier
// deadline), and reports what happened. On timeout or capture overflow the
// child and its descendants are killed, and Run returns even if a descendant
// keeps a pipe open.
func Run(ctx context.Context, c Command) Outcome {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()

	// False positive: Name is a fixed executable name from backend constants; user text only reaches Args/Stdin; no shell.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	configureProc(cmd)
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = waitDelay
	if c.Env != nil {
		cmd.Env = childEnv(c.Env)
	}
	if c.Stdin != "" {
		cmd.Stdin = strings.NewReader(c.Stdin)
	}

	out := &capture{marker: []byte(c.Marker), ctx: ctx, kill: cancel, scan: c.Marker != ""}
	errCap := &capture{ctx: ctx, kill: cancel}
	cmd.Stdout = out
	cmd.Stderr = errCap

	if err := cmd.Start(); err != nil {
		return Outcome{ExitCode: -1, Err: err}
	}
	werr := cmd.Wait()
	if errors.Is(werr, exec.ErrWaitDelay) {
		reapOrphans(cmd.Process)
	}

	res := Outcome{
		Launched:   true,
		TimedOut:   errors.Is(ctx.Err(), context.DeadlineExceeded),
		ExitCode:   cmd.ProcessState.ExitCode(),
		Err:        werr,
		Accepted:   out.accepted(),
		Overflowed: out.overflowed() || errCap.overflowed(),
	}
	res.Stdout = out.String()
	res.Stderr = errCap.String()
	return res
}

// capture is a bounded io.Writer. It keeps at most MaxCapture bytes, kills the
// run on overflow, and (for stdout) watches for the marker line.
type capture struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	over bool

	ctx  context.Context
	kill context.CancelFunc

	scan   bool
	marker []byte
	line   []byte // current partial line, at most len(marker)+1 bytes
	skip   bool   // current line is too long to be the marker
	found  bool
}

// Write never fails and never blocks the child, so a flooding child is drained
// until the kill takes effect.
func (w *capture) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	// Scan first: the marker may share a chunk with output that overflows.
	if w.scan {
		w.feed(p)
	}
	if room := MaxCapture - w.buf.Len(); len(p) <= room {
		w.buf.Write(p)
	} else {
		w.buf.Write(p[:room])
		if !w.over {
			w.over = true
			w.kill()
		}
	}
	return len(p), nil
}

// feed scans p for a marker line. Memory stays bounded: a line longer than the
// marker plus its "\r" cannot match and is skipped.
func (w *capture) feed(p []byte) {
	for _, b := range p {
		if b == '\n' {
			if !w.skip && !w.found && w.ctx.Err() == nil &&
				bytes.Equal(bytes.TrimSuffix(w.line, []byte("\r")), w.marker) {
				w.found = true
			}
			w.line = w.line[:0]
			w.skip = false
			continue
		}
		if w.skip {
			continue
		}
		if len(w.line) > len(w.marker) {
			w.skip = true
			continue
		}
		w.line = append(w.line, b)
	}
}

func (w *capture) accepted() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.found
}

func (w *capture) overflowed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.over
}

func (w *capture) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}
