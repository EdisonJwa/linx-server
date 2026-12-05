package pastetype

import (
	"encoding/json"
	"regexp"
	"strings"
)

// The type of a pasted text, read from the text itself.
//
// The web client names the type of a paste as it is written and sends the
// extension with it. A script that posts a paste can send extension=auto and
// get the server's answer instead. Only what can be told from the shape of the
// text is claimed: a format is named when its marks are there, and plain text
// for everything else, because the extension decides how the paste's page
// shows it (Markdown rendered, code coloured by language) and a wrong guess
// shows worse than none.

var (
	atxHeadingLine = regexp.MustCompile(`^ {0,3}#{1,6}\s+\S`)
	mdLink         = regexp.MustCompile(`!?\[[^\]\n]+\]\([^)\s]+\)`)
	mdTableDivider = regexp.MustCompile(`^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$`)
	mdRule         = regexp.MustCompile(`^ {0,3}(?:(?:- *){3,}|(?:\* *){3,}|(?:_ *){3,})$`)
	mdBullet       = regexp.MustCompile(`^\s{0,3}[-*+]\s+\S`)
	mdOrdered      = regexp.MustCompile(`^\s{0,3}\d{1,3}[.)]\s+\S`)
	mdQuote        = regexp.MustCompile(`^\s{0,3}>\s?\S`)
	mdEmphasis     = regexp.MustCompile(`\*\*[^*\n]+\*\*|__[^_\n]+__`)
	mdCodeSpan     = regexp.MustCompile("`[^`\n]+`")
	fenceLine      = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})")
	openingTag     = regexp.MustCompile(`^\s*<([a-zA-Z][a-zA-Z0-9-]*)[\s/>]`)
	envLine        = regexp.MustCompile(`^\s*(export\s+)?[A-Z_][A-Z0-9_]*=`)
	yamlKeyLine    = regexp.MustCompile(`^[A-Za-z_][\w.-]*:(\s|$)`)
	iniLine        = regexp.MustCompile(`^\s*[A-Za-z_][\w.-]*\s*=\s*\S`)
	iniSection     = regexp.MustCompile(`^\s*\[[^\]\n]+\]\s*$`)
	codeMark       = regexp.MustCompile(`\b(?:def|import|export|function|lambda|func|package|return|var|let|const)\b|[;{}()]|^\s*/[/*]|^\s*#include`)
	logLine        = regexp.MustCompile(`^(?:\[\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}|\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}|\d{1,2}/\d{1,2}\s+\d{2}:\d{2}:\d{2})`)
)

// htmlTags are the roots that make a document HTML rather than some other
// markup.
var htmlTags = map[string]bool{
	"html": true, "head": true, "body": true, "div": true, "p": true, "span": true, "a": true,
	"script": true, "style": true, "link": true, "meta": true, "title": true, "form": true,
	"input": true, "button": true, "table": true, "ul": true, "ol": true, "li": true, "br": true,
	"img": true, "nav": true, "main": true, "section": true, "article": true, "header": true,
	"footer": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"canvas": true, "label": true, "pre": true, "iframe": true, "video": true, "audio": true,
	"template": true, "svg": true, "textarea": true, "select": true, "option": true,
}

// detectPasteExtension returns the extension, without its dot, that describes
// content: a script's language from its shebang, json, html, xml, log, env,
// yaml, ini, csv, md, or txt when nothing is certain.
func Extension(content string) string {
	text := strings.TrimPrefix(content, "\ufeff")
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if trimmed == "" {
		return "txt"
	}

	if ext := shebangExtension(trimmed); ext != "" {
		return ext
	}

	var value any
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &value) == nil {
		// A bare number or word is valid JSON too; only a document is called JSON.
		switch value.(type) {
		case map[string]any, []any:
			return "json"
		}
	}

	if ext, ok := markupExtension(trimmed); ok {
		return ext
	}

	lines := firstLines(text, 40)
	switch {
	case logLine.MatchString(strings.TrimLeft(lines[0], " \t")):
		return "log"
	case countMatching(lines, envLine) >= 2:
		return "env"
	case isYAML(lines):
		return "yaml"
	case isINI(lines):
		return "ini"
	case isCSV(lines):
		return "csv"
	case isMarkdown(text, lines):
		return "md"
	}

	return "txt"
}

// shebangExtension names a script's language from its first line, "#!". A
// shebang naming no known interpreter is still a shell script's mark.
func shebangExtension(first string) string {
	if !strings.HasPrefix(first, "#!") {
		return ""
	}
	line, _, _ := strings.Cut(first, "\n")
	line = strings.TrimSpace(strings.TrimPrefix(line, "#!"))

	// "/usr/bin/env -S python3 -u": the interpreter follows env and its flags.
	fields := strings.Fields(line)
	name := ""
	if len(fields) > 0 {
		name = fields[0]
		if strings.HasSuffix(name, "/env") || name == "env" {
			name = ""
			for _, field := range fields[1:] {
				if !strings.HasPrefix(field, "-") {
					name = field
					break
				}
			}
		}
	}
	if name == "" {
		return "sh"
	}
	name = name[strings.LastIndexByte(name, '/')+1:]
	name = strings.TrimRight(name, "0123456789.") // python3.12, lua5.4

	switch name {
	case "sh", "bash", "dash", "zsh", "ksh", "ash":
		return "sh"
	case "python", "pythonw":
		return "py"
	case "node", "nodejs", "bun", "deno":
		return "js"
	case "perl":
		return "pl"
	case "ruby":
		return "rb"
	case "php":
		return "php"
	case "lua":
		return "lua"
	case "awk", "gawk", "mawk":
		return "awk"
	case "pwsh", "powershell":
		return "ps1"
	case "Rscript":
		return "r"
	case "tclsh", "wish":
		return "tcl"
	}
	return "sh"
}

