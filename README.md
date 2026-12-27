# go-llms-txt

`llms-txt-check` checks a site's [llms.txt](https://llmstxt.org) file. Give it a site URL or a local file, and it tells you whether the file exists, is text, and follows the usual llms.txt shape. With `--check-links`, it also fetches every linked URL and reports the ones that fail. It is one static Go binary with no dependencies outside the standard library.

This is the Go version of [blood-llms-txt](https://github.com/coreyhaines31/blood-llms-txt), with the same checks, flags, report formats and exit codes. There is also a Rust version, [`rust-llms-txt`](https://github.com/coreyhaines31/rust-llms-txt).

## What it checks

An llms.txt file is markdown with an H1 title, an optional `>` summary, optional free text, and `##` sections that list links:

```markdown
# Acme Widgets

> Acme Widgets makes small, fast widgets.

## Docs

- [Quick start](https://acme.test/docs/start.md): Install and run your first widget
- [API reference](https://acme.test/docs/api.md)

## Optional

- [Changelog](https://acme.test/changelog.md)
```

Errors make the checker exit with status 1:

| Code | Meaning |
|---|---|
| `missing_file` | No file at the path, or the site answered 404 or 410 |
| `read_failed` | The local path exists but could not be read, such as a directory |
| `bad_url` | The site URL could not be parsed or has no host |
| `fetch_failed` | The site could not be reached (DNS, connection, TLS, timeout or too many redirects) |
| `http_status` | The site answered with another non-2xx status |
| `not_text` | The file holds binary data or is not valid UTF-8 |
| `html_not_markdown` | The file is an HTML page, often a site's fallback page |
| `empty_file`, `too_large` | The file is empty, or larger than 5 MiB |
| `missing_title`, `empty_title` | There is no `# Title` line, or it has no text |
| `not_markdown_link` | A section list item, or a bare URL in a section, is not a `[name](url)` link |
| `empty_link_url` | A link has no URL |
| `broken_link` | With `--check-links`, a linked URL failed or answered outside 200 to 299 |

Warnings are reported but only fail the run with `--strict`: `title_not_first`, `extra_h1`, `summary_before_title`, `no_sections`, `empty_section`, `empty_section_name`, `empty_link_name`, `text_in_section`, `unclosed_code_fence`, `content_type` (a site served something other than `text/plain` or `text/markdown`), `no_content_type`, and `link_not_checked` (a relative link in a local file, which has no URL to resolve against).

## Build

You need Go 1.24 or newer. CI tests Go 1.24, 1.25, 1.26 and 1.27.

```sh
git clone https://github.com/coreyhaines31/go-llms-txt && cd go-llms-txt
go test ./...
go build -o llms-txt-check ./cmd/llms-txt-check
```

Or install it straight into `$GOBIN`:

```sh
go install github.com/coreyhaines31/go-llms-txt/cmd/llms-txt-check@latest
```

There are no third-party dependencies; `go.mod` lists none.

## Run

```sh
./llms-txt-check https://example.com            # fetches https://example.com/llms.txt
./llms-txt-check https://example.com/docs/      # fetches https://example.com/docs/llms.txt
./llms-txt-check https://example.com/llms-full.txt
./llms-txt-check ./public/llms.txt              # checks a local file
./llms-txt-check --check-links --json https://example.com
./llms-txt-check --strict --timeout 30 http://localhost:3000
```

| Option | Effect |
|---|---|
| `--check-links` | Fetch every distinct linked URL and report the ones that fail |
| `--json` | Print the report as one JSON object instead of text |
| `--strict` | Exit non-zero on warnings too |
| `--timeout <secs>` | Per-request timeout, 1 to 600 seconds (default 10); `--timeout=30` also works |
| `-h`, `--help` | Show the help |
| `--version` | Show the version |

Options may come before or after the target. The exit status is 0 when the file passes, 1 when it is missing or has problems, and 2 for a usage error, so it fits in CI or a pre-deploy script.

A text report looks like this:

```text
llms.txt check: testdata/bad_links.txt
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
```

The JSON report is one line with `source`, `kind` (`url` or `file`), `url`, `status`, `content_type`, `ok`, `errors`, `warnings`, `title`, `summary`, `sections`, `links`, `links_checked`, `link_checks` and `issues`, where each issue has `severity`, `code`, `line` (0 for the whole file) and `message`.

## Use it as a library

The root package `github.com/coreyhaines31/go-llms-txt` (package `llmstxt`) exposes the same checks:

```go
rep := llmstxt.Check(ctx, llmstxt.Options{Target: "https://example.com", CheckLinks: true})
fmt.Print(rep.Text())   // or rep.WriteJSON(os.Stdout)
os.Exit(rep.ExitCode())
```

`llmstxt.Parse` checks llms.txt text you already have, and `Options.Client` lets you supply your own `*http.Client`.

## Tests

`go test ./...` runs unit tests over the files in `testdata/` and end-to-end tests against `net/http/httptest` servers on random `127.0.0.1` ports, so the tests never touch the public internet. The test site covers a good file, redirects, a redirect loop, relative links, a page that refuses `HEAD`, a page larger than the link check reads, broken links (404, 500 and a refused connection), an HTML fallback page, wrong and missing content types, a file over 5 MiB, a server error, 404 and 410, a timeout, an untrusted TLS certificate, and a refused https-to-http redirect. Command tests run the CLI's flag parsing, output and exit codes in-process.

## Limits of v1

- It checks structure, not content quality: it does not judge whether the summary is useful or whether the linked pages are markdown.
- The markdown parsing is line-based. It handles headings, blockquotes, list items, code fences and CRLF line endings, but not nested lists, reference-style links or HTML blocks.
- Link checks run one at a time. Each tries `HEAD`, falls back to `GET` when `HEAD` does not succeed, and follows up to 10 redirects. A `GET` reads at most 8 MiB of a page.
- It refuses a redirect from `https://` to `http://`.
- It identifies itself as `User-Agent: llms-txt-check/0.1.0` and sends no cookies or credentials, so it cannot check pages behind a login, and some bot protection may block it.
- It honors the standard `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` environment variables, like other Go programs.
- It allows `http://` and private or loopback addresses so you can check local and staging sites. Do not run it as a service on untrusted input.
- It reads one file per run; it does not crawl a site or discover `llms-full.txt` by itself.
- No accounts, hosted service or analytics: it only makes the requests you ask for.

## Related

[Marketing Skills](https://marketing-skills.com) by Corey Haines is an open-source library of marketing skills for AI agents, including SEO and AI search. [Magister](https://magistermarketing.com/) is a marketing agent platform.

## Other Go primitives

Other small open-source tools in the same set of Go primitives:

- [go-analytics](https://github.com/coreyhaines31/go-analytics): a small self-hosted collector for pageviews and custom events
- [go-seo-crawler](https://github.com/coreyhaines31/go-seo-crawler): crawls a site and reports SEO problems
- [go-forms](https://github.com/coreyhaines31/go-forms): a single-binary endpoint that stores HTML form submissions
- [go-links](https://github.com/coreyhaines31/go-links): a short-link and UTM redirector with click reports
- [go-email-verifier](https://github.com/coreyhaines31/go-email-verifier): checks whether an email address can receive mail
- [go-sitemap](https://github.com/coreyhaines31/go-sitemap): checks sitemaps and robots.txt, and generates sitemaps
- [go-structured-data](https://github.com/coreyhaines31/go-structured-data): checks a page's JSON-LD structured data
- [go-og-image](https://github.com/coreyhaines31/go-og-image): writes 1200x630 Open Graph PNG images
- [go-link-preview](https://github.com/coreyhaines31/go-link-preview): reads a page's title, description, and Open Graph and Twitter tags
- [go-uptime](https://github.com/coreyhaines31/go-uptime): checks a site's status, response time, and TLS certificate expiry
- [go-webhooks](https://github.com/coreyhaines31/go-webhooks): stores incoming webhooks and forwards them with retries
- [go-invoice](https://github.com/coreyhaines31/go-invoice): renders an invoice PDF from JSON
- [go-email-auth](https://github.com/coreyhaines31/go-email-auth): checks a domain's SPF, DMARC, and DKIM records

## License

MIT. See [LICENSE](LICENSE).
