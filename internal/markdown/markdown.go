package markdown

import (
	"bytes"
	"regexp"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

// The region a table is wrapped in so that it scrolls inside the page's
// column (styles/components.css .table-scroll) instead of widening the page
// on a narrow screen. It is a tab stop, so that a keyboard can scroll it.
const (
	tableScrollOpen  = `<div class="table-scroll" tabindex="0" role="region" aria-label="Table"><table`
	tableScrollClose = `</table></div>`
)

// A table's tags in the sanitizer's output: its start tag (the name, then a
// space before an attribute or the tag's end) and its closing tag. The text
// of a document cannot match: there a "<" is written "&lt;".
var (
	tableStartTag = regexp.MustCompile(`<table([\s>])`)
	tableEndTag   = regexp.MustCompile(`</table\s*>`)
)

// scrollTables wraps every table of a rendered document in its scrolling
// region. Each closing tag closes the region its table opened, so a table
// nested in another gets a region of its own.
func scrollTables(html []byte) []byte {
	html = tableStartTag.ReplaceAll(html, []byte(tableScrollOpen+`$1`))
	return tableEndTag.ReplaceAll(html, []byte(tableScrollClose))
}

// markdownParser renders CommonMark plus the extensions the previous parser
// enabled: tables, strikethrough, automatic links, task lists and definition
// lists. It is safe for concurrent use.
var markdownParser = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		extension.Strikethrough,
		extension.Linkify,
		extension.TaskList,
		extension.DefinitionList,
	),
	// Raw HTML in the source is passed through untouched. The sanitizer below
	// is the security boundary, exactly as it was when the parser emitted raw
	// HTML itself; escaping it a second time here would silently drop markup
	// that has always rendered.
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// Render converts markdown to HTML and strips anything that is not safe for
// user-supplied content.
func Render(src []byte) []byte {
	var rendered bytes.Buffer

	// Convert only reports an error when the writer fails, and a bytes.Buffer
	// does not.
	_ = markdownParser.Convert(src, &rendered)

	return scrollTables(bluemonday.UGCPolicy().SanitizeBytes(rendered.Bytes()))
}
