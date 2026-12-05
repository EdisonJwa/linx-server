package server

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

// TestShellPageKinds draws every page kind through the real router and checks
// the status, the title, the state and the noscript page. One instance is
// enough: each page is reached the way a visitor reaches it.
func TestShellPageKinds(t *testing.T) {
	setupTestConfig(t)

	customDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(customDir, "about_us.md"), []byte("# About us\n\nHello **world**.\n"), 0600); err != nil {
		t.Fatalf("could not write the custom page: %v", err)
	}
	Config.CustomPagesDir = customDir

	mux := setup()
	entry := uiWebFiles().entry()
	if entry.File == "" {
		t.Fatal("the manifest names no entry module")
	}

	routeRequest(mux, "PUT", "/upload/notes.txt", strings.NewReader("A line of text.\n"), nil)
	routeRequest(mux, "PUT", "/upload/report.txt", strings.NewReader("secret body"), map[string]string{
		accessKeyHeaderName: "password1",
	})

	t.Run("home", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET / = %d, want 200", w.Code)
		}
		body := w.Body.String()
		state, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "home" {
			t.Fatalf("page.kind = %v, want home", page["kind"])
		}
		if state.Site.Name != "linx" || state.Site.Path != "/" || state.Site.SelifPath != "selif/" {
			t.Fatalf("site = %+v", state.Site)
		}
		if state.Site.URL != "http://linx.example.org/" {
			t.Fatalf("site.url = %q", state.Site.URL)
		}
		if state.Site.Auth != "none" || state.Site.ForceRandom || state.Site.RemoteUploads {
			t.Fatalf("site auth/flags = %+v", state.Site)
		}
		if state.Site.MaxSize != 1<<20 {
			t.Fatalf("site.maxSize = %d", state.Site.MaxSize)
		}
		if len(state.Site.Expiry) == 0 || state.Site.Expiry[0].Seconds == 0 || state.Site.Expiry[0].Label == "" {
			t.Fatalf("site.expiry = %+v", state.Site.Expiry)
		}
		if len(state.Site.Nav) < 3 || state.Site.Nav[0].Label != "Upload" || state.Site.Nav[0].Href != "/" ||
			state.Site.Nav[1].Label != "Paste" || state.Site.Nav[1].Href != "/paste/" ||
			state.Site.Nav[2].Label != "API" || state.Site.Nav[2].Href != "/API/" {
			t.Fatalf("site.nav = %+v", state.Site.Nav)
		}
		navSeen := false
		for _, link := range state.Site.Nav {
			if link.Href == "/about_us/" && link.Label == "about us" {
				navSeen = true
			}
		}
		if !navSeen {
			t.Fatalf("site.nav does not carry the custom page: %+v", state.Site.Nav)
		}

		// The front page is the upload itself: its no-JavaScript page carries the upload form only,
		// and the paste has a page of its own.
		for _, want := range []string{
			`<form method="post" action="/upload" enctype="multipart/form-data"`,
			`name="file"`,
			`name="expires"`,
			`name="access_key"`,
		} {
			if !strings.Contains(noscript, want) {
				t.Fatalf("the noscript home page does not contain %q", want)
			}
		}
		if !strings.Contains(body, `<script type="module" src="/`+entry.File+`">`) {
			t.Fatalf("the entry module %q is not referenced under the site path", entry.File)
		}
		for _, want := range []string{
			`<link rel="stylesheet" href="/assets/system.css">`,
			`<link rel="stylesheet" href="/assets/ui/cards.css">`,
			`<link rel="stylesheet" href="/assets/motion/motion.css">`,
			`<link rel="stylesheet" href="/assets/backgrounds/backgrounds.css">`,
			`<link rel="stylesheet" href="/assets/layout/layout.css">`,
			`<link rel="stylesheet" href="/assets/icons/icon.css">`,
			`<link rel="stylesheet" href="/assets/app/palette.css">`,
			`<link rel="stylesheet" href="/assets/ui/base.css">`,
			`<link rel="modulepreload" href="/assets/moments/moments.js">`,
			`<link rel="modulepreload" href="/assets/moments/lib.js">`,
			`<link rel="modulepreload" href="/assets/moments/pinned-chapters/moment.js">`,
			`<script src="/assets/app/boot.js"></script>`,
			`<script src="/assets/backgrounds/backgrounds.js"></script>`,
			`<meta property="og:image" content="/share.jpg">`,
			`<meta property="og:url" content="http://linx.example.org/">`,
			`<link rel="icon" href="/favicon.svg" type="image/svg+xml">`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("the home shell does not contain %q", want)
			}
		}
		if len(entry.CSS) > 0 && !strings.Contains(body, `href="/`+entry.CSS[0]+`"`) {
			t.Fatalf("the entry stylesheet %q is not referenced", entry.CSS[0])
		}
		for _, want := range []string{
			`<meta name="twitter:card" content="summary_large_image">`,
			`<meta property="og:image:width" content="1200">`,
			`<meta property="og:image:height" content="630">`,
			`<meta property="og:type" content="website">`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("the home shell does not contain %q", want)
			}
		}
		if stateIdx, moduleIdx := strings.Index(body, `id="linx-state"`), strings.Index(body, `type="module"`); stateIdx < 0 || moduleIdx < 0 || stateIdx > moduleIdx {
			t.Fatalf("the state element does not come before the module (state %d, module %d)", stateIdx, moduleIdx)
		}
		shellTestNoInlineExecutableScript(t, body)
	})

	t.Run("paste", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/paste/", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /paste/ = %d, want 200", w.Code)
		}
		body := w.Body.String()
		_, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx - Paste" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "paste" {
			t.Fatalf("page.kind = %v, want paste", page["kind"])
		}
		for _, want := range []string{`name="content"`, `name="extension"`, `name="expires"`, `name="filename"`} {
			if !strings.Contains(noscript, want) {
				t.Fatalf("the noscript paste page does not contain %q", want)
			}
		}
		shellTestNoInlineExecutableScript(t, body)
	})

	t.Run("file", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/notes.txt", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /notes.txt = %d, want 200", w.Code)
		}
		body := w.Body.String()
		state, page, noscript := shellTestParse(t, body)
		file := shellTestFileState(t, page)

		if title := shellTestTitle(t, body); title != "linx - notes.txt" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "file" {
			t.Fatalf("page.kind = %v, want file", page["kind"])
		}
		if file["name"] != "notes.txt" || file["kind"] != "text" {
			t.Fatalf("file = %v", file)
		}
		if file["content"] != "A line of text.\n" {
			t.Fatalf("file.content = %q", file["content"])
		}
		if file["language"] != "text" {
			t.Fatalf("file.language = %v", file["language"])
		}
		if file["expiryUnix"].(float64) != 0 || file["expiryHuman"] != "" {
			t.Fatalf("file expiry = %v / %q", file["expiryUnix"], file["expiryHuman"])
		}
		if file["sha256"] == "" {
			t.Fatal("file.sha256 is empty")
		}
		if file["directUrl"] != "/selif/notes.txt" || file["torrentUrl"] != "/notes.txt/torrent" {
			t.Fatalf("file urls = %v / %v", file["directUrl"], file["torrentUrl"])
		}
		if file["archiveFiles"] != nil {
			t.Fatalf("file.archiveFiles = %v, want null", file["archiveFiles"])
		}
		if file["extension"] != "txt" {
			t.Fatalf("file.extension = %v, want txt", file["extension"])
		}
		if _, ok := file["protected"]; ok {
			t.Fatalf("a public file is marked protected: %v", file)
		}
		if state.Site.Path != "/" {
			t.Fatalf("site.path = %q", state.Site.Path)
		}
		for _, want := range []string{"A line of text.", `href="/selif/notes.txt"`, `/notes.txt/torrent`, "Save a new copy"} {
			if !strings.Contains(noscript, want) {
				t.Fatalf("the noscript file page does not contain %q", want)
			}
		}
		// a copy of a public file needs no password, so the field is the visitor's choice
		if !strings.Contains(noscript, `<input id="file-access-key" name="access_key" type="password" autocomplete="off" minlength="8">`) {
			t.Fatalf("the noscript copy form's password field is not optional: %q", noscript)
		}
		shellTestNoInlineExecutableScript(t, body)
	})

	t.Run("access", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/report.txt", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /report.txt without a key = %d, want the 200 unlock page", w.Code)
		}
		body := w.Body.String()
		_, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx - Password protected file" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "access" || page["name"] != "report.txt" || page["unlockPath"] != "/report.txt" {
			t.Fatalf("page = %v", page)
		}
		if _, ok := page["error"]; ok {
			t.Fatalf("a first visit shows an error: %v", page)
		}
		if _, ok := page["file"]; ok {
			t.Fatalf("the access state carries the file: %v", page)
		}
		if !strings.Contains(noscript, `name="access_key"`) || !strings.Contains(noscript, `action="/report.txt"`) {
			t.Fatalf("the noscript access page does not carry the unlock form: %q", noscript)
		}
		shellTestNoInlineExecutableScript(t, body)
	})

	t.Run("error", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/no-such-file.txt", nil, nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("GET a missing file = %d, want 404", w.Code)
		}
		body := w.Body.String()
		_, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx - 404 Not Found" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "error" || page["status"].(float64) != 404 || page["title"] != "404 Not Found" {
			t.Fatalf("page = %v", page)
		}
		if !strings.Contains(noscript, "404 Not Found") {
			t.Fatalf("the noscript error page does not carry the error: %q", noscript)
		}
		shellTestNoInlineExecutableScript(t, body)
	})

	t.Run("api", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/API/", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /API/ = %d, want 200", w.Code)
		}
		body := w.Body.String()
		_, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx - API" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "api" {
			t.Fatalf("page.kind = %v, want api", page["kind"])
		}
		for _, want := range []string{
			"Linx-Delete-Key",
			"extension=auto",
			"the type is read from the text: json, html, xml, log, env, yaml, ini, csv, md, a script from its shebang, else txt",
			"http://linx.example.org/upload/",
		} {
			if !strings.Contains(noscript, want) {
				t.Fatalf("the noscript API page does not contain %q", want)
			}
		}
		shellTestNoInlineExecutableScript(t, body)

		// An instance that takes keys names the header on the same page.
		oldAuthFile := Config.AuthFile
		Config.AuthFile = "authfile-placeholder"
		t.Cleanup(func() { Config.AuthFile = oldAuthFile })

		keyed := httptest.NewRecorder()
		apiDocHandler(keyed, httptest.NewRequest("GET", "/API/", nil))
		if !strings.Contains(keyed.Body.String(), "Linx-Api-Key") {
			t.Fatal("the API page of a keyed instance does not name the Linx-Api-Key header")
		}
	})

	t.Run("custom", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/about_us", nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /about_us = %d, want 200", w.Code)
		}
		body := w.Body.String()
		_, page, noscript := shellTestParse(t, body)

		if title := shellTestTitle(t, body); title != "linx - about us" {
			t.Fatalf("title = %q", title)
		}
		if page["kind"] != "custom" || page["name"] != "about us" {
			t.Fatalf("page = %v", page)
		}
		html, _ := page["html"].(string)
		if !strings.Contains(html, "<h1>About us</h1>") || !strings.Contains(html, "<strong>world</strong>") {
			t.Fatalf("page.html = %q", html)
		}
		if !strings.Contains(noscript, "<h1>About us</h1>") {
			t.Fatalf("the noscript custom page does not carry the rendered markdown: %q", noscript)
		}
		shellTestNoInlineExecutableScript(t, body)
	})

}

