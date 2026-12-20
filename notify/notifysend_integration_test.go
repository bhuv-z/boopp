//go:build integration

package notify

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A private bus must print its address within this startup budget.
const busStartupTimeout = 5 * time.Second

func stopBus(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// startBus starts cmd and reads its address. The caller owns cleanup only on success.
func startBus(cmd *exec.Cmd, timeout time.Duration) (string, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}

	type reply struct {
		addr string
		err  error
	}
	read := make(chan reply)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		read <- reply{strings.TrimSpace(line), err}
	}()
	select {
	case r := <-read:
		if r.err != nil {
			stopBus(cmd)
			return "", fmt.Errorf("reading bus address: %w", r.err)
		}
		if r.addr == "" {
			stopBus(cmd)
			return "", errors.New("empty bus address")
		}
		return r.addr, nil
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		// Close the reader even if another process inherited the write end.
		_ = stdout.Close()
		<-read
		_ = cmd.Wait()
		return "", fmt.Errorf("waiting for bus address after %v: %w", timeout, context.DeadlineExceeded)
	}
}

func TestStartBusSilentHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("silent daemon fixture needs POSIX sh")
	}
	daemon := filepath.Join(t.TempDir(), "dbus-daemon")
	if err := os.WriteFile(daemon, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Independent backstop keeps this test bounded if startBus loses its timeout.
	ctx := ctxFor(t, 2*time.Second)
	cmd := exec.CommandContext(ctx, "/bin/sh", daemon)
	start := time.Now()
	addr, err := startBus(cmd, 100*time.Millisecond)
	elapsed := time.Since(start)
	if addr != "" || !errors.Is(err, context.DeadlineExceeded) || elapsed > time.Second {
		t.Errorf("got address %q, error %v after %v; want startup timeout within 1s", addr, err, elapsed)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.Success() {
		t.Fatal("silent daemon was not killed and reaped")
	}
	t.Logf("silent daemon reaped after %v", elapsed)
}

// liveBus starts a private dbus-daemon with no service directories and no
// notification owner, and leaves PATH holding only dbus-send, so notify-send
// is truly absent. It returns the bus address.
func liveBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not on PATH")
	}
	send, err := exec.LookPath("dbus-send")
	if err != nil {
		t.Skip("dbus-send not on PATH")
	}
	dir, err := os.MkdirTemp("/tmp", "boopp-bus-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	cfg := filepath.Join(dir, "bus.conf")
	conf := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s/boopp-test-bus</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*"/>
    <allow own="*"/>
    <allow receive_sender="*"/>
  </policy>
</busconfig>
`, dir)
	if err := os.WriteFile(cfg, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(daemon, "--config-file="+cfg, "--nofork", "--nopidfile", "--print-address")
	addr, err := startBus(cmd, busStartupTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopBus(cmd) })

	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(send, filepath.Join(bin, "dbus-send")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return addr
}

// TestNotifySendServiceAbsenceLive runs the real query path against a live bus
// with no notification owner and no activatable services. notify-send is not
// on PATH, so "no notification service" can only come from the query result,
// not from the missing-binary path ("notify-send not installed").
func TestNotifySendServiceAbsenceLive(t *testing.T) {
	addr := liveBus(t)
	start := time.Now()
	r := sendNotifySend(context.Background(), "title", "message", "app", addr)
	elapsed := time.Since(start)
	if r.Status != StatusUnsupported || r.Reason != "no notification service" {
		t.Fatalf("got %+v, want unsupported \"no notification service\"", r)
	}
	if elapsed > 2200*time.Millisecond {
		t.Errorf("took %v, want <= 2.2s", elapsed)
	}
}

// Negative control: with the query replies broken, recognition fails, the
// fallback runs notify-send, and its absence gives the other reason. A broken
// parser therefore turns the positive test red.
func TestNotifySendServiceAbsenceLiveNegativeControl(t *testing.T) {
	addr := liveBus(t)
	old := nsRun
	t.Cleanup(func() { nsRun = old })
	nsRun = func(ctx context.Context, c Command) Outcome {
		if c.Name == "dbus-send" {
			return Outcome{Launched: true, Stdout: "garbage\n"}
		}
		return Run(ctx, c)
	}
	r := sendNotifySend(context.Background(), "title", "message", "app", addr)
	if r.Status != StatusUnsupported || r.Reason != "notify-send not installed" {
		t.Fatalf("got %+v, want unsupported \"notify-send not installed\"", r)
	}
}
