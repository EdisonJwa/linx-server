package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
)

// This file is the Go side of the contract in ui/src/lib/state.ts. The server
// draws one shell per page and writes the page's state as JSON; the app reads
// it before mounting. Every type below mirrors a type there, field for field,
// and the sample states in ui/src/dev/state.ts are the shapes to match.

// Site is the instance's description, carried on every page.
type Site struct {
	Name          string         `json:"name"`
	Path          string         `json:"path"`
	SelifPath     string         `json:"selifPath"`
	URL           string         `json:"url"`
	Auth          string         `json:"auth"`
	ForceRandom   bool           `json:"forceRandom"`
	MaxSize       int64          `json:"maxSize"`
	RemoteUploads bool           `json:"remoteUploads"`
	Expiry        []ExpiryOption `json:"expiry"`
	Nav           []NavLink      `json:"nav"`
}

type ExpiryOption struct {
	Seconds uint64 `json:"seconds"`
	Label   string `json:"label"`

	// Default marks the option the noscript forms preselect, as the old
	// templates selected their last choice. It is not part of the state.
	Default bool `json:"-"`
}

type NavLink struct {
	Href  string `json:"href"`
	Label string `json:"label"`
}

// kindPageState is a page whose state carries nothing but its kind: home,
// paste and API.
type KindPage struct {
	Kind string `json:"kind"`
}

// fileInfoState is one file's facts and, when the server inlines it, its text
// or rendered markdown.
type FileInfo struct {
	Name         string   `json:"name"`
	Size         int64    `json:"size"`
	SizeHuman    string   `json:"sizeHuman"`
	MimeType     string   `json:"mimeType"`
	ExpiryUnix   int64    `json:"expiryUnix"`
	ExpiryHuman  string   `json:"expiryHuman"`
	Sha256       string   `json:"sha256"`
	Kind         string   `json:"kind"`
	DirectURL    string   `json:"directUrl"`
	TorrentURL   string   `json:"torrentUrl"`
	ArchiveFiles []string `json:"archiveFiles"`

	// Content is the file's text for a text or story file, and the sanitized
	// HTML for a markdown file.
	Content  string   `json:"content,omitempty"`
	Language string   `json:"language,omitempty"`
	Lines    []string `json:"lines,omitempty"`

	// ContentHTML is the same sanitized markdown HTML, ready for the noscript
	// page. It is never part of the JSON.
	ContentHTML template.HTML `json:"-"`
	// Extension is the file's extension without its dot ("story" for a story):
	// the type a copy of a text or story file is saved as.
	Extension string `json:"extension,omitempty"`
	// Protected says the file sits behind an access password, which this
	// browser has given. The page's copy form starts a copy of it protected
	// too.
	Protected bool `json:"protected,omitempty"`
}

type FilePage struct {
	Kind string    `json:"kind"`
	File *FileInfo `json:"file"`
}

type AccessPage struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UnlockPath string `json:"unlockPath"`
	Error      string `json:"error,omitempty"`
}

type ErrorPage struct {
	Kind    string `json:"kind"`
	Status  int    `json:"status"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

type CustomPage struct {
	Kind string        `json:"kind"`
	Name string        `json:"name"`
	HTML template.HTML `json:"html"`
}

// appState is the whole payload of the linx-state element.
type AppState struct {
	Page any  `json:"page"`
	Site Site `json:"site"`
}

// jsonReplacer makes marshaled JSON safe inside a <script> element. The
// encoder below leaves HTML unescaped so these replacements are the one place
// that decides; each character becomes a JSON escape, which JSON.parse turns
// back into the original text. U+2028 and U+2029 are escaped too because they
// end a line in older JavaScript parsers even inside a string literal.
var jsonReplacer = strings.NewReplacer(
	"<", `\u003c`,
	">", `\u003e`,
	"&", `\u0026`,
	"\u2028", `\u2028`,
	"\u2029", `\u2029`,
)

// Marshal serializes a page state for the linx-state element. No file
// name, paste or custom page can close the element or start a script: every
// <, > and & is escaped, and the result is still valid JSON.
func Marshal(state AppState) ([]byte, error) {
	var buf bytes.Buffer

	encoder := json.NewEncoder(&buf)
	// Escape only what is needed for JSON; the replacer below is the one that
	// knows the element the text ends up in.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(state); err != nil {
		return nil, err
	}

	encoded := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return []byte(jsonReplacer.Replace(string(encoded))), nil
}
