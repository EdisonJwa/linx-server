package markdown

import (
	"strings"
	"sync"
	"testing"
)

// The tests in this file pin the behaviour of Render: the Markdown to
// HTML conversion used by display.go for file content and by custom_pages.go
// for custom pages. Both halves of that pipeline matter. The Markdown features
// are what an author writes, and the sanitization is the boundary that keeps an
// uploaded document from injecting script into the page.

func renderString(src string) string {
	return string(Render([]byte(src)))
}

func requireContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("output %q does not contain %q", got, want)
		}
	}
}

func requireNotContains(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(got, u) {
			t.Fatalf("output %q contains %q", got, u)
		}
	}
}

func TestRenderMarkdownHeadings(t *testing.T) {
	got := renderString("# Title One\n\n## Sub *two*\n\n### Three\n")

	requireContains(t, got,
		"<h1>Title One</h1>",
		"<h2>Sub <em>two</em></h2>",
		"<h3>Three</h3>",
	)
}

func TestRenderMarkdownParagraphsAndEmphasis(t *testing.T) {
	got := renderString("Hello *world* and **bold** and _under_ and __strong__.\n\nSecond para.\n")

	requireContains(t, got,
		"<p>Hello <em>world</em> and <strong>bold</strong> and <em>under</em> and <strong>strong</strong>.</p>",
		"<p>Second para.</p>",
	)
}

func TestRenderMarkdownInlineCode(t *testing.T) {
	got := renderString("a `inline` span\n")

	requireContains(t, got, "<p>a <code>inline</code> span</p>")
}

func TestRenderMarkdownFencedCodeBlock(t *testing.T) {
	got := renderString("```go\nfmt.Println(1)\n```\n")

	requireContains(t, got, "<pre><code", "fmt.Println(1)", "</code></pre>")
}

func TestRenderMarkdownFencedCodeEscapesHTML(t *testing.T) {
	got := renderString("```\n<script>alert(1)</script>\n```\n")

	requireContains(t, got, "&lt;script&gt;")
	requireNotContains(t, got, "<script>")
}

func TestRenderMarkdownLists(t *testing.T) {
	got := renderString("- one\n- two\n\n1. first\n2. second\n")

	requireContains(t, got,
		"<ul>",
		"<li>one</li>",
		"<li>two</li>",
		"<ol>",
		"<li>first</li>",
		"<li>second</li>",
	)
}

func TestRenderMarkdownLinks(t *testing.T) {
	got := renderString("[good](https://example.com/path) and [bad](javascript:alert(1))\n")

	requireContains(t, got,
		`href="https://example.com/path"`,
		`rel="nofollow"`,
		">good</a>",
		"bad",
	)
	requireNotContains(t, got, "javascript:", "alert(1)")
}

func TestRenderMarkdownAutolinks(t *testing.T) {
	got := renderString("see https://example.com/x and <https://example.org>\n")

	requireContains(t, got,
		`href="https://example.com/x"`,
		`href="https://example.org"`,
	)
}

func TestRenderMarkdownImages(t *testing.T) {
	got := renderString("![alt text](https://example.com/i.png)\n")

	requireContains(t, got,
		"<img",
		`src="https://example.com/i.png"`,
		`alt="alt text"`,
	)
}

// TestRenderMarkdownRawHTML covers inline HTML in the source. Safe markup that
// bluemonday allows survives, everything active is removed.
func TestRenderMarkdownRawHTML(t *testing.T) {
	got := renderString("before <b>bold</b> <script>alert(1)</script> <img src=x onerror=alert(1)> after\n")

	requireContains(t, got, "<b>bold</b>", "after")
	requireNotContains(t, got, "<script", "onerror")
}

func TestRenderMarkdownStripsIframes(t *testing.T) {
	got := renderString("<iframe src=\"https://evil.example\"></iframe>\n")

	requireNotContains(t, got, "iframe", "evil.example")
}

func TestRenderMarkdownBlockquote(t *testing.T) {
	got := renderString("> quoted\n")

	requireContains(t, got, "<blockquote>", "<p>quoted</p>")
}

func TestRenderMarkdownHorizontalRule(t *testing.T) {
	got := renderString("a\n\n---\n\nb")

	requireContains(t, got, "<p>a</p>", "<hr", "<p>b</p>")
}

func TestRenderMarkdownTable(t *testing.T) {
	got := renderString("| a | b |\n|---|---|\n| 1 | 2 |\n")

	requireContains(t, got, "<table>", "<th>a</th>", "<td>1</td>", "<td>2</td>")
}