// TestShellFileKinds checks the file kinds the server derives, including the
// old inline limits: a file at or over maxDisplayFileSizeBytes stays a plain
// download.
func TestShellFileKinds(t *testing.T) {
	serveTestConfig(t)

	cases := []struct {
		name     string
		fileName string
		meta     backends.Metadata
		content  string
		wantKind string
		wantText string
		wantLang string
		wantLine []string
		wantArch []string
	}{
		{
			name:     "image",
			fileName: "photo.png",
			meta:     backends.Metadata{Mimetype: "image/png", Expiry: expiry.NeverExpire},
			wantKind: "image",
		},
		{
			name:     "video",
			fileName: "clip.mp4",
			meta:     backends.Metadata{Mimetype: "video/mp4", Expiry: expiry.NeverExpire},
			wantKind: "video",
		},
		{
			name:     "audio",
			fileName: "sound.ogg",
			meta:     backends.Metadata{Mimetype: "audio/ogg", Expiry: expiry.NeverExpire},
			wantKind: "audio",
		},
		{
			name:     "pdf",
			fileName: "report.pdf",
			meta:     backends.Metadata{Mimetype: "application/pdf", Expiry: expiry.NeverExpire},
			wantKind: "pdf",
		},
		{
			name:     "markdown",
			fileName: "readme.md",
			meta:     backends.Metadata{Mimetype: "text/plain", Size: 12, Expiry: expiry.NeverExpire},
			content:  "# Title\n\nBody\n",
			wantKind: "markdown",
			wantText: "<h1>Title</h1>",
		},
		{
			name:     "story",
			fileName: "tale.story",
			meta:     backends.Metadata{Mimetype: "text/plain", Size: 13, Expiry: expiry.NeverExpire},
			content:  ">quote\nplain\n",
			wantKind: "story",
			wantText: ">quote\nplain\n",
			wantLine: []string{">quote", "plain", ""},
		},
		{
			name:     "code",
			fileName: "main.go",
			meta:     backends.Metadata{Mimetype: "text/plain", Size: 5, Expiry: expiry.NeverExpire},
			content:  "hello",
			wantKind: "text",
			wantText: "hello",
			wantLang: "go",
		},
		{
			name:     "plain file",
			fileName: "bundle.tar.gz",
			meta:     backends.Metadata{Mimetype: "application/gzip", Size: 9, Expiry: expiry.NeverExpire},
			wantKind: "file",
			wantArch: []string{"one.txt", "two.txt"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := &serveFakeBackend{
				meta:   tc.meta,
				reader: io.NopCloser(strings.NewReader(tc.content)),
			}
			if tc.wantArch != nil {
				fakeMeta := tc.meta
				fakeMeta.ArchiveFiles = tc.wantArch
				backend.meta = fakeMeta
			}

			w := serveDisplayResponse(t, backend, tc.fileName, backend.meta)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %q)", w.Code, w.Body.String())
			}
			body := w.Body.String()
			_, page, noscript := shellTestParse(t, body)
			file := shellTestFileState(t, page)

			if file["kind"] != tc.wantKind {
				t.Fatalf("file.kind = %v, want %s", file["kind"], tc.wantKind)
			}
			if tc.wantText != "" {
				if content, _ := file["content"].(string); !strings.Contains(content, tc.wantText) {
					t.Fatalf("file.content = %q, want it to contain %q", content, tc.wantText)
				}
				if tc.wantLine == nil && !strings.Contains(noscript, tc.wantText) {
					t.Fatalf("the noscript page does not show the content: %q", noscript)
				}
			}
			if tc.wantLang != "" && file["language"] != tc.wantLang {
				t.Fatalf("file.language = %v, want %s", file["language"], tc.wantLang)
			}
			if tc.wantLine != nil {
				lines, ok := file["lines"].([]any)
				if !ok || len(lines) != len(tc.wantLine) {
					t.Fatalf("file.lines = %v, want %v", file["lines"], tc.wantLine)
				}
				for i, want := range tc.wantLine {
					if lines[i] != want {
						t.Fatalf("file.lines[%d] = %v, want %q", i, lines[i], want)
					}
					if want != "" && !strings.Contains(noscript, html.EscapeString(want)) {
						t.Fatalf("the noscript story does not show the line %q", want)
					}
				}
			}
			if tc.wantArch != nil {
				arch, ok := file["archiveFiles"].([]any)
				if !ok || len(arch) != len(tc.wantArch) {
					t.Fatalf("file.archiveFiles = %v, want %v", file["archiveFiles"], tc.wantArch)
				}
				for _, entry := range tc.wantArch {
					if !strings.Contains(noscript, entry) {
						t.Fatalf("the noscript page does not list archive entry %q", entry)
					}
				}
			}
			shellTestNoInlineExecutableScript(t, body)
		})
	}

	t.Run("oversized text stays a download", func(t *testing.T) {
		reader := &serveTrackingReadCloser{Reader: strings.NewReader("should not be read")}
		backend := &serveFakeBackend{
			meta:   backends.Metadata{Size: maxDisplayFileSizeBytes + 1, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
			reader: reader,
		}

		w := serveDisplayResponse(t, backend, "big.txt", backend.meta)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		_, page, _ := shellTestParse(t, w.Body.String())
		file := shellTestFileState(t, page)
		if file["kind"] != "file" {
			t.Fatalf("file.kind = %v, want file", file["kind"])
		}
		if _, ok := file["content"]; ok {
			t.Fatal("the oversized file's content is in the state")
		}
	})

	t.Run("text with an expiry carries both forms of it", func(t *testing.T) {
		backend := &serveFakeBackend{
			meta:   backends.Metadata{Size: 5, Mimetype: "text/plain", Expiry: time.Now().Add(time.Hour)},
			reader: io.NopCloser(strings.NewReader("hello")),
		}
		w := serveDisplayResponse(t, backend, "expiring.txt", backend.meta)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		_, page, _ := shellTestParse(t, w.Body.String())
		file := shellTestFileState(t, page)
		if file["expiryUnix"].(float64) <= 0 {
			t.Fatalf("file.expiryUnix = %v, want a unix timestamp", file["expiryUnix"])
		}
		if file["expiryHuman"] == "" {
			t.Fatal("file.expiryHuman is empty for an expiring file")
		}
	})
}

