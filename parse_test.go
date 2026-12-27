package llmstxt

import (
	"slices"
	"testing"
)

func codesOf(issues []Issue) []string {
	out := []string{}
	for _, i := range issues {
		out = append(out, i.Code)
	}
	return out
}

func TestParseMarkdownLinkSplitsNameURLAndNotes(t *testing.T) {
	md, ok := ParseMarkdownLink("[Guide](https://x.test/a.md): How to start")
	if !ok {
		t.Fatal("expected a link")
	}
	want := MarkdownLink{Name: "Guide", URL: "https://x.test/a.md", Notes: "How to start"}
	if md != want {
		t.Errorf("got %+v, want %+v", md, want)
	}
}

func TestParseMarkdownLinkAllowsBracketsParenthesesAndTitles(t *testing.T) {
	cases := []struct {
		item string
		want MarkdownLink
	}{
		{"[The [beta] API](https://x.test/wiki/A_(b)) trailing", MarkdownLink{Name: "The [beta] API", URL: "https://x.test/wiki/A_(b)", Notes: "trailing"}},
		{`[Doc](<https://x.test/a b.md> "Title")`, MarkdownLink{Name: "Doc", URL: "https://x.test/a b.md"}},
		{`[Doc](https://x.test/a.md "Title")`, MarkdownLink{Name: "Doc", URL: "https://x.test/a.md"}},
		{"[](https://x.test/a.md)", MarkdownLink{URL: "https://x.test/a.md"}},
		{"[No URL]()", MarkdownLink{Name: "No URL"}},
	}
	for _, c := range cases {
		got, ok := ParseMarkdownLink(c.item)
		if !ok || got != c.want {
			t.Errorf("ParseMarkdownLink(%q) = %+v, %v; want %+v", c.item, got, ok, c.want)
		}
	}
}

func TestParseMarkdownLinkRefusesPartialLinks(t *testing.T) {
	for _, item := range []string{
		"https://x.test/a.md",
		"[Guide] https://x.test/a.md",
		"[Guide](https://x.test/a.md",
		"Guide [x](y)",
		"[Guide",
		"[Guide]",
	} {
		if md, ok := ParseMarkdownLink(item); ok {
			t.Errorf("ParseMarkdownLink(%q) = %+v; want no link", item, md)
		}
	}
}

func TestParseShapeRules(t *testing.T) {
	cases := []struct {
		name, text string
		codes      []string
	}{
		{"title not first", "Intro line\n# Title\n\n## Docs\n- [a](https://x.test/a)\n", []string{"title_not_first"}},
		{"extra H1", "# One\n# Two\n## Docs\n- [a](https://x.test/a)\n", []string{"extra_h1"}},
		{"no sections", "# T\n\nJust prose.\n", []string{"no_sections"}},
		{"empty title", "#\n## Docs\n- [a](https://x.test/a)\n", []string{"empty_title"}},
		{"empty section name", "# T\n##\n- [a](https://x.test/a)\n", []string{"empty_section_name"}},
		{"empty link name", "# T\n## Docs\n- [](https://x.test/a)\n", []string{"empty_link_name"}},
		{"text in section", "# T\n## Docs\n- [a](https://x.test/a)\nSome words.\n", []string{"text_in_section"}},
		{"unclosed fence", "# T\n## Docs\n- [a](https://x.test/a)\n```\n- junk\n", []string{"unclosed_code_fence"}},
		{"fence before title", "```\nx\n```\n# T\n## Docs\n- [a](https://x.test/a)\n", []string{"title_not_first"}},
		{"deeper headings and other list markers", "# T\n## Docs\n### More\n* [a](https://x.test/a)\n+ [b](https://x.test/b)\n", []string{}},
		{"bare list marker", "# T\n## Docs\n-\n", []string{"not_markdown_link", "empty_section"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := codesOf(Parse(c.text).Issues); !slices.Equal(got, c.codes) {
				t.Errorf("codes = %v, want %v", got, c.codes)
			}
		})
	}
}

func TestParseSkipsCodeFences(t *testing.T) {
	p := Parse("# T\n## Docs\n- [a](https://x.test/a)\n```\n## Not a section\n- not a link\n```\n~~~\n## Nor this\n~~~\n")
	if len(p.Issues) != 0 || len(p.Sections) != 1 {
		t.Errorf("issues = %v, sections = %v", p.Issues, p.Sections)
	}
}

func TestParseHandlesCRLF(t *testing.T) {
	p := Parse("# T\r\n\r\n> Sum\r\n\r\n## Docs\r\n- [a](https://x.test/a): n\r\n")
	if len(p.Issues) != 0 || p.Title != "T" || p.Summary != "Sum" || p.Links[0].Notes != "n" {
		t.Errorf("got %+v", p)
	}
}

func TestParseJoinsMultilineSummary(t *testing.T) {
	p := Parse("# T\n> One\n> two.\n## Docs\n- [a](https://x.test/a)\n")
	if p.Summary != "One two." {
		t.Errorf("summary = %q", p.Summary)
	}
}

func TestParseEmptyText(t *testing.T) {
	for _, text := range []string{"", "  \n\t\n"} {
		if got := codesOf(Parse(text).Issues); !slices.Equal(got, []string{"empty_file"}) {
			t.Errorf("Parse(%q) codes = %v", text, got)
		}
	}
}
