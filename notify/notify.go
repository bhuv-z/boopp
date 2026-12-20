package notify

import (
	"context"
	"os"
	"runtime"
)

// Backend hooks. Production values are the real backends; tests replace them.
var (
	detectPlatform   = Detect
	sendPowerShell   = SendPowerShell
	sendOsaScriptFn  = sendOsaScript
	sendNotifySendFn = sendNotifySend
)

// Send shows a desktop notification and reports what happened.
//
// It sanitises title, message and appName, rejects a blank title, detects the
// platform and calls the matching backend. A panic anywhere inside is
// recovered and reported as StatusFailed.
//
// Send makes no network connections and writes no files. Its only direct
// filesystem access is the read of /proc/sys/kernel/osrelease inside Detect.
// The 2 s budget is enforced by the backends through Run; ctx may only
// shorten it.
func Send(ctx context.Context, title, message, appName string) (res Result) {
	defer func() {
		if recover() != nil {
			res = Result{Status: StatusFailed, Reason: "internal error"}
		}
	}()

	title = Sanitize(title, TitleLimit)
	message = Sanitize(message, MessageLimit)
	appName = Sanitize(appName, AppNameLimit)

	if IsBlank(title) {
		return Result{Status: StatusFailed, Reason: "empty title"}
	}

	target, busAddr, detected := detectPlatform(Inputs{
		GOOS:      runtime.GOOS,
		LookupEnv: os.LookupEnv,
		ReadFile:  os.ReadFile,
	})
	switch target {
	case TargetWSL, TargetWindows:
		return sendPowerShell(ctx, title, message)
	case TargetMacOS:
		return sendOsaScriptFn(ctx, title, message, appName)
	case TargetLinux:
		return sendNotifySendFn(ctx, title, message, appName, busAddr)
	}
	if detected.Status == "" {
		return Result{Status: StatusUnsupported, Reason: "unsupported environment"}
	}
	return detected
}
