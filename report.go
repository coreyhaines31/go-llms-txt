package llmstxt

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Text returns the human-readable report.
func (r Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "llms.txt check: %s\n", r.Source)
	if r.Kind == "url" && r.URL != "" {
		fmt.Fprintf(&b, "  URL:      %s\n", r.URL)
		if r.Status != 0 {
			ct := r.ContentType
			if ct == "" {
				ct = "no content type"
			}
			fmt.Fprintf(&b, "  Response: HTTP %d, %s\n", r.Status, ct)
		}
	}
	if r.Title != "" {
		fmt.Fprintf(&b, "  Title:    %s\n", r.Title)
	}
	if r.Summary != "" {
		fmt.Fprintf(&b, "  Summary:  %s\n", r.Summary)
	}
	if len(r.Sections) > 0 {
		parts := make([]string, len(r.Sections))
		for i, s := range r.Sections {
			parts[i] = fmt.Sprintf("%s (%d)", s.Name, s.Links)
		}
		fmt.Fprintf(&b, "  Sections: %s\n", strings.Join(parts, ", "))
	}
	if r.Status != 0 || r.Kind == "file" && r.Title != "" || len(r.Links) > 0 {
		links := plural(len(r.Links), "link", "links")
		if r.LinksChecked {
			failed := 0
			for _, c := range r.LinkChecks {
				if !c.OK {
					failed++
				}
			}
			fmt.Fprintf(&b, "  Links:    %s, %d checked, %d failed\n", links, len(r.LinkChecks), failed)
		} else {
			fmt.Fprintf(&b, "  Links:    %s (not fetched; pass --check-links)\n", links)
		}
	}
	if len(r.Issues) == 0 {
		b.WriteString("\nNo problems found.\n")
	} else {
		b.WriteString("\nProblems:\n")
		for _, i := range r.Issues {
			at := "file"
			if i.Line > 0 {
				at = fmt.Sprintf("line %d", i.Line)
			}
			fmt.Fprintf(&b, "  %-7s  %-9s %s: %s\n", i.Severity, at, i.Code, i.Message)
		}
	}
	verdict := "FAIL"
	if r.OK {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "\nResult: %s (%s, %s)\n", verdict, plural(r.Errors, "error", "errors"), plural(r.Warnings, "warning", "warnings"))
	return b.String()
}

// WriteJSON writes the report to w as one JSON object on one line.
func (r Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
