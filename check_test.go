package llmstxt

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// countingTransport fails every request and counts how many were tried.
type countingTransport struct{ n atomic.Int64 }

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.n.Add(1)
	return nil, errors.New("no network in this test")
}

// checkFile checks a fixture on disk with a client that fails any request.
func checkFile(t *testing.T, path string, opts Options) Report {
	t.Helper()
	tr := &countingTransport{}
	opts.Target = path
	opts.Client = &http.Client{Transport: tr}
	rep := Check(context.Background(), opts)
	if n := tr.n.Load(); n != 0 {
		t.Errorf("checking %s made %d requests, want 0", path, n)
	}
	return rep
}

func writeFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "llms.txt")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckValidFile(t *testing.T) {
	rep := checkFile(t, "testdata/valid.txt", Options{})
	if !rep.OK || len(rep.Issues) != 0 || rep.ExitCode() != 0 {
		t.Fatalf("ok = %v, issues = %v", rep.OK, rep.Issues)
	}
	if rep.Kind != "file" || rep.Title != "Acme Widgets" || !strings.HasPrefix(rep.Summary, "Acme Widgets makes small, fast widgets.") {
		t.Errorf("kind = %q, title = %q, summary = %q", rep.Kind, rep.Title, rep.Summary)
	}
	wantSections := []Section{{"Docs", 7, 2}, {"Examples", 12, 1}, {"Optional", 16, 1}}
	if !slices.Equal(rep.Sections, wantSections) {
		t.Errorf("sections = %v, want %v", rep.Sections, wantSections)
	}
	if len(rep.Links) != 4 {
		t.Fatalf("links = %v", rep.Links)
	}
	if rep.Links[0].Notes != "Install and run your first widget" {
		t.Errorf("notes = %q", rep.Links[0].Notes)
	}
	if rep.Links[1].Section != "Docs" || rep.Links[1].Line != 10 {
		t.Errorf("second link = %+v", rep.Links[1])
	}
}

func TestCheckFileWithoutTitleFails(t *testing.T) {
	rep := checkFile(t, "testdata/no_title.txt", Options{})
	if rep.OK || rep.ExitCode() != 1 {
		t.Errorf("ok = %v, exit = %d", rep.OK, rep.ExitCode())
	}
	if got, want := codesOf(rep.Issues), []string{"summary_before_title", "missing_title"}; !slices.Equal(got, want) {
		t.Errorf("codes = %v, want %v", got, want)
	}
}

func TestCheckReportsBadLinksWithLines(t *testing.T) {
	rep := checkFile(t, "testdata/bad_links.txt", Options{})
	want := []string{"not_markdown_link", "not_markdown_link", "empty_link_url", "not_markdown_link", "empty_section"}
	if got := codesOf(rep.Issues); !slices.Equal(got, want) {
		t.Fatalf("codes = %v, want %v", got, want)
	}
	if rep.OK || rep.Errors != 4 || rep.Warnings != 1 {
		t.Errorf("ok = %v, errors = %d, warnings = %d", rep.OK, rep.Errors, rep.Warnings)
	}
	for i, line := range []int{8, 9, 10, 11, 13} {
		if rep.Issues[i].Line != line {
			t.Errorf("issue %d line = %d, want %d", i, rep.Issues[i].Line, line)
		}
	}
	if !strings.Contains(rep.Issues[0].Message, "[name](url)") {
		t.Errorf("first message = %q", rep.Issues[0].Message)
	}
	if strings.Contains(rep.Issues[1].Message, "[name](url)") {
		t.Errorf("an item without a URL should get no wrap hint: %q", rep.Issues[1].Message)
	}
}

func TestCheckMissingEmptyBinaryAndHTMLFilesFail(t *testing.T) {
	big := writeFile(t, "# T\n"+strings.Repeat("x", MaxFileBytes))
	cases := map[string]string{
		"testdata/does_not_exist.txt": "missing_file",
		"testdata/empty.txt":          "empty_file",
		"testdata/binary.txt":         "not_text",
		"testdata/html.txt":           "html_not_markdown",
		"testdata":                    "read_failed",
		big:                           "too_large",
	}
	for path, code := range cases {
		rep := checkFile(t, path, Options{})
		if got := codesOf(rep.Issues); !slices.Equal(got, []string{code}) {
			t.Errorf("%s: codes = %v, want [%s]", path, got, code)
		}
		if rep.ExitCode() != 1 {
			t.Errorf("%s: exit = %d, want 1", path, rep.ExitCode())
		}
	}
}

