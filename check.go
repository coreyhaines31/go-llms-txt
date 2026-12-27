package llmstxt

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Version is the checker's version.
const Version = "0.1.0"

const (
	// MaxFileBytes is the largest llms.txt the checker reads.
	MaxFileBytes = 5 * 1024 * 1024
	// LinkMaxBytes is the most of a linked page the link check's GET fallback reads.
	LinkMaxBytes = 8 * 1024 * 1024
	// DefaultTimeout is the per-request timeout when Options.Timeout is zero.
	DefaultTimeout = 10 * time.Second
	// MaxRedirects is how many redirects a request follows.
	MaxRedirects = 10
)

const userAgent = "llms-txt-check/" + Version + " (+https://github.com/coreyhaines31/go-llms-txt)"

// Options says what to check and how to fetch it.
type Options struct {
	// Target is a site URL (http:// or https://) or a local file path.
	Target string
	// CheckLinks fetches every distinct linked URL and reports the ones that fail.
	CheckLinks bool
	// Strict makes warnings fail the check too.
	Strict bool
	// Timeout is the per-request timeout; zero means DefaultTimeout.
	Timeout time.Duration
	// Client, when set, makes every request instead of a client built from Timeout.
	Client *http.Client
}

// LinkCheck is the result of checking one linked URL.
type LinkCheck struct {
	URL    string `json:"url"`
	Line   int    `json:"line"`
	Status int    `json:"status"`
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
}

// Report is everything the checker found, as printed by the text and JSON reports.
type Report struct {
	Source       string      `json:"source"`
	Kind         string      `json:"kind"` // "url" or "file"
	URL          string      `json:"url"`
	Status       int         `json:"status"`
	ContentType  string      `json:"content_type"`
	OK           bool        `json:"ok"`
	Errors       int         `json:"errors"`
	Warnings     int         `json:"warnings"`
	Title        string      `json:"title"`
	Summary      string      `json:"summary"`
	Sections     []Section   `json:"sections"`
	Links        []Link      `json:"links"`
	LinksChecked bool        `json:"links_checked"`
	LinkChecks   []LinkCheck `json:"link_checks"`
	Issues       []Issue     `json:"issues"`
}

// ExitCode is the process exit status for the report: 0 when it passed, else 1.
func (r Report) ExitCode() int {
	if r.OK {
		return 0
	}
	return 1
}

// IsURL reports whether target names a site rather than a local file.
func IsURL(target string) bool {
	return strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")
}

// LLMSURL returns the llms.txt URL for a site URL. A URL whose path ends in ".txt" is used as
// is; otherwise "llms.txt" is added to its path, so "https://x.test" and
// "https://x.test/docs/" both work. The query and fragment are dropped.
func LLMSURL(site string) (string, error) {
	u, err := url.Parse(site)
	if err != nil {
		return "", err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("%q is not an http or https URL with a host", site)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasSuffix(path, ".txt") {
		if !strings.HasSuffix(path, "/") {
			path += "/"
		}
		path += "llms.txt"
	}
	return u.Scheme + "://" + u.Host + path, nil
}

// LinkTarget returns the absolute URL a link points at, resolved against base (the llms.txt
// URL). It reports false when the link cannot be fetched, such as a "mailto:" link, a
// "#fragment", or a relative link when there is no base.
func LinkTarget(base, link string) (string, bool) {
	if IsURL(link) {
		return link, true
	}
	if base == "" || strings.HasPrefix(link, "#") || strings.Contains(link, ":") && !strings.HasPrefix(link, "/") {
		return "", false
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	ref, err := url.Parse(link)
	if err != nil {
		return "", false
	}
	return b.ResolveReference(ref).String(), true
}

// looksLikeHTML reports whether text starts like an HTML page rather than markdown.
func looksLikeHTML(text string) bool {
	head := strings.TrimSpace(text)
	if len(head) > 64 {
		head = head[:64]
	}
	head = strings.ToLower(head)
	for _, p := range []string{"<!doctype html", "<html", "<head", "<body"} {
		if strings.HasPrefix(head, p) {
			return true
		}
	}
	return false
}

// InspectText checks that body is UTF-8 text and not an HTML page, and, when it came from a
// site, that it was served with a text content type. It returns the text without any
// byte order mark, the issues found, and whether the text is usable.
func InspectText(body []byte, contentType string, fromSite bool) (string, []Issue, bool) {
	var issues []Issue
	if bytes.IndexByte(body, 0) >= 0 {
		return "", append(issues, newError("not_text", 0, "The file holds binary data (a NUL byte), not text.")), false
	}
	if !utf8.Valid(body) {
		return "", append(issues, newError("not_text", 0, "The file is not valid UTF-8 text.")), false
	}
	text := strings.TrimPrefix(string(body), "\ufeff")
	ct := strings.TrimSpace(contentType)
	base, _, _ := strings.Cut(ct, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "text/html" || looksLikeHTML(text) {
		return "", append(issues, newError("html_not_markdown", 0, "The content is an HTML page, not a markdown llms.txt (often a site's fallback page).")), false
	}
	if fromSite {
		switch base {
		case "":
			issues = append(issues, newWarning("no_content_type", 0, "The server sent no Content-Type; use text/plain or text/markdown."))
		case "text/plain", "text/markdown", "text/x-markdown":
		default:
			issues = append(issues, newWarning("content_type", 0, "The server sent Content-Type \"%s\"; use text/plain or text/markdown.", ct))
		}
	}
	return text, issues, true
}

// redirectError is a redirect the checker refuses to follow.
type redirectError struct{ msg string }

func (e *redirectError) Error() string { return e.msg }

// NewClient returns the HTTP client the checker uses: the given per-request timeout, at most
// MaxRedirects redirects, and no redirect from https to http.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return &redirectError{fmt.Sprintf("more than %d redirects", MaxRedirects)}
			}
			if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
				return &redirectError{"redirect downgrades to " + req.URL.String()}
			}
			return nil
		},
	}
}

