package markdown

import (
	"strings"
	"testing"
)

// The general markdown suite lives in markdown_test.go. These cases pin the
// sanitizer's handling of the elements that can execute script or restyle a
// page, which the safety-net plan calls out and the existing tests only partly
// cover.

func TestRenderMarkdownRemovesScriptContent(t *testing.T) {
	out := string(Render([]byte("<script>alert(1)</script>")))

	if strings.Contains(strings.ToLower(out), "<script") {
		t.Fatalf("a script tag survived sanitisation: %q", out)
	}
	if strings.Contains(out, "alert(1)") {
		t.Fatalf("script content survived sanitisation: %q", out)
	}
}

func TestRenderMarkdownRemovesStyleElement(t *testing.T) {
	out := string(Render([]byte("<style>body{background:red}</style>")))

	if strings.Contains(strings.ToLower(out), "<style") {
		t.Fatalf("a style tag survived sanitisation: %q", out)
	}
	if strings.Contains(out, "background:red") {
		t.Fatalf("style content survived sanitisation: %q", out)
	}
}
