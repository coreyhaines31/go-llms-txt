package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	llmstxt "github.com/coreyhaines31/go-llms-txt"
)

func TestParseArgs(t *testing.T) {
	cmd := parseArgs([]string{"--json", "--check-links", "--timeout", "3", "https://x.test"})
	if cmd.usageError != "" || !cmd.json || !cmd.opts.CheckLinks || cmd.opts.Strict || cmd.opts.Timeout != 3*time.Second || cmd.opts.Target != "https://x.test" {
		t.Errorf("got %+v", cmd)
	}
	cmd = parseArgs([]string{"--timeout=20", "llms.txt", "--strict"})
	if cmd.usageError != "" || cmd.opts.Timeout != 20*time.Second || !cmd.opts.Strict || cmd.opts.Target != "llms.txt" {
		t.Errorf("got %+v", cmd)
	}
	if cmd := parseArgs([]string{"x"}); cmd.opts.Timeout != llmstxt.DefaultTimeout || cmd.json {
		t.Errorf("defaults = %+v", cmd)
	}
	if !parseArgs([]string{"x", "-h"}).help || !parseArgs([]string{"--help"}).help || !parseArgs([]string{"--version", "x"}).version {
		t.Error("help or version not recognised")
	}
	usage := map[string][]string{
		"missing a site URL or file":                   []string{},
		"give one site URL or file, not several":       {"a", "b"},
		"unknown option --nope":                        {"--nope", "a"},
		"unknown option -":                             {"-"},
		`--timeout needs a number of seconds, got "x"`: {"--timeout", "x", "a"},
		`--timeout needs a number of seconds, got ""`:  {"--timeout=", "a"},
		"--timeout must be between 1 and 600 seconds":  {"--timeout", "0", "a"},
		"--timeout needs a number of seconds":          {"a", "--timeout"},
	}
	for want, args := range usage {
		if got := parseArgs(args).usageError; got != want {
			t.Errorf("parseArgs(%q) error = %q, want %q", args, got, want)
		}
	}
	for _, v := range []string{"601", "99999999999999999999999"} {
		if got := parseArgs([]string{"--timeout", v, "a"}).usageError; got != "--timeout must be between 1 and 600 seconds" {
			t.Errorf("--timeout %s: error = %q", v, got)
		}
	}
	if got := parseArgs([]string{"--timeout", "600", "a"}); got.usageError != "" || got.opts.Timeout != 600*time.Second {
		t.Errorf("--timeout 600 = %+v", got)
	}
}

func runCLI(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunExitStatusAndOutput(t *testing.T) {
	code, out, errOut := runCLI("../../testdata/valid.txt")
	if code != 0 || !strings.HasSuffix(out, "Result: PASS (0 errors, 0 warnings)\n") || errOut != "" {
		t.Errorf("valid: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("../../testdata/no_title.txt"); code != 1 || !strings.Contains(out, "missing_title") {
		t.Errorf("no title: code %d, stdout %q", code, out)
	}
	if code, out, _ := runCLI("../../testdata/does_not_exist.txt"); code != 1 || !strings.Contains(out, "missing_file") {
		t.Errorf("missing: code %d, stdout %q", code, out)
	}
	code, out, errOut = runCLI("--bogus")
	if code != 2 || out != "" || !strings.HasPrefix(errOut, "llms-txt-check: unknown option --bogus\nUsage: llms-txt-check") {
		t.Errorf("usage error: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("--help"); code != 0 || out != usage {
		t.Errorf("help: code %d, stdout %q", code, out)
	}
	if code, out, _ := runCLI("--version"); code != 0 || out != "llms-txt-check "+llmstxt.Version+"\n" {
		t.Errorf("version: code %d, stdout %q", code, out)
	}
}

func TestRunStrictAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# Local\n\n> Served on loopback.\n\n## Docs\n\n- [Start](/start.md)\n- [Gone](gone.md)\n"))
		case "/start.md":
			_, _ = w.Write([]byte("# Start\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	code, out, _ := runCLI("--json", "--check-links", "--timeout=5", srv.URL)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	var rep llmstxt.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if rep.Kind != "url" || rep.URL != srv.URL+"/llms.txt" || rep.Summary != "Served on loopback." || !rep.LinksChecked || len(rep.LinkChecks) != 2 {
		t.Errorf("report = %+v", rep)
	}
	if rep.LinkChecks[0].URL != srv.URL+"/start.md" || !rep.LinkChecks[0].OK || rep.LinkChecks[1].Status != 404 || rep.Issues[0].Code != "broken_link" || rep.Issues[0].Line != 8 {
		t.Errorf("link checks = %+v, issues = %+v", rep.LinkChecks, rep.Issues)
	}

	// Without --check-links the file passes; --strict turns its warning into a failure.
	if code, _, _ := runCLI("../../testdata/valid.txt", "--strict"); code != 0 {
		t.Errorf("strict on a clean file: code = %d", code)
	}
	if code, out, _ := runCLI("--strict", "../../testdata/site/start.md"); code != 1 || !strings.Contains(out, "no_sections") {
		t.Errorf("strict with a warning: code = %d\n%s", code, out)
	}
	if code, _, _ := runCLI("../../testdata/site/start.md"); code != 0 {
		t.Errorf("warning without strict: code = %d", code)
	}
}
