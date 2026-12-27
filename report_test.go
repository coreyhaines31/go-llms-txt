package llmstxt

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestTextReportForPassingFile(t *testing.T) {
	text := checkFile(t, "testdata/valid.txt", Options{}).Text()
	for _, want := range []string{
		"llms.txt check: testdata/valid.txt\n",
		"  Title:    Acme Widgets\n",
		"  Sections: Docs (2), Examples (1), Optional (1)\n",
		"  Links:    4 links (not fetched; pass --check-links)\n",
		"\nNo problems found.\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "Result: PASS (0 errors, 0 warnings)\n") {
		t.Errorf("verdict:\n%s", text)
	}
}

func TestTextReportListsProblemsAndVerdict(t *testing.T) {
	got := checkFile(t, "testdata/bad_links.txt", Options{}).Text()
	want := `llms.txt check: testdata/bad_links.txt
  Title:    Acme Widgets
  Summary:  Widgets.
  Sections: Docs (2), Empty (0)
  Links:    2 links (not fetched; pass --check-links)

Problems:
  error    line 8    not_markdown_link: List item is not a markdown link: "https://acme.test/docs/api.md". Wrap the URL as [name](url).
  error    line 9    not_markdown_link: List item is not a markdown link: "The changelog lives somewhere".
  error    line 10   empty_link_url: The link "No URL" has no URL.
  error    line 11   not_markdown_link: Section text has a bare URL; list it as "- [name](url)".
  warning  line 13   empty_section: Section "Empty" has no links.

Result: FAIL (4 errors, 1 warning)
`
	if got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}
}

func TestTextReportForSiteAndWholeFileIssues(t *testing.T) {
	origin, _ := fixtureSite(t)
	got := check(origin+"/json/", false).Text()
	for _, want := range []string{
		"  URL:      " + origin + "/json/llms.txt\n",
		"  Response: HTTP 200, application/json\n",
		"  Links:    4 links (not fetched; pass --check-links)\n",
		"  warning  file      content_type: ",
		"Result: PASS (0 errors, 1 warning)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if broken := check(origin+"/broken/", true).Text(); !strings.Contains(broken, "  Links:    4 links, 4 checked, 3 failed\n") {
		t.Errorf("broken report:\n%s", broken)
	}
	missing := check(origin+"/missing/", false).Text()
	if !strings.Contains(missing, "  Response: HTTP 404, text/plain; charset=utf-8\n  Links:    0 links (not fetched; pass --check-links)\n") {
		t.Errorf("missing report:\n%s", missing)
	}
	if empty := checkFile(t, "testdata/empty.txt", Options{}).Text(); strings.Contains(empty, "Links:") {
		t.Errorf("an empty file has no links line:\n%s", empty)
	}
}

func TestJSONReportCarriesVerdictAndIssues(t *testing.T) {
	var buf bytes.Buffer
	if err := checkFile(t, "testdata/no_title.txt", Options{}).WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "}\n") {
		t.Errorf("want one JSON line, got %q", out)
	}
	for _, key := range []string{`"source":`, `"kind":"file"`, `"url":""`, `"status":0`, `"content_type":""`, `"ok":false`, `"errors":1`, `"warnings":1`, `"title":""`, `"summary":""`, `"sections":[`, `"links":[`, `"links_checked":false`, `"link_checks":[]`, `"issues":[`} {
		if !strings.Contains(out, key) {
			t.Errorf("JSON lacks %s: %s", key, out)
		}
	}
	var back Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if back.OK || back.Errors != 1 || back.Warnings != 1 || back.Issues[1].Code != "missing_title" || back.Issues[1].Severity != "error" {
		t.Errorf("decoded = %+v", back)
	}
}

func TestJSONReportDoesNotEscapeHTML(t *testing.T) {
	var buf bytes.Buffer
	if err := checkFile(t, "testdata/html.txt", Options{}).WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"issues":[{"severity":"error","code":"html_not_markdown","line":0,`) {
		t.Errorf("JSON = %s", buf.String())
	}
	var buf2 bytes.Buffer
	_ = Report{Title: "A & <B>", Sections: []Section{}, Links: []Link{}, LinkChecks: []LinkCheck{}, Issues: []Issue{}}.WriteJSON(&buf2)
	if !strings.Contains(buf2.String(), `"title":"A & <B>"`) {
		t.Errorf("JSON = %s", buf2.String())
	}
}
