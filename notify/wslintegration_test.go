//go:build integration

package notify

import (
	"context"
	"encoding/csv"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const powerShellEchoScript = `$ErrorActionPreference = 'Stop'
[byte[]]$title = [Convert]::FromBase64String([Console]::In.ReadLine())
[byte[]]$message = [Convert]::FromBase64String([Console]::In.ReadLine())
[Console]::Out.WriteLine('BOOPP_ECHO_DECODED')
[Console]::Out.WriteLine($title.Length.ToString([Globalization.CultureInfo]::InvariantCulture))
[Console]::Out.Flush()
$stream = [Console]::OpenStandardOutput()
$stream.Write($title, 0, $title.Length)
$stream.Write($message, 0, $message.Length)
$stream.Flush()
`

func requireWSL(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || !isWSL(Inputs{ReadFile: os.ReadFile}) {
		t.Skip("requires WSL and Windows interop")
	}
}

func TestWSLPowerShellEcho(t *testing.T) {
	requireWSL(t)
	const marker = "BOOPP_ECHO_DECODED"
	for _, tc := range powerShellPayloads() {
		t.Run(tc.name, func(t *testing.T) {
			out := runPowerShell(context.Background(), powerShellEchoScript, marker, tc.title, tc.message)
			if !out.Accepted || out.Err != nil || out.ExitCode != 0 || out.TimedOut || out.Overflowed {
				t.Fatalf("PowerShell echo failed: launched=%t accepted=%t exit=%d timeout=%t overflow=%t err=%v stderr=%q",
					out.Launched, out.Accepted, out.ExitCode, out.TimedOut, out.Overflowed, out.Err, out.Stderr)
			}
			line, rest, foundMarker := strings.Cut(out.Stdout, "\n")
			header, body, foundSize := strings.Cut(rest, "\n")
			size, err := strconv.Atoi(strings.TrimSuffix(header, "\r"))
			if !foundMarker || strings.TrimSuffix(line, "\r") != marker || !foundSize ||
				err != nil || size < 0 || size > len(body) {
				t.Fatalf("invalid echo frame: marker=%q title size=%q body bytes=%d", line, header, len(body))
			}
			if body[:size] != tc.title || body[size:] != tc.message {
				t.Fatalf("echo differed byte-for-byte (title: %d bytes; message: %d bytes)", size, len(body)-size)
			}
		})
	}
}

func TestWSLPowerShellTimeoutLeavesNoOrphan(t *testing.T) {
	requireWSL(t)
	tasklist, err := exec.LookPath("tasklist.exe")
	if err != nil {
		tasklist = "/mnt/c/Windows/System32/tasklist.exe"
	}
	before := powerShellPIDs(t, tasklist)

	start := time.Now()
	out := runPowerShell(context.Background(), "Start-Sleep -Seconds 30", "", "", "")
	elapsed := time.Since(start)
	if !out.Launched || !out.TimedOut {
		t.Errorf("expected a running PowerShell to time out: %+v", out)
	}
	if elapsed > 2200*time.Millisecond {
		t.Errorf("timeout took %v, want at most 2.2 s", elapsed)
	}

	for pid := range powerShellPIDs(t, tasklist) {
		if _, existed := before[pid]; !existed {
			t.Errorf("new powershell.exe PID %d remains after timeout", pid)
		}
	}
}

func powerShellPIDs(t *testing.T, tasklist string) map[int]struct{} {
	t.Helper()
	out := Run(context.Background(), Command{
		Name: tasklist,
		Args: []string{"/FI", "IMAGENAME eq powershell.exe", "/FO", "CSV", "/NH"},
	})
	if !out.Launched || out.Err != nil || out.ExitCode != 0 || out.Overflowed {
		t.Fatalf("tasklist failed: %+v", out)
	}

	pids := make(map[int]struct{})
	if strings.TrimSpace(out.Stdout) == "INFO: No tasks are running which match the specified criteria." {
		return pids
	}
	reader := csv.NewReader(strings.NewReader(out.Stdout))
	reader.FieldsPerRecord = 5
	rows, err := reader.ReadAll()
	if err != nil || len(rows) == 0 {
		t.Fatalf("invalid tasklist CSV: %v, stdout=%q", err, out.Stdout)
	}
	for _, row := range rows {
		pid, err := strconv.Atoi(row[1])
		if !strings.EqualFold(row[0], "powershell.exe") || err != nil || pid <= 0 {
			t.Fatalf("invalid tasklist row: %q", row)
		}
		pids[pid] = struct{}{}
	}
	return pids
}
