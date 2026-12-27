package llmstxt

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// page is one canned reply from the test site.
type page struct {
	status      int
	contentType string
	body        string
	location    string
}

// refusedOrigin returns an http origin on a loopback port that nothing listens on.
func refusedOrigin(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr
}

// fixture reads a file from testdata and points its placeholders at the test servers.
func fixture(t *testing.T, name string, r *strings.Replacer) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return r.Replace(string(b))
}

// fixtureSite starts a loopback server that serves testdata/site and the other fixtures,
// and returns its origin and the origin of a port that refuses connections.
func fixtureSite(t *testing.T) (origin, refused string) {
	t.Helper()
	var pages map[string]page
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/docs/no-head.md" && r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		p, ok := pages[r.URL.Path]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if p.contentType != "" {
			w.Header().Set("Content-Type", p.contentType)
		} else {
			// Stop net/http from sniffing a content type.
			w.Header()["Content-Type"] = nil
		}
		if p.location != "" {
			w.Header().Set("Location", p.location)
		}
		w.WriteHeader(p.status)
		_, _ = w.Write([]byte(p.body))
	}))
	t.Cleanup(srv.Close)
	origin, refused = srv.URL, refusedOrigin(t)
	r := strings.NewReplacer("{{origin}}", origin, "{{refused}}", refused)
	md := "text/markdown; charset=utf-8"
	start := fixture(t, "site/start.md", r)
	manual := strings.Repeat(start, LinkMaxBytes/len(start)+2)
	pages = map[string]page{
		"/good/llms.txt":      {200, "text/plain; charset=utf-8", fixture(t, "site/good.txt", r), ""},
		"/broken/llms.txt":    {200, md, fixture(t, "site/broken.txt", r), ""},
		"/notitle/llms.txt":   {200, md, fixture(t, "no_title.txt", r), ""},
		"/badlinks/llms.txt":  {200, md, fixture(t, "bad_links.txt", r), ""},
		"/html/llms.txt":      {200, "text/html; charset=utf-8", fixture(t, "html.txt", r), ""},
		"/json/llms.txt":      {200, "application/json", fixture(t, "valid.txt", r), ""},
		"/untyped/llms.txt":   {200, "", fixture(t, "valid.txt", r), ""},
		"/large/llms.txt":     {200, "text/plain", "# T\n" + strings.Repeat("x", MaxFileBytes), ""},
		"/error/llms.txt":     {500, "text/plain", "boom\n", ""},
		"/gone/llms.txt":      {410, "text/plain", "gone\n", ""},
		"/moved/llms.txt":     {301, "text/plain", "", origin + "/good/llms.txt"},
		"/loop/llms.txt":      {302, "text/plain", "", "/loop/llms.txt"},
		"/docs/start.md":      {200, md, start, ""},
		"/docs/api.md":        {200, md, start, ""},
		"/docs/no-head.md":    {200, md, start, ""},
		"/docs/manual.md":     {200, md, manual, ""},
		"/good/docs/guide.md": {200, md, start, ""},
		"/old/start.md":       {302, "text/plain", "", "/docs/start.md"},
		"/docs/error.md":      {500, "text/plain", "boom\n", ""},
	}
	return origin, refused
}

func check(target string, checkLinks bool) Report {
	return Check(context.Background(), Options{Target: target, CheckLinks: checkLinks, Timeout: 5 * time.Second})
}

func TestSiteGoodFileWithEveryLinkReachable(t *testing.T) {
	origin, _ := fixtureSite(t)
	good := check(origin+"/good/", true)
	if !good.OK || len(good.Issues) != 0 {
		t.Fatalf("ok = %v, issues = %v", good.OK, good.Issues)
	}
	if good.Kind != "url" || good.Status != 200 || good.URL != origin+"/good/llms.txt" || good.ContentType != "text/plain; charset=utf-8" {
		t.Errorf("kind = %q, status = %d, url = %q, content type = %q", good.Kind, good.Status, good.URL, good.ContentType)
	}
	if good.Title != "Acme Widgets" || good.Summary != "Small, fast widgets." {
		t.Errorf("title = %q, summary = %q", good.Title, good.Summary)
	}
	if len(good.Links) != 7 {
		t.Errorf("links = %d, want 7", len(good.Links))
	}
	// The repeated quick start link is fetched once; the relative link resolves against
	// the llms.txt URL.
	want := []string{"/docs/start.md", "/docs/api.md", "/old/start.md", "/good/docs/guide.md", "/docs/manual.md", "/docs/no-head.md"}
	if len(good.LinkChecks) != len(want) {
		t.Fatalf("link checks = %v", good.LinkChecks)
	}
	for i, c := range good.LinkChecks {
		if c.URL != origin+want[i] || !c.OK || c.Status != 200 || c.Error != "" {
			t.Errorf("link check %d = %+v, want an OK check of %s", i, c, want[i])
		}
	}
}

