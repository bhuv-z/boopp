//go:build windows

package notify

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// taskkillWait bounds how long killTree waits for taskkill, so the whole
// kill path stays inside the waitDelay budget.
const taskkillWait = 100 * time.Millisecond

// configureProc is a no-op on Windows: job objects and creation flags are not
// used (see docs/research/packaging.md section 4).
func configureProc(cmd *exec.Cmd) {}

// taskkillPath returns the System32 taskkill.exe path without a PATH lookup.
func taskkillPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "taskkill.exe")
}

// killTree ends the child and its descendants with taskkill /T /F, then makes
// sure the leader itself is dead. The PID is an integer argv element.
func killTree(p *os.Process) error {
	// False positive: path is taskkill from SystemRoot, PID an integer; no shell; no user text.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	c := exec.Command(taskkillPath(), "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	if err := c.Start(); err == nil {
		done := make(chan struct{})
		go func() {
			_ = c.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(taskkillWait):
		}
	}
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// reapOrphans does nothing on Windows: once the leader exited its PID may be
// reused, so taskkill by PID would be unsafe. exec's WaitDelay still bounds
// the wait.
func reapOrphans(p *os.Process) {}
