// Package llmstxt checks llms.txt files (https://llmstxt.org): it parses their markdown
// shape, loads them from a site or a local file, and optionally checks their links.
package llmstxt

import (
	"fmt"
	"strings"
)

// Severities of an [Issue].
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Issue is one problem found in the file, its fetch, or its links. Errors make the checker
// exit non-zero; warnings only do in strict mode. Line is 1-based, 0 for the whole file.
type Issue struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Line     int    `json:"line"`
	Message  string `json:"message"`
}

// Link is one "- [name](url): notes" entry from a section.
type Link struct {
	Section string `json:"section"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Notes   string `json:"notes"`
	Line    int    `json:"line"`
}

// Section is one "##" section and how many links it holds.
type Section struct {
	Name  string `json:"name"`
	Line  int    `json:"line"`
	Links int    `json:"links"`
}

// Parsed is what [Parse] found: the shape of the file and every issue in it.
type Parsed struct {
	Title    string    `json:"title"`
	Summary  string    `json:"summary"`
	Sections []Section `json:"sections"`
	Links    []Link    `json:"links"`
	Issues   []Issue   `json:"issues"`
}

// MarkdownLink is a markdown link split out of a list item.
type MarkdownLink struct {
	Name  string
	URL   string
	Notes string
}

func newError(code string, line int, format string, args ...any) Issue {
	return Issue{Severity: SeverityError, Code: code, Line: line, Message: fmt.Sprintf(format, args...)}
}

func newWarning(code string, line int, format string, args ...any) Issue {
	return Issue{Severity: SeverityWarning, Code: code, Line: line, Message: fmt.Sprintf(format, args...)}
}

// headingText returns the text after a heading marker such as "# " or "## ", and whether
// line is that heading.
func headingText(line, marker string) (string, bool) {
	if line == strings.TrimSpace(marker) {
		return "", true
	}
	if !strings.HasPrefix(line, marker) {
		return "", false
	}
	return strings.TrimSpace(line[len(marker):]), true
}

// listItem returns the body of a "- ", "* " or "+ " list item, and whether line is one.
func listItem(line string) (string, bool) {
	for _, marker := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(line, marker) {
			return strings.TrimSpace(line[2:]), true
		}
	}
	if line == "-" || line == "*" || line == "+" {
		return "", true
	}
	return "", false
}

// ParseMarkdownLink splits "[name](url)" and an optional ": notes" tail off the start of
// item. It reports false when item does not start with a complete markdown link.
func ParseMarkdownLink(item string) (MarkdownLink, bool) {
	if !strings.HasPrefix(item, "[") {
		return MarkdownLink{}, false
	}
	// Find the "]" that closes the link text, allowing nested brackets.
	depth, closeAt := 0, -1
	for i := 0; i < len(item); i++ {
		switch item[i] {
		case '[':
			depth++
		case ']':
			depth--
		}
		if item[i] == ']' && depth == 0 {
			closeAt = i
			break
		}
	}
	if closeAt < 0 || closeAt+1 >= len(item) || item[closeAt+1] != '(' {
		return MarkdownLink{}, false
	}
	// Find the ")" that closes the URL, allowing balanced parentheses inside it.
	parens, end := 0, -1
	for i := closeAt + 1; i < len(item); i++ {
		switch item[i] {
		case '(':
			parens++
		case ')':
			parens--
		}
		if item[i] == ')' && parens == 0 {
			end = i
			break
		}
	}
	if end < 0 {
		return MarkdownLink{}, false
	}
	name := strings.TrimSpace(item[1:closeAt])
	url := strings.TrimSpace(item[closeAt+2 : end])
	if strings.HasPrefix(url, "<") {
		// An angle-bracket destination may hold spaces: [x](<a b.md> "title").
		if gt := strings.Index(url, ">"); gt > 0 {
			url = url[1:gt]
		}
	} else if sp := strings.Index(url, " "); sp >= 0 {
		// Drop an optional link title: [x](url "title").
		url = url[:sp]
	}
	rest := strings.TrimSpace(item[end+1:])
	notes := rest
	if strings.HasPrefix(rest, ":") {
		notes = strings.TrimSpace(rest[1:])
	}
	return MarkdownLink{Name: name, URL: url, Notes: notes}, true
}

func hasBareURL(s string) bool {
	return strings.Contains(s, "http://") || strings.Contains(s, "https://")
}

// Parse parses llms.txt text and checks its shape: an H1 title, an optional ">" summary,
// then "##" sections of markdown link lists.
func Parse(text string) Parsed {
	out := Parsed{Sections: []Section{}, Links: []Link{}, Issues: []Issue{}}
	if strings.TrimSpace(text) == "" {
		out.Issues = append(out.Issues, newError("empty_file", 0, "The file is empty."))
		return out
	}
	titleLine, firstContent := 0, 0
	inFence, inSection, seenSummary := false, false, false
	sectionName := ""
	current := 0
	for idx, line := range strings.Split(text, "\n") {
		n := idx + 1
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			if firstContent == 0 {
				firstContent = n
			}
			continue
		}
		if inFence || t == "" {
			continue
		}
		if firstContent == 0 {
			firstContent = n
		}

		if h1, ok := headingText(t, "# "); ok {
			if titleLine == 0 {
				titleLine = n
				out.Title = h1
				if h1 == "" {
					out.Issues = append(out.Issues, newError("empty_title", n, "The H1 title has no text."))
				}
				if firstContent != n {
					out.Issues = append(out.Issues, newWarning("title_not_first", n, "The H1 title should be the first line of the file."))
				}
			} else {
				out.Issues = append(out.Issues, newWarning("extra_h1", n, "Only one H1 title is expected; this one is treated as text."))
			}
			continue
		}
		if h2, ok := headingText(t, "## "); ok {
			if h2 == "" {
				out.Issues = append(out.Issues, newWarning("empty_section_name", n, "This section heading has no text."))
			}
			inSection = true
			sectionName = h2
			out.Sections = append(out.Sections, Section{Name: h2, Line: n})
			current = len(out.Sections) - 1
			continue
		}
		if strings.HasPrefix(t, ">") {
			quote := strings.TrimSpace(t[1:])
			switch {
			case !inSection && !seenSummary && titleLine != 0:
				seenSummary = true
				out.Summary = quote
			case !inSection && seenSummary:
				// A blockquote that runs over several lines continues the summary.
				out.Summary += " " + quote
			case titleLine == 0:
				out.Issues = append(out.Issues, newWarning("summary_before_title", n, "The summary blockquote should come after the H1 title."))
			}
			continue
		}
		// Free text and lists before the first section are allowed details, and deeper
		// headings inside a section are fine.
		if !inSection || strings.HasPrefix(t, "#") {
			continue
		}
		if item, ok := listItem(t); ok {
			md, ok := ParseMarkdownLink(item)
			if !ok {
				hint := ""
				if hasBareURL(item) {
					hint = " Wrap the URL as [name](url)."
				}
				out.Issues = append(out.Issues, newError("not_markdown_link", n, "List item is not a markdown link: \"%s\".%s", item, hint))
				continue
			}
			if md.URL == "" {
				out.Issues = append(out.Issues, newError("empty_link_url", n, "The link \"%s\" has no URL.", md.Name))
			} else if md.Name == "" {
				out.Issues = append(out.Issues, newWarning("empty_link_name", n, "The link to %s has no name.", md.URL))
			}
			out.Sections[current].Links++
			out.Links = append(out.Links, Link{Section: sectionName, Name: md.Name, URL: md.URL, Notes: md.Notes, Line: n})
			continue
		}
		if hasBareURL(t) {
			out.Issues = append(out.Issues, newError("not_markdown_link", n, "Section text has a bare URL; list it as \"- [name](url)\"."))
		} else {
			out.Issues = append(out.Issues, newWarning("text_in_section", n, "Section \"%s\" has text that is not a link list item.", sectionName))
		}
	}
	if inFence {
		out.Issues = append(out.Issues, newWarning("unclosed_code_fence", 0, "A code fence is never closed, so the rest of the file was skipped."))
	}
	if titleLine == 0 {
		out.Issues = append(out.Issues, newError("missing_title", 0, "The file has no H1 title (a first line like \"# Project name\")."))
	}
	if len(out.Sections) == 0 {
		out.Issues = append(out.Issues, newWarning("no_sections", 0, "The file has no \"## \" sections of links."))
	}
	for _, s := range out.Sections {
		if s.Links == 0 {
			out.Issues = append(out.Issues, newWarning("empty_section", s.Line, "Section \"%s\" has no links.", s.Name))
		}
	}
	return out
}