func TestSiteBrokenLinks(t *testing.T) {
	origin, refused := fixtureSite(t)
	broken := check(origin+"/broken/llms.txt", true)
	if broken.OK || broken.ExitCode() != 1 {
		t.Errorf("ok = %v", broken.OK)
	}
	if got := codesOf(broken.Issues); !slices.Equal(got, []string{"broken_link", "broken_link", "broken_link"}) {
		t.Fatalf("codes = %v", got)
	}
	if len(broken.LinkChecks) != 4 {
		t.Fatalf("link checks = %v", broken.LinkChecks)
	}
	lc := broken.LinkChecks
	if !lc[0].OK || lc[1].Status != 404 || lc[2].Status != 500 || lc[3].Status != 0 {
		t.Errorf("link checks = %+v", lc)
	}
	if !strings.HasPrefix(lc[3].Error, "could not connect: ") {
		t.Errorf("refused connection error = %q", lc[3].Error)
	}
	if broken.Issues[0].Line != 6 || broken.Issues[0].Message != "Link "+origin+"/docs/gone.md failed: HTTP 404." {
		t.Errorf("first issue = %+v", broken.Issues[0])
	}
	if !strings.Contains(broken.Issues[2].Message, refused+"/nothing.md failed: could not connect") {
		t.Errorf("third issue = %+v", broken.Issues[2])
	}
}

func TestSiteFileProblems(t *testing.T) {
	origin, _ := fixtureSite(t)
	cases := []struct {
		path   string
		codes  []string
		ok     bool
		status int
	}{
		{"/notitle", []string{"summary_before_title", "missing_title"}, false, 200},
		{"/badlinks/", []string{"not_markdown_link", "not_markdown_link", "empty_link_url", "not_markdown_link", "empty_section"}, false, 200},
		{"/html/", []string{"html_not_markdown"}, false, 200},
		// The right shape with the wrong or no content type passes with a warning.
		{"/json/", []string{"content_type"}, true, 200},
		{"/untyped/", []string{"no_content_type"}, true, 200},
		{"/large/", []string{"too_large"}, false, 200},
		{"/error/", []string{"http_status"}, false, 500},
		{"/missing/", []string{"missing_file"}, false, 404},
		{"/gone/", []string{"missing_file"}, false, 410},
		{"/loop/", []string{"fetch_failed"}, false, 0},
	}
	for _, c := range cases {
		rep := check(origin+c.path, false)
		if got := codesOf(rep.Issues); !slices.Equal(got, c.codes) || rep.OK != c.ok || rep.Status != c.status {
			t.Errorf("%s: codes = %v, ok = %v, status = %d; want %v, %v, %d", c.path, got, rep.OK, rep.Status, c.codes, c.ok, c.status)
		}
	}
	if rep := check(origin+"/loop/", false); !strings.Contains(rep.Issues[0].Message, "more than 10 redirects") {
		t.Errorf("redirect loop message = %q", rep.Issues[0].Message)
	}
}

func TestSiteRedirectIsFollowed(t *testing.T) {
	origin, _ := fixtureSite(t)
	rep := check(origin+"/moved/", false)
	if !rep.OK || rep.URL != origin+"/good/llms.txt" || rep.Status != 200 {
		t.Errorf("ok = %v, url = %q, status = %d, issues = %v", rep.OK, rep.URL, rep.Status, rep.Issues)
	}
}

func TestUnreachableSiteIsAFetchFailure(t *testing.T) {
	rep := check(refusedOrigin(t)+"/", false)
	if rep.OK || rep.ExitCode() != 1 || !slices.Equal(codesOf(rep.Issues), []string{"fetch_failed"}) {
		t.Fatalf("ok = %v, issues = %v", rep.OK, rep.Issues)
	}
	if !strings.Contains(rep.Issues[0].Message, "could not connect") {
		t.Errorf("message = %q", rep.Issues[0].Message)
	}
}

func TestSlowSiteTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	rep := Check(context.Background(), Options{Target: srv.URL, Timeout: 200 * time.Millisecond})
	if len(rep.Issues) != 1 || rep.Issues[0].Code != "fetch_failed" || !strings.HasSuffix(rep.Issues[0].Message, ": timed out.") {
		t.Errorf("issues = %v", rep.Issues)
	}
}

func TestRedirectFromHTTPSToHTTPIsRefused(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("# T\n"))
	}))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/llms.txt", http.StatusFound)
	}))
	defer secure.Close()
	client := NewClient(5 * time.Second)
	client.Transport = secure.Client().Transport
	rep := Check(context.Background(), Options{Target: secure.URL, Client: client})
	want := "redirect downgrades to " + plain.URL + "/llms.txt"
	if len(rep.Issues) != 1 || !strings.Contains(rep.Issues[0].Message, want) {
		t.Errorf("issues = %v, want a message containing %q", rep.Issues, want)
	}
}

func TestUntrustedCertificateIsReported(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the handshake failure is expected
	srv.StartTLS()
	defer srv.Close()
	rep := check(srv.URL, false)
	if len(rep.Issues) != 1 || rep.Issues[0].Code != "fetch_failed" || !strings.Contains(rep.Issues[0].Message, ": TLS failed: ") {
		t.Errorf("issues = %v", rep.Issues)
	}
}
