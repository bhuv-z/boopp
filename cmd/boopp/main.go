// Command boopp shows a desktop notification and prints one JSON status line.
//
// Exit codes: 0 shown, 1 failed, 2 unsupported, 64 usage error.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/bhuv-z/boopp/notify"
)

const (
	exitShown       = 0
	exitFailed      = 1
	exitUnsupported = 2
	exitUsage       = 64
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}

// run executes the CLI and returns the process exit code. It never panics.
func run(args []string, stdout io.Writer) (code int) {
	defer func() {
		if recover() != nil {
			code = emit(stdout, notify.Result{Status: notify.StatusFailed, Reason: "internal error"})
		}
	}()

	fs := flag.NewFlagSet("boopp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	title := fs.String("title", "", "notification title (required)")
	message := fs.String("message", "", "notification message (required)")
	appName := fs.String("app-name", "", "application name")
	if err := fs.Parse(args); err != nil {
		return usage(stdout, "usage error: "+err.Error())
	}
	seen := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	if !seen["title"] {
		return usage(stdout, "missing --title")
	}
	if !seen["message"] {
		return usage(stdout, "missing --message")
	}
	if fs.NArg() > 0 {
		return usage(stdout, "unexpected argument")
	}

	return emit(stdout, notify.Send(context.Background(), *title, *message, *appName))
}

func usage(stdout io.Writer, reason string) int {
	emit(stdout, notify.Result{Status: notify.StatusFailed, Reason: reason})
	return exitUsage
}

// emit prints res as one JSON line and returns the matching exit code.
func emit(stdout io.Writer, res notify.Result) int {
	b, err := json.Marshal(res)
	if err != nil {
		b = []byte(`{"status":"failed","reason":"internal error"}`)
		res.Status = notify.StatusFailed
	}
	fmt.Fprintf(stdout, "%s\n", b)
	switch res.Status {
	case notify.StatusShown:
		return exitShown
	case notify.StatusUnsupported:
		return exitUnsupported
	}
	return exitFailed
}
