// Command llms-txt-check checks a site's /llms.txt or a local llms.txt file.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	llmstxt "github.com/coreyhaines31/go-llms-txt"
)

const usage = `Usage: llms-txt-check [options] <site-url | file>

Checks a site's /llms.txt (or a local llms.txt file) for the usual shape:
an H1 title, an optional > summary, and ## sections of markdown links.

Options:
  --check-links     Fetch every linked URL and report the ones that fail
  --json            Print the report as JSON
  --strict          Exit non-zero on warnings too
  --timeout <secs>  Per-request timeout in seconds (default 10)
  -h, --help        Show this help
  --version         Show the version

Exit status: 0 when the file passes, 1 when it is missing or has problems,
2 for a usage error.
`

// command is what the command line asked for.
type command struct {
	help, version bool
	usageError    string // set for a usage error
	opts          llmstxt.Options
	json          bool
}

// parseArgs parses command-line arguments, without the program name.
func parseArgs(args []string) command {
	cmd := command{opts: llmstxt.Options{Timeout: llmstxt.DefaultTimeout}}
	bad := func(format string, a ...any) command { return command{usageError: fmt.Sprintf(format, a...)} }
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			return command{help: true}
		case a == "--version":
			return command{version: true}
		case a == "--json":
			cmd.json = true
		case a == "--check-links":
			cmd.opts.CheckLinks = true
		case a == "--strict":
			cmd.opts.Strict = true
		case a == "--timeout" || strings.HasPrefix(a, "--timeout="):
			value, inline := strings.CutPrefix(a, "--timeout=")
			if !inline {
				if i+1 >= len(args) {
					return bad("--timeout needs a number of seconds")
				}
				i++
				value = args[i]
			}
			secs, err := strconv.ParseUint(value, 10, 64)
			if errors.Is(err, strconv.ErrRange) || err == nil && (secs == 0 || secs > 600) {
				return bad("--timeout must be between 1 and 600 seconds")
			}
			if err != nil {
				return bad("--timeout needs a number of seconds, got \"%s\"", value)
			}
			cmd.opts.Timeout = time.Duration(secs) * time.Second
		case strings.HasPrefix(a, "-"):
			return bad("unknown option %s", a)
		case cmd.opts.Target != "":
			return bad("give one site URL or file, not several")
		default:
			cmd.opts.Target = a
		}
	}
	if cmd.opts.Target == "" {
		return bad("missing a site URL or file")
	}
	return cmd
}

// run parses args, runs the check, prints the report, and returns the exit status.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cmd := parseArgs(args)
	switch {
	case cmd.help:
		fmt.Fprint(stdout, usage)
		return 0
	case cmd.version:
		fmt.Fprintf(stdout, "llms-txt-check %s\n", llmstxt.Version)
		return 0
	case cmd.usageError != "":
		fmt.Fprintf(stderr, "llms-txt-check: %s\n%s", cmd.usageError, usage)
		return 2
	}
	rep := llmstxt.Check(ctx, cmd.opts)
	if cmd.json {
		if err := rep.WriteJSON(stdout); err != nil {
			fmt.Fprintf(stderr, "llms-txt-check: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprint(stdout, rep.Text())
	}
	return rep.ExitCode()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