// TestShellNoscriptFormsSubmit posts the fields the noscript pages draw and
// checks the server accepts them: a multipart file with the randomize and
// expiry choices, and a paste with extension=auto.
func TestShellNoscriptFormsSubmit(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "from-the-form.txt")
	if err != nil {
		t.Fatalf("could not build the multipart form: %v", err)
	}
	if _, err := part.Write([]byte("from the noscript form")); err != nil {
		t.Fatalf("could not write the multipart form: %v", err)
	}
	_ = writer.WriteField("expires", "0")
	_ = writer.WriteField("randomize", "true")
	_ = writer.WriteField("access_key", "formpassword")
	if err := writer.Close(); err != nil {
		t.Fatalf("could not close the multipart form: %v", err)
	}

	req := httptest.NewRequest("POST", "/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Referer", Config.SiteURL)
	req.Header.Set("Origin", strings.TrimSuffix(Config.SiteURL, "/"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("multipart upload = %d, want 303 (body: %q)", w.Code, w.Body.String())
	}
	location := w.Header().Get("Location")
	if !strings.HasPrefix(location, "/") || !strings.HasSuffix(location, ".txt") {
		t.Fatalf("multipart upload Location = %q, want the randomized .txt page", location)
	}

	// The randomize field wins over the supplied name, so the file is not
	// under "from-the-form.txt".
	if w := routeRequest(mux, "GET", "/from-the-form.txt", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("GET /from-the-form.txt = %d, want 404 after a randomized upload", w.Code)
	}

	paste := url.Values{}
	paste.Set("content", `{"auto":true}`)
	paste.Set("extension", "auto")
	paste.Set("expires", "0")
	pasteReq := httptest.NewRequest("POST", "/upload", strings.NewReader(paste.Encode()))
	pasteReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	pasteReq.Header.Set("Referer", Config.SiteURL)
	pasteReq.Header.Set("Origin", strings.TrimSuffix(Config.SiteURL, "/"))
	pasteW := httptest.NewRecorder()
	mux.ServeHTTP(pasteW, pasteReq)

	if pasteW.Code != http.StatusSeeOther {
		t.Fatalf("paste upload = %d, want 303 (body: %q)", pasteW.Code, pasteW.Body.String())
	}
	if location := pasteW.Header().Get("Location"); !strings.HasSuffix(location, ".json") {
		t.Fatalf("paste upload Location = %q, want the type read from the text (.json)", location)
	}
}