func TestInspectTextChecksContentType(t *testing.T) {
	body := []byte("# T\n")
	for _, ct := range []string{"text/plain", "text/plain; charset=utf-8", "text/markdown", "TEXT/PLAIN", "text/x-markdown"} {
		if _, issues, ok := InspectText(body, ct, true); !ok || len(issues) != 0 {
			t.Errorf("%q: ok = %v, issues = %v", ct, ok, issues)
		}
	}
	if _, issues, ok := InspectText(body, "text/html; charset=utf-8", true); ok || !slices.Equal(codesOf(issues), []string{"html_not_markdown"}) {
		t.Errorf("text/html: ok = %v, issues = %v", ok, issues)
	}
	if _, issues, ok := InspectText(body, "", true); !ok || !slices.Equal(codesOf(issues), []string{"no_content_type"}) {
		t.Errorf("no content type: ok = %v, issues = %v", ok, issues)
	}
	if _, issues, ok := InspectText(body, "application/json", true); !ok || !slices.Equal(codesOf(issues), []string{"content_type"}) {
		t.Errorf("application/json: ok = %v, issues = %v", ok, issues)
	}
	// A local file has no content type to check.
	if _, issues, ok := InspectText(body, "", false); !ok || len(issues) != 0 {
		t.Errorf("local file: ok = %v, issues = %v", ok, issues)
	}
	if _, issues, ok := InspectText([]byte("# T\n\xff\xfe"), "", false); ok || !slices.Equal(codesOf(issues), []string{"not_text"}) {
		t.Errorf("invalid UTF-8: ok = %v, issues = %v", ok, issues)
	}
	if _, issues, ok := InspectText([]byte("\n  <HTML lang=en>"), "text/plain", true); ok || !slices.Equal(codesOf(issues), []string{"html_not_markdown"}) {
		t.Errorf("HTML body: ok = %v, issues = %v", ok, issues)
	}
}

func TestInspectTextDropsByteOrderMark(t *testing.T) {
	text, issues, ok := InspectText([]byte("\ufeff# T\n## Docs\n- [a](https://x.test/a)\n"), "", false)
	if !ok || len(issues) != 0 || Parse(text).Title != "T" || len(Parse(text).Issues) != 0 {
		t.Errorf("ok = %v, issues = %v, text = %q", ok, issues, text)
	}
}

func TestLLMSURL(t *testing.T) {
	cases := map[string]string{
		"https://x.test":               "https://x.test/llms.txt",
		"https://x.test/":              "https://x.test/llms.txt",
		"https://x.test/docs":          "https://x.test/docs/llms.txt",
		"https://x.test/docs/?a=1#top": "https://x.test/docs/llms.txt",
		"https://x.test/llms-full.txt": "https://x.test/llms-full.txt",
		"http://127.0.0.1:8080":        "http://127.0.0.1:8080/llms.txt",
		"https://x.test/a%20b/":        "https://x.test/a%20b/llms.txt",
	}
	for in, want := range cases {
		if got, err := LLMSURL(in); err != nil || got != want {
			t.Errorf("LLMSURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"https://", "http://:80/", "https://x.test/%zz"} {
		if got, err := LLMSURL(in); err == nil {
			t.Errorf("LLMSURL(%q) = %q; want an error", in, got)
		}
	}
}

func TestCheckBadURL(t *testing.T) {
	rep := checkFile(t, "https://", Options{})
	if got := codesOf(rep.Issues); !slices.Equal(got, []string{"bad_url"}) || rep.Kind != "url" {
		t.Errorf("kind = %q, codes = %v", rep.Kind, got)
	}
}

func TestLinkTarget(t *testing.T) {
	cases := []struct {
		base, link, want string
		ok               bool
	}{
		{"https://x.test/docs/llms.txt", "https://y.test/a", "https://y.test/a", true},
		{"https://x.test/docs/llms.txt", "guide.md", "https://x.test/docs/guide.md", true},
		{"https://x.test/docs/llms.txt", "/top.md", "https://x.test/top.md", true},
		{"https://x.test/docs/llms.txt", "../up.md", "https://x.test/up.md", true},
		{"https://x.test/llms.txt", "mailto:a@x.test", "", false},
		{"https://x.test/llms.txt", "#top", "", false},
		{"", "guide.md", "", false},
		{"", "https://y.test/a", "https://y.test/a", true},
	}
	for _, c := range cases {
		got, ok := LinkTarget(c.base, c.link)
		if got != c.want || ok != c.ok {
			t.Errorf("LinkTarget(%q, %q) = %q, %v; want %q, %v", c.base, c.link, got, ok, c.want, c.ok)
		}
	}
}

func TestRelativeLinksInLocalFileAreNotedNotFetched(t *testing.T) {
	path := writeFile(t, "# T\n## Docs\n- [a](guide.md)\n- [b](mailto:a@x.test)\n")
	rep := checkFile(t, path, Options{CheckLinks: true})
	if !rep.OK || !rep.LinksChecked || len(rep.LinkChecks) != 0 {
		t.Errorf("ok = %v, checked = %v, link checks = %v", rep.OK, rep.LinksChecked, rep.LinkChecks)
	}
	if got := codesOf(rep.Issues); !slices.Equal(got, []string{"link_not_checked"}) || rep.Issues[0].Line != 3 {
		t.Errorf("issues = %v", rep.Issues)
	}
}

func TestStrictModeFailsOnWarnings(t *testing.T) {
	path := writeFile(t, "# T\n\nNo sections here.\n")
	if rep := checkFile(t, path, Options{}); !rep.OK || rep.Warnings != 1 {
		t.Errorf("non-strict: ok = %v, warnings = %d", rep.OK, rep.Warnings)
	}
	if rep := checkFile(t, path, Options{Strict: true}); rep.OK || rep.ExitCode() != 1 {
		t.Errorf("strict: ok = %v, exit = %d", rep.OK, rep.ExitCode())
	}
}
