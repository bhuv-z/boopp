package notify

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
)

const powerShellToastScript = `$ErrorActionPreference = 'Stop'
[byte[]]$title = [Convert]::FromBase64String([Console]::In.ReadLine())
[byte[]]$message = [Convert]::FromBase64String([Console]::In.ReadLine())
$null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType=WindowsRuntime]
$null = [Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType=WindowsRuntime]
$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent('ToastText02')
$nodes = $xml.GetElementsByTagName('text')
$null = $nodes.Item(0).AppendChild($xml.CreateTextNode([Text.Encoding]::UTF8.GetString($title)))
$null = $nodes.Item(1).AppendChild($xml.CreateTextNode([Text.Encoding]::UTF8.GetString($message)))
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
$aumid = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($aumid).Show($toast)
[Console]::Out.WriteLine('BOOPP_TOAST_ACCEPTED')
[Console]::Out.Flush()
`

const (
	powerShellToastMarker = "BOOPP_TOAST_ACCEPTED"
	powerShellWSLFallback = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
)

var (
	powerShellRun      = Run
	powerShellLookPath = exec.LookPath
	powerShellStat     = os.Stat
)

// SendPowerShell sends a toast using a sanitised title and message.
// Windows and WSL ignore app names: toasts use PowerShell's own AUMID.
func SendPowerShell(ctx context.Context, title, message string) Result {
	out := runPowerShell(ctx, powerShellToastScript, powerShellToastMarker, title, message)
	switch {
	case out.Accepted:
		return Result{Status: StatusShown}
	case !out.Launched:
		return Result{Status: StatusUnsupported, Reason: "Windows interop unavailable"}
	case out.TimedOut:
		return Result{Status: StatusFailed, Reason: "PowerShell timed out"}
	case out.ExitCode != 0:
		return Result{Status: StatusFailed, Reason: "PowerShell exited with an error"}
	default:
		return Result{Status: StatusFailed, Reason: "PowerShell did not accept the toast"}
	}
}

// runPowerShell keeps caller text on stdin; script must be a fixed command.
func runPowerShell(ctx context.Context, script, marker, title, message string) Outcome {
	name, err := powerShellLookPath("powershell.exe")
	if err != nil {
		if _, err := powerShellStat(powerShellWSLFallback); err != nil {
			return Outcome{ExitCode: -1, Err: err}
		}
		name = powerShellWSLFallback
	}
	return powerShellRun(ctx, Command{
		Name:   name,
		Args:   []string{"-NoProfile", "-NonInteractive", "-Command", script},
		Stdin:  base64.StdEncoding.EncodeToString([]byte(title)) + "\n" + base64.StdEncoding.EncodeToString([]byte(message)) + "\n",
		Marker: marker,
	})
}