// TestShellStateJSONSafety closes the state element on every payload the site
// can store: a paste with a closing script tag, and a file name with <, > and &.
func TestShellStateJSONSafety(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	payload := `</script><script>alert(1)</script>`
	form := url.Values{}
	form.Set("content", payload)
	form.Set("extension", "txt")
	form.Set("expires", "0")

	req := httptest.NewRequest("POST", "/upload/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", Config.SiteURL)
	req.Header.Set("Origin", strings.TrimSuffix(Config.SiteURL, "/"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("paste upload = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}

	var uploaded struct {
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("upload response is not JSON: %v", err)
	}

	paste := routeRequest(mux, "GET", "/"+uploaded.Filename, nil, nil)
	if paste.Code != http.StatusOK {
		t.Fatalf("GET /%s = %d, want 200", uploaded.Filename, paste.Code)
	}
	pasteBody := paste.Body.String()
	if strings.Contains(pasteBody, "<script>alert(1)</script>") {
		t.Fatal("the paste closed the state element and started a script")
	}
	_, page, _ := shellTestParse(t, pasteBody)
	file := shellTestFileState(t, page)
	if file["content"] != payload {
		t.Fatalf("the paste did not round-trip: %q", file["content"])
	}

	// One state element plus the two kit scripts in the head and the entry
	// module: no fifth script appeared from the payload.
	if got := strings.Count(pasteBody, "<script"); got != 4 {
		t.Fatalf("the paste page has %d script elements, want 4", got)
	}
	shellTestNoInlineExecutableScript(t, pasteBody)

	// A file name with the same characters: the display handler is called
	// directly because the route only accepts the stored (sanitized) names.
	oddName := "a<b>&c.bin"
	odd := httptest.NewRecorder()
	oddReq := httptest.NewRequest("GET", "/file.bin", nil)
	fileDisplayHandler(odd, oddReq, oddName, backends.Metadata{
		Mimetype: "application/octet-stream",
		Size:     3,
		Expiry:   expiry.NeverExpire,
	})
	if odd.Code != http.StatusOK {
		t.Fatalf("odd file page = %d, want 200", odd.Code)
	}
	oddBody := odd.Body.String()
	if strings.Contains(oddBody, oddName) {
		t.Fatalf("the file name is unescaped in the document: %q", oddBody)
	}
	if got := strings.Count(oddBody, "<script"); got != 4 {
		t.Fatalf("the odd-name page has %d script elements, want 4", got)
	}
	_, oddPage, _ := shellTestParse(t, oddBody)
	if got := shellTestFileState(t, oddPage)["name"]; got != oddName {
		t.Fatalf("file.name = %q, want %q", got, oddName)
	}
	shellTestNoInlineExecutableScript(t, oddBody)

	// U+2028 is a line terminator to old JavaScript parsers; it must reach the
	// state only as an escape and come back unchanged.
	lineSeparator := "before\u2028after"
	routeRequest(mux, "PUT", "/upload/separator.txt", strings.NewReader(lineSeparator), nil)
	sep := routeRequest(mux, "GET", "/separator.txt", nil, nil)
	if sep.Code != http.StatusOK {
		t.Fatalf("GET /separator.txt = %d, want 200", sep.Code)
	}
	if !strings.Contains(sep.Body.String(), `\u2028`) {
		t.Fatal("U+2028 was not escaped in the document")
	}
	_, sepPage, _ := shellTestParse(t, sep.Body.String())
	if got := shellTestFileState(t, sepPage)["content"]; got != lineSeparator {
		t.Fatalf("U+2028 did not round-trip: %q", got)
	}
}

// TestShellAccessPageDoesNotLeak checks that the unlock page a visitor gets
// before typing the password carries neither the content nor the file's
// metadata.
func TestShellAccessPageDoesNotLeak(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	name := "protected-" + generateBarename() + ".txt"
	content := strings.Repeat("z", 4321)
	routeRequest(mux, "PUT", "/upload/"+name, strings.NewReader(content), map[string]string{
		accessKeyHeaderName: "password1",
		"Linx-Expiry":       "3600",
	})

	metadata, err := storageBackend.Head(name)
	if err != nil {
		t.Fatalf("Head(%s) = %v", name, err)
	}
	if metadata.Sha256sum == "" {
		t.Fatal("the stored file has no sha256")
	}

	w := routeRequest(mux, "GET", "/"+name, nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s without a key = %d, want 200", name, w.Code)
	}
	body := w.Body.String()
	state, page, noscript := shellTestParse(t, body)

	if page["kind"] != "access" {
		t.Fatalf("page.kind = %v, want access", page["kind"])
	}
	if _, ok := page["file"]; ok {
		t.Fatalf("the access page carries a file object: %v", page)
	}

	pageJSON, _ := json.Marshal(page)
	for _, secret := range []string{content, metadata.Sha256sum, "4321"} {
		if strings.Contains(string(pageJSON), secret) {
			t.Fatalf("the page state leaks %q: %s", secret, pageJSON)
		}
		if strings.Contains(noscript, secret) {
			t.Fatalf("the noscript page leaks %q: %s", secret, noscript)
		}
	}
	if len(state.Site.Expiry) == 0 {
		t.Fatal("the site state lost its expiry choices")
	}
	if !strings.Contains(noscript, `name="access_key"`) {
		t.Fatalf("the noscript page has no unlock form: %q", noscript)
	}
}

// TestShellSitePath checks every URL the shell writes starts with the
// instance's prefix, including the state's file URLs.
func TestShellSitePath(t *testing.T) {
	setupTestConfig(t)
	Config.SiteURL = "http://linx.example.org/linx/"
	mux := setup()

	entry := uiWebFiles().entry()

	routeRequest(mux, "PUT", "/linx/upload/prefixed.txt", strings.NewReader("prefixed"), nil)

	w := routeRequest(mux, "GET", "/linx/prefixed.txt", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /linx/prefixed.txt = %d, want 200", w.Code)
	}
	body := w.Body.String()
	state, page, _ := shellTestParse(t, body)
	file := shellTestFileState(t, page)

	if state.Site.Path != "/linx/" || state.Site.URL != "http://linx.example.org/linx/" {
		t.Fatalf("site = %+v", state.Site)
	}
	if file["directUrl"] != "/linx/selif/prefixed.txt" {
		t.Fatalf("file.directUrl = %v", file["directUrl"])
	}
	if file["torrentUrl"] != "/linx/prefixed.txt/torrent" {
		t.Fatalf("file.torrentUrl = %v", file["torrentUrl"])
	}
	if state.Site.Nav[0].Href != "/linx/" || state.Site.Nav[1].Href != "/linx/paste/" || state.Site.Nav[2].Href != "/linx/API/" {
		t.Fatalf("site.nav = %+v", state.Site.Nav)
	}

	for _, want := range []string{
		`<script type="module" src="/linx/` + entry.File + `">`,
		`<link rel="stylesheet" href="/linx/assets/system.css">`,
		`<link rel="modulepreload" href="/linx/assets/moments/moments.js">`,
		`<link rel="icon" href="/linx/favicon.svg" type="image/svg+xml">`,
		`<meta property="og:image" content="/linx/share.jpg">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the prefixed shell does not contain %q", want)
		}
	}

	home := routeRequest(mux, "GET", "/linx/", nil, nil)
	if home.Code != http.StatusOK {
		t.Fatalf("GET /linx/ = %d, want 200", home.Code)
	}
	if !strings.Contains(home.Body.String(), `<meta property="og:url" content="http://linx.example.org/linx/">`) {
		t.Fatal("the home page does not carry its og:url")
	}
}

// TestShellNavUnderHeaderAuth: an instance that takes keys only as a header
// sends the home and paste pages to the API page, so its navigation must not
// offer them; with HTTP Basic it does.
func TestShellNavUnderHeaderAuth(t *testing.T) {
	setupTestConfig(t)
	Config.AuthFile = writeAuthFile(t, "secret")

	mux := setup()
	state, _, noscript := shellTestParse(t, routeRequest(mux, "GET", "/API/", nil, nil).Body.String())
	if len(state.Site.Nav) != 1 || state.Site.Nav[0].Label != "API" || state.Site.Nav[0].Href != "/API/" {
		t.Fatalf("site.nav under header auth = %+v, want the API link alone", state.Site.Nav)
	}
	if strings.Contains(noscript, `href="/"`) && strings.Contains(noscript, `href="/paste/"`) {
		t.Fatalf("the noscript navigation offers the upload and paste pages under header auth: %q", noscript)
	}
	if w := routeRequest(mux, "GET", "/", nil, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("GET / under header auth = %d, want 303 to the API page", w.Code)
	}

	Config.BasicAuth = true
	state, _, _ = shellTestParse(t, routeRequest(setup(), "GET", "/", nil, nil).Body.String())
	if state.Site.Auth != "basic" || len(state.Site.Nav) < 3 || state.Site.Nav[0].Label != "Upload" || state.Site.Nav[1].Label != "Paste" {
		t.Fatalf("site.nav under basic auth = %+v (auth %q)", state.Site.Nav, state.Site.Auth)
	}
}

// TestShellProtectedFileCopyForm: the page of a protected text file says that
// it is protected, and its form for a new copy takes a password for the copy
// before it can be saved. A copy must never lose its file's protection by
// oversight.
func TestShellProtectedFileCopyForm(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected text", "k1")

	w := doAccessKeyRequest(t, mux, "/"+name, map[string]string{accessKeyHeaderName: "k1"}, nil, false)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s with its key = %d, want 200 (body: %q)", name, w.Code, w.Body.String())
	}
	body := w.Body.String()
	_, page, noscript := shellTestParse(t, body)
	file := shellTestFileState(t, page)

	if page["kind"] != "file" || file["kind"] != "text" || file["content"] != "protected text" {
		t.Fatalf("the unlocked file's page = %v", page)
	}
	if file["protected"] != true || file["extension"] != "txt" {
		t.Fatalf("file.protected / file.extension = %v / %v, want true / txt", file["protected"], file["extension"])
	}
	for _, want := range []string{
		"Save a new copy",
		`<input id="file-access-key" name="access_key" type="password" autocomplete="off" minlength="8" required aria-describedby="file-access-key-hint">`,
		`<span class="field__hint" id="file-access-key-hint">This file is protected, so the copy is too: write a password of at least 8 characters for it.</span>`,
		`<textarea id="file-content" name="content" required>protected text</textarea>`,
	} {
		if !strings.Contains(noscript, want) {
			t.Fatalf("the noscript copy form of a protected file does not contain %q", want)
		}
	}
	shellTestNoInlineExecutableScript(t, body)
}

// TestAccessPageWordsARefusedPassword: the page a person reads after a wrong
// password says so in its own words and marks the field; a script is answered
// in the API's words, which clients match on.
func TestAccessPageWordsARefusedPassword(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected text", "right")

	w := doAccessKeyRequest(t, mux, "/"+name, map[string]string{accessKeyHeaderName: "wrong"}, nil, false)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s with a wrong key = %d, want the 200 unlock page", name, w.Code)
	}
	body := w.Body.String()
	_, page, noscript := shellTestParse(t, body)
	if page["error"] != "Incorrect password. Try again." {
		t.Fatalf("page.error = %v", page["error"])
	}
	for _, want := range []string{
		"Incorrect password. Try again.",
		`aria-invalid="true" aria-describedby="access-key-error"`,
		`<span class="field__error" id="access-key-error" role="alert">Incorrect password. Try again.</span>`,
	} {
		if !strings.Contains(noscript, want) {
			t.Fatalf("the noscript access page after a wrong password does not contain %q", want)
		}
	}
	if strings.Contains(body, errInvalidAccessKey.Error()) {
		t.Fatalf("the page speaks the API's words to a person: %q", body)
	}

	w = doAccessKeyRequest(t, mux, "/"+name, map[string]string{accessKeyHeaderName: "wrong", "Accept": "application/json"}, nil, false)
	var payload map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, w.Body.String())
	}
	if payload["error"] != errInvalidAccessKey.Error() {
		t.Fatalf("JSON error = %q, want %q", payload["error"], errInvalidAccessKey.Error())
	}
}
