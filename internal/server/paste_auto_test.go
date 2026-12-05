package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The paste route reads the type from the text when asked to, the way a
// script that posts a paste would.
func TestPasteWithAutoExtension(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	cases := []struct {
		name       string
		content    string
		extension  string
		wantSuffix string
	}{
		{"json read from the text", `{"a": [1, 2]}`, "auto", ".json"},
		{"markdown read from the text", "# Title\n\n- one\n- two\n", "auto", ".md"},
		{"plain text stays txt", "just words\n", "auto", ".txt"},
		{"a given extension wins", "# Not markdown\n", "go", ".go"},
		{"no extension is txt", "# Heading\n", "", ".txt"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"content": {tc.content}, "filename": {"notes"}, "expires": {"60"}}
			if tc.extension != "" {
				form.Set("extension", tc.extension)
			}
			req := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			// A POST from a script names itself, as linx-client and the API page show.
			req.Header.Set("X-Requested-With", "curl")
			req.Header.Set("Accept", "application/json")

			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("POST /upload = %d, want 200 (body: %q)", w.Code, w.Body.String())
			}

			var result struct {
				Filename string `json:"filename"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatalf("response is not JSON: %v (%q)", err, w.Body.String())
			}
			if !strings.HasSuffix(result.Filename, tc.wantSuffix) {
				t.Fatalf("filename = %q, want it to end with %s", result.Filename, tc.wantSuffix)
			}
		})
	}
}