// markupExtension tells HTML from other markup by what opens the document,
// past a doctype and comments. A document that opens with anything else is
// not markup as far as this can tell.
func markupExtension(text string) (string, bool) {
	rest := strings.TrimLeft(text, " \t\r\n")
	for {
		lower := strings.ToLower(rest)
		switch {
		case strings.HasPrefix(lower, "<!--"):
			if end := strings.Index(rest[4:], "-->"); end >= 0 {
				rest = strings.TrimLeft(rest[4+end+3:], " \t\r\n")
				continue
			}
		case strings.HasPrefix(lower, "<!doctype"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return "", false
			}
			if strings.Contains(strings.ToLower(rest[:end]), "html") {
				return "html", true
			}
			rest = strings.TrimLeft(rest[end+1:], " \t\r\n")
			continue
		}
		break
	}

	if strings.HasPrefix(strings.ToLower(rest), "<?xml") {
		return "xml", true
	}
	match := openingTag.FindStringSubmatch(rest)
	if match == nil {
		return "", false
	}
	if htmlTags[strings.ToLower(match[1])] {
		return "html", true
	}
	// A root of another name, and a document is only markup if it closes.
	if strings.Contains(rest, "</") {
		return "xml", true
	}
	return "", false
}

// isCSV reports whether the text reads as a table: a first line split by one
// separator into two fields or more, as many on the next lines, and a sign
// that the lines are rows and not sentences: a quoted field, a third line, or
// for a comma, no field followed by a space outside quotes.
func isCSV(lines []string) bool {
	if len(lines) < 2 || lines[0] == "" {
		return false
	}
	// A pipe is left out: a Markdown table is not a CSV document.
	separator := byte(0)
	for _, candidate := range []byte{',', ';', '\t'} {
		if strings.IndexByte(lines[0], candidate) >= 0 {
			separator = candidate
			break
		}
	}
	if separator == 0 {
		return false
	}

	want := fieldCount(lines[0], separator)
	if want < 2 {
		return false
	}

	quoted, rows := false, 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if fieldCount(line, separator) != want {
			break
		}
		// "Hello, world" is a sentence; a table's comma is followed by the next field.
		if separator == ',' && !strings.Contains(line, `"`) && strings.Contains(line, ", ") {
			return false
		}
		rows++
		quoted = quoted || strings.Contains(line, `"`)
	}
	return rows >= 3 || (rows >= 2 && quoted)
}

// fieldCount counts the fields of a table line, taking no separator inside a
// quoted field.
func fieldCount(line string, separator byte) int {
	inQuotes, fields := false, 1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			if inQuotes && i+1 < len(line) && line[i+1] == '"' {
				i++ // a quote written twice inside a quoted field
				continue
			}
			inQuotes = !inQuotes
		case separator:
			if !inQuotes {
				fields++
			}
		}
	}
	return fields
}

// isYAML reports a document of top-level keys with keys or list items nested
// under them, or one opened by the document marker.
func isYAML(lines []string) bool {
	if strings.HasPrefix(lines[0], "---") && (len(lines[0]) == 3 || lines[0][3] == ' ') {
		return true
	}

	keys, nested := 0, 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		switch {
		case line[0] == ' ' || line[0] == '\t':
			if yamlKeyLine.MatchString(trimmed) || strings.HasPrefix(trimmed, "- ") {
				nested++
			}
		case yamlKeyLine.MatchString(line):
			keys++
		}
	}
	return keys >= 1 && (nested >= 1 || keys >= 2)
}

// isINI reports lines of key = value (or a [section] header), none of them
// code: an assignment is also how a program starts.
func isINI(lines []string) bool {
	assignments := 0
	for _, line := range lines {
		if codeMark.MatchString(line) {
			return false
		}
		if iniLine.MatchString(line) || iniSection.MatchString(line) {
			assignments++
		}
	}
	return assignments >= 2
}

// isMarkdown scores the marks of Markdown and names it from two on, while a
// text whose lines are mostly something else (numbered sections of prose, a
// line starting with a hash in a config) stays plain.
func isMarkdown(text string, lines []string) bool {
	score := 0
	bullets, ordered := 0, 0
	for _, line := range lines {
		switch {
		case atxHeadingLine.MatchString(line):
			score += 2
		case fenceLine.MatchString(line):
			score += 2
		case mdTableDivider.MatchString(line) && strings.Contains(line, "-") && strings.Count(line, "|") >= 1:
			score += 2
		case mdQuote.MatchString(line):
			score++
		case mdBullet.MatchString(line):
			bullets++
		case mdOrdered.MatchString(line):
			ordered++
		case mdRule.MatchString(line):
			score++
		}
	}
	if bullets >= 2 {
		score += 2
	} else if bullets == 1 {
		score++
	}
	if ordered >= 2 {
		score += 2
	}
	if mdLink.MatchString(text) {
		score += 2
	}
	if mdEmphasis.MatchString(text) {
		score++
	}
	if mdCodeSpan.MatchString(text) {
		score++
	}
	return score >= 2
}

// firstLines returns the first n lines of text with their line endings
// normalised; the result has at least one line.
func firstLines(text string, n int) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return lines
}

// countMatching counts the lines the pattern matches.
func countMatching(lines []string, pattern *regexp.Regexp) int {
	count := 0
	for _, line := range lines {
		if pattern.MatchString(line) {
			count++
		}
	}
	return count
}
