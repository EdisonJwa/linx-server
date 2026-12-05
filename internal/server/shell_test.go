package server

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// Helpers shared by the shell tests: read the state JSON, the <noscript> block
// and the <title> out of a rendered document, and check that the document
// carries no executable script it should not.

var (
	shellStateElementRe = regexp.MustCompile(`(?s)<script type="application/json" id="linx-state">(.*?)</script>`)
	shellNoscriptRe     = regexp.MustCompile(`(?s)<noscript>(.*?)</noscript>`)
	shellTitleRe        = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	shellScriptTagRe    = regexp.MustCompile(`(?is)<script\b[^>]*>`)
)

type shellTestExpiry struct {
	Seconds uint64 `json:"seconds"`
	Label   string `json:"label"`
}

type shellTestNav struct {
	Href  string `json:"href"`
	Label string `json:"label"`
}

type shellTestSite struct {
	Name          string            `json:"name"`
	Path          string            `json:"path"`
	SelifPath     string            `json:"selifPath"`
	URL           string            `json:"url"`
	Auth          string            `json:"auth"`
	ForceRandom   bool              `json:"forceRandom"`
	MaxSize       int64             `json:"maxSize"`
	RemoteUploads bool              `json:"remoteUploads"`
	Expiry        []shellTestExpiry `json:"expiry"`
	Nav           []shellTestNav    `json:"nav"`
}

type shellTestState struct {
	Page map[string]any `json:"page"`
	Site shellTestSite  `json:"site"`
}

// shellTestParse returns the decoded state, its page object and the noscript
// markup of a rendered document.
func shellTestParse(t *testing.T, body string) (shellTestState, map[string]any, string) {
	t.Helper()

	match := shellStateElementRe.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("the document carries no linx-state element: %q", body)
	}

	var state shellTestState
	if err := json.Unmarshal([]byte(match[1]), &state); err != nil {
		t.Fatalf("linx-state is not valid JSON: %v (%q)", err, match[1])
	}
	if state.Page == nil {
		t.Fatalf("linx-state has no page: %q", match[1])
	}

	noscript := ""
	if m := shellNoscriptRe.FindStringSubmatch(body); m != nil {
		noscript = m[1]
	}

	return state, state.Page, noscript
}

// shellTestTitle returns the document title.
func shellTestTitle(t *testing.T, body string) string {
	t.Helper()

	match := shellTitleRe.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("the document has no title: %q", body)
	}
	return match[1]
}

// shellTestNoInlineExecutableScript fails when the document holds a script
// without src that is not the JSON state, or an inline event handler.
func shellTestNoInlineExecutableScript(t *testing.T, body string) {
	t.Helper()

	for _, tag := range shellScriptTagRe.FindAllString(body, -1) {
		lower := strings.ToLower(tag)
		if strings.Contains(lower, `type="application/json"`) {
			continue
		}
		if strings.Contains(lower, "src=") {
			continue
		}
		t.Fatalf("the document has an inline executable script: %s", tag)
	}

	handlerRe := regexp.MustCompile(`(?is)<[a-z][^>]*\son[a-z]+\s*=`)
	if tag := handlerRe.FindString(body); tag != "" {
		t.Fatalf("the document has an inline event handler: %s", tag)
	}
}

// shellTestFileState returns the file object of a file page state.
func shellTestFileState(t *testing.T, page map[string]any) map[string]any {
	t.Helper()

	file, ok := page["file"].(map[string]any)
	if !ok {
		t.Fatalf("the page state has no file object: %v", page)
	}
	return file
}
