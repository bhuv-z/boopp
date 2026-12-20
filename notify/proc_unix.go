//go:build unix

package notify

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureProc puts the child in its own process group so the whole group
// can be killed.
func configureProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree kills the child's process group (the child and its descendants
// that stayed in the group).
func killTree(p *os.Process) error {
	err := syscall.Kill(-p.Pid, syscall.SIGKILL)
	if err == nil || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	// Group kill failed: at least kill the leader.
	if kerr := p.Kill(); kerr != nil && !errors.Is(kerr, os.ErrProcessDone) {
		return kerr
	}
	return nil
}

// reapOrphans kills descendants left in the child's group after the child
// itself exited. Safe here: callers use it only when pipes are still held
// open, which means group members are alive and keep the group id reserved.
func reapOrphans(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
}