// describe turns a request failure into a short, readable reason.
func describe(err error) string {
	var re *redirectError
	var ne net.Error
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var recErr tls.RecordHeaderError
	var alertErr tls.AlertError
	var opErr *net.OpError
	var urlErr *url.Error
	switch {
	case errors.As(err, &re):
		return re.msg
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &dnsErr):
		return fmt.Sprintf("could not resolve %s: %s", dnsErr.Name, dnsErr.Err)
	case errors.As(err, &certErr):
		return "TLS failed: " + certErr.Err.Error()
	case errors.As(err, &recErr):
		return "TLS failed: " + recErr.Msg
	case errors.As(err, &alertErr):
		return "TLS failed: " + alertErr.Error()
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return "could not connect: " + opErr.Err.Error()
	case errors.As(err, &urlErr) && urlErr.Op == "parse":
		return "invalid URL: " + urlErr.Err.Error()
	case errors.As(err, &urlErr):
		return "transport error: " + urlErr.Err.Error()
	}
	return "transport error: " + err.Error()
}

type checker struct {
	opts   Options
	client *http.Client
}

func (c *checker) do(ctx context.Context, method, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return c.client.Do(req)
}

// loadURL fetches the llms.txt for the target into rep and returns its text when there is
// some to parse.
func (c *checker) loadURL(ctx context.Context, rep *Report) (string, bool) {
	target, err := LLMSURL(c.opts.Target)
	if err != nil {
		rep.Issues = append(rep.Issues, newError("bad_url", 0, "\"%s\" is not a valid URL.", c.opts.Target))
		return "", false
	}
	rep.URL = target
	resp, err := c.do(ctx, http.MethodGet, target)
	if err != nil {
		rep.Issues = append(rep.Issues, newError("fetch_failed", 0, "Could not fetch %s: %s.", target, describe(err)))
		return "", false
	}
	defer resp.Body.Close()
	rep.Status = resp.StatusCode
	rep.URL = resp.Request.URL.String()
	rep.ContentType = resp.Header.Get("Content-Type")
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		rep.Issues = append(rep.Issues, newError("missing_file", 0, "No llms.txt at %s (HTTP %d).", rep.URL, resp.StatusCode))
		return "", false
	}
	if !isSuccess(resp.StatusCode) {
		rep.Issues = append(rep.Issues, newError("http_status", 0, "Fetching %s returned HTTP %d.", rep.URL, resp.StatusCode))
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxFileBytes+1))
	if err != nil {
		rep.Issues = append(rep.Issues, newError("fetch_failed", 0, "Could not fetch %s: %s.", rep.URL, describeBody(err)))
		return "", false
	}
	if len(body) > MaxFileBytes {
		rep.Issues = append(rep.Issues, newError("too_large", 0, "The file is larger than %d bytes.", MaxFileBytes))
		return "", false
	}
	text, issues, ok := InspectText(body, rep.ContentType, true)
	rep.Issues = append(rep.Issues, issues...)
	return text, ok
}