// A table comes out inside the region that scrolls it, so a wide table
// scrolls in the page's column instead of widening the page: once, with the
// table whole and in order inside it.
func TestRenderMarkdownTableScrolls(t *testing.T) {
	got := renderString("| a | b |\n|---|---|\n| 1 | 2 |\n")

	if strings.Count(got, `<div class="table-scroll"`) != 1 || strings.Count(got, tableScrollClose) != 1 {
		t.Fatalf("output %q does not wrap its one table once", got)
	}
	// the region opens the document and closes it: the table is whole inside
	trimmed := strings.TrimRight(got, "\n")
	if !strings.HasPrefix(trimmed, tableScrollOpen+">") || !strings.HasSuffix(trimmed, tableScrollClose) {
		t.Fatalf("output %q does not hold its table inside the region", got)
	}
	requireContains(t, got, "<th>a</th>", "<td>1</td>", "<td>2</td>")
}

// Every table has a region of its own, and only the tables do.
func TestRenderMarkdownEveryTableScrolls(t *testing.T) {
	got := renderString("first\n\n| a |\n|---|\n| 1 |\n\nsecond\n\n| b |\n|---|\n| 2 |\n")

	if opens, closes := strings.Count(got, tableScrollOpen), strings.Count(got, tableScrollClose); opens != 2 || closes != 2 {
		t.Fatalf("output %q wraps %d table(s) and closes %d region(s), want 2 and 2", got, opens, closes)
	}
	requireContains(t, got, "<p>first</p>", "<p>second</p>")
}

// A table written as raw HTML, with attributes and in capitals, is wrapped
// like one the parser made.
func TestRenderMarkdownRawTableScrolls(t *testing.T) {
	got := renderString(`<TABLE align="center"><tr><td>x</td></tr></TABLE>` + "\n")

	if opens, closes := strings.Count(got, tableScrollOpen), strings.Count(got, tableScrollClose); opens != 1 || closes != 1 {
		t.Fatalf("output %q wraps %d table(s) and closes %d region(s), want 1 and 1", got, opens, closes)
	}
}

// Text that only looks like a tag (a word in code, a line of a code block) is
// not a table and gets no region.
func TestRenderMarkdownTableWordIsNotWrapped(t *testing.T) {
	got := renderString("a `<table>` in code\n\n```\n<table>\n```\n\n<table&gt; as text\n")

	requireContains(t, got, "<code>&lt;table&gt;</code>", "<pre><code>&lt;table&gt;\n</code></pre>")
	requireNotContains(t, got, tableScrollOpen, tableScrollClose)
}

func TestRenderMarkdownStrikethrough(t *testing.T) {
	got := renderString("~~gone~~\n")

	requireContains(t, got, "<del>gone</del>")
}

func TestRenderMarkdownDefinitionList(t *testing.T) {
	got := renderString("Term\n: definition\n")

	requireContains(t, got, "<dl>", "<dt>Term</dt>", "<dd>definition</dd>")
}

// TestRenderMarkdownTaskList pins the GFM task list extension. The checkbox
// itself is an <input>, which the sanitizer does not allow, so the item is
// rendered without it and only its text survives.
func TestRenderMarkdownTaskList(t *testing.T) {
	got := renderString("- [ ] todo\n- [x] done\n")

	requireContains(t, got, "<ul>", "todo", "done")
	requireNotContains(t, got, "<input")
}

// TestRenderMarkdownLiteralPunctuation pins that plain text is left as written.
// The previous parser also ran a "smart punctuation" pass that turned straight
// quotes into typographic ones, -- into an en dash and 1/2 into a fraction.
func TestRenderMarkdownLiteralPunctuation(t *testing.T) {
	got := renderString("\"quoted\" and -- dash and ... dots and 1/2\n")

	requireContains(t, got, "quoted", "-- dash", "... dots", "1/2")
	requireNotContains(t, got, "\u201c", "\u2013", "<sup>")
}

func TestRenderMarkdownEscapesText(t *testing.T) {
	got := renderString("a & b < c\n")

	requireContains(t, got, "a &amp; b &lt; c")
}

func TestRenderMarkdownEmpty(t *testing.T) {
	if got := renderString(""); got != "" {
		t.Fatalf("renderMarkdown(empty) = %q, want an empty string", got)
	}
}

// TestRenderMarkdownConcurrent renders from several goroutines because the
// server may render two documents at once and the parser is shared.
func TestRenderMarkdownConcurrent(t *testing.T) {
	src := []byte("# Title\n\nA **document**.\n")

	var wg sync.WaitGroup
	failures := make(chan string, 8)

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				got := renderString(string(src))
				if !strings.Contains(got, "<h1>Title</h1>") || !strings.Contains(got, "<strong>document</strong>") {
					failures <- got
					return
				}
			}
		}()
	}

	wg.Wait()
	close(failures)

	for got := range failures {
		t.Fatalf("concurrent render produced %q", got)
	}
}