// loadFile reads a local llms.txt into rep and returns its text when there is some to parse.
func loadFile(path string, rep *Report) (string, bool) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		rep.Issues = append(rep.Issues, newError("missing_file", 0, "No file at %s.", path))
		return "", false
	}
	if err != nil {
		rep.Issues = append(rep.Issues, newError("read_failed", 0, "Could not read %s: %v.", path, err))
		return "", false
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		rep.Issues = append(rep.Issues, newError("read_failed", 0, "Could not read %s: %v.", path, err))
		return "", false
	}
	if len(body) > MaxFileBytes {
		rep.Issues = append(rep.Issues, newError("too_large", 0, "The file is larger than %d bytes.", MaxFileBytes))
		return "", false
	}
	text, issues, ok := InspectText(body, "", false)
	rep.Issues = append(rep.Issues, issues...)
	return text, ok
}

func isSuccess(status int) bool { return status >= 200 && status <= 299 }

func describeBody(err error) string {
	if d := describe(err); d == "timed out" {
		return d
	}
	return "could not read body: " + err.Error()
}

// probe checks one linked URL, following redirects: HEAD first, then GET when HEAD does not
// succeed, since some servers refuse or mishandle HEAD.
func (c *checker) probe(ctx context.Context, target string) LinkCheck {
	check := LinkCheck{URL: target}
	if resp, err := c.do(ctx, http.MethodHead, target); err == nil {
		resp.Body.Close()
		if isSuccess(resp.StatusCode) {
			check.Status, check.OK = resp.StatusCode, true
			return check
		}
	}
	resp, err := c.do(ctx, http.MethodGet, target)
	if err != nil {
		check.Error = describe(err)
		return check
	}
	defer resp.Body.Close()
	check.Status = resp.StatusCode
	if !isSuccess(resp.StatusCode) {
		return check
	}
	// Read the page, up to a limit, so a connection that breaks mid-body counts as broken.
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, LinkMaxBytes)); err != nil {
		check.Error = describeBody(err)
		return check
	}
	check.OK = true
	return check
}

// checkLinks fetches each distinct link once and records the ones that fail.
func (c *checker) checkLinks(ctx context.Context, rep *Report) {
	seen := map[string]bool{}
	for _, link := range rep.Links {
		target, ok := LinkTarget(rep.URL, link.URL)
		if !ok {
			if rep.Kind == "file" && !strings.Contains(link.URL, ":") {
				rep.Issues = append(rep.Issues, newWarning("link_not_checked", link.Line, "Relative link %s was not checked; it needs a site URL to resolve against.", link.URL))
			}
			continue
		}
		if seen[target] {
			continue
		}
		seen[target] = true
		check := c.probe(ctx, target)
		check.Line = link.Line
		if !check.OK {
			why := check.Error
			if why == "" {
				why = fmt.Sprintf("HTTP %d", check.Status)
			}
			rep.Issues = append(rep.Issues, newError("broken_link", link.Line, "Link %s failed: %s.", target, why))
		}
		rep.LinkChecks = append(rep.LinkChecks, check)
	}
}

// Check runs every check for opts and returns the report. It makes no requests for a local
// file unless opts.CheckLinks is set and the file links to absolute URLs.
func Check(ctx context.Context, opts Options) Report {
	site := IsURL(opts.Target)
	rep := Report{
		Source: opts.Target, Kind: "file",
		Sections: []Section{}, Links: []Link{}, LinkChecks: []LinkCheck{}, Issues: []Issue{},
	}
	if site {
		rep.Kind = "url"
	}
	c := &checker{opts: opts, client: opts.Client}
	if c.client == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = DefaultTimeout
		}
		c.client = NewClient(timeout)
	}
	var text string
	var ok bool
	if site {
		text, ok = c.loadURL(ctx, &rep)
	} else {
		text, ok = loadFile(opts.Target, &rep)
	}
	if ok {
		parsed := Parse(text)
		rep.Title, rep.Summary = parsed.Title, parsed.Summary
		rep.Sections, rep.Links = parsed.Sections, parsed.Links
		rep.Issues = append(rep.Issues, parsed.Issues...)
		if opts.CheckLinks {
			rep.LinksChecked = true
			c.checkLinks(ctx, &rep)
		}
	}
	for _, i := range rep.Issues {
		if i.Severity == SeverityError {
			rep.Errors++
		} else {
			rep.Warnings++
		}
	}
	rep.OK = rep.Errors == 0 && (!opts.Strict || rep.Warnings == 0)
	return rep
}
