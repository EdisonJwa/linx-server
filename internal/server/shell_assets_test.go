package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

// TestShellAssetsServed checks the built interface's routes: the types, the
// cache headers, the validators, the module under app/, the kit under assets/,
// and the icon.
func TestShellAssetsServed(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	web := uiWebFiles()
	entry := web.entry()
	if entry.File == "" {
		t.Fatal("the manifest names no entry module")
	}

	cases := []struct {
		name         string
		target       string
		key          string
		contentType  string
		cacheControl string
		immutable    bool
		wantETag     bool
	}{
		{"entry module", "/" + entry.File, entry.File, "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", true, false},
		{"kit stylesheet", "/assets/system.css", "assets/system.css", "text/css; charset=utf-8", "public, max-age=3600", false, true},
		{"kit app script", "/assets/app/boot.js", "assets/app/boot.js", "text/javascript; charset=utf-8", "public, max-age=3600", false, true},
		{"kit moment script", "/assets/moments/moments.js", "assets/moments/moments.js", "text/javascript; charset=utf-8", "public, max-age=3600", false, true},
		{"icon", "/favicon.svg", "favicon.svg", "image/svg+xml", "public, max-age=3600", false, true},
		{"robots", "/robots.txt", "robots.txt", "text/plain; charset=utf-8", "public, max-age=3600", false, true},
	}

	if len(entry.CSS) > 0 {
		cases = append(cases, struct {
			name         string
			target       string
			key          string
			contentType  string
			cacheControl string
			immutable    bool
			wantETag     bool
		}{"entry stylesheet", "/" + entry.CSS[0], entry.CSS[0], "text/css; charset=utf-8", "public, max-age=31536000, immutable", true, false})
	}

	if len(entry.Assets) > 0 {
		font := entry.Assets[0]
		cases = append(cases, struct {
			name         string
			target       string
			key          string
			contentType  string
			cacheControl string
			immutable    bool
			wantETag     bool
		}{"font", "/" + font, font, "font/woff2", "public, max-age=31536000, immutable", true, false})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := routeRequest(mux, "GET", tc.target, nil, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (body: %q)", tc.target, w.Code, w.Body.String())
			}
			want := tc.contentType
			if tc.key == "robots.txt" {
				want = "text/plain; charset=utf-8"
			}
			if got := w.Header().Get("Content-Type"); got != want {
				t.Fatalf("GET %s Content-Type = %q, want %q", tc.target, got, want)
			}
			if got := w.Header().Get("Cache-Control"); got != tc.cacheControl {
				t.Fatalf("GET %s Cache-Control = %q, want %q", tc.target, got, tc.cacheControl)
			}
			if tc.immutable {
				if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
					t.Fatalf("GET %s is not immutable: %q", tc.target, got)
				}
			}
			if got := w.Header().Get("Etag") != ""; got != tc.wantETag {
				t.Fatalf("GET %s Etag present = %v, want %v", tc.target, got, tc.wantETag)
			}
			if !tc.wantETag {
				if got := w.Header().Get("Etag"); got != "" {
					t.Fatalf("GET %s has an Etag %q, want none", tc.target, got)
				}
			}
			if w.Body.String() != string(web.files[tc.key].body) {
				t.Fatalf("GET %s did not return the embedded bytes", tc.target)
			}
			if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff", tc.target, got)
			}
		})
	}

	t.Run("robots text is the old file", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/robots.txt", nil, nil)
		if w.Body.String() != robotsTxt {
			t.Fatalf("robots.txt = %q, want %q", w.Body.String(), robotsTxt)
		}
	})

	t.Run("Etag is the content's SHA-256", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/assets/system.css", nil, nil)
		sum := sha256.Sum256(w.Body.Bytes())
		want := `"` + hex.EncodeToString(sum[:]) + `"`
		if got := w.Header().Get("Etag"); got != want {
			t.Fatalf("Etag = %q, want %q", got, want)
		}
	})

	t.Run("304 on a matching If-None-Match", func(t *testing.T) {
		first := routeRequest(mux, "GET", "/assets/system.css", nil, nil)
		etag := first.Header().Get("Etag")
		if etag == "" {
			t.Fatal("the stylesheet has no Etag")
		}

		second := routeRequest(mux, "GET", "/assets/system.css", nil, map[string]string{
			"If-None-Match": etag,
		})
		if second.Code != http.StatusNotModified {
			t.Fatalf("conditional GET = %d, want 304", second.Code)
		}
		if second.Body.Len() != 0 {
			t.Fatal("the 304 carries a body")
		}
		if got := second.Header().Get("Cache-Control"); got != "public, max-age=3600" {
			t.Fatalf("the 304 Cache-Control = %q", got)
		}
	})

	t.Run("200 on a stale If-None-Match", func(t *testing.T) {
		w := routeRequest(mux, "GET", "/assets/system.css", nil, map[string]string{
			"If-None-Match": `"stale"`,
		})
		if w.Code != http.StatusOK {
			t.Fatalf("GET with a stale validator = %d, want 200", w.Code)
		}
	})

	t.Run("HEAD has headers and no body", func(t *testing.T) {
		w := routeRequest(mux, "HEAD", "/"+entry.File, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("HEAD %s = %d, want 200", entry.File, w.Code)
		}
		if w.Body.Len() != 0 {
			t.Fatal("HEAD returned a body")
		}
		if w.Header().Get("Content-Length") == "" {
			t.Fatal("HEAD did not set Content-Length")
		}
	})
}

// TestShellAssetsAre404 covers everything the route must not serve: traversal,
// the build's own manifest, its index, directories and unclean names.
func TestShellAssetsAre404(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	targets := []struct {
		name   string
		target string
	}{
		{"dot segment to go.mod", "/assets/../go.mod"},
		{"encoded dot segments", "/assets/%2e%2e/go.mod"},
		{"encoded slash to go.mod", "/assets/..%2fgo.mod"},
		{"backslash traversal", `/assets/..\go.mod`},
		{"nul byte", "/assets/robots.txt%00.png"},
		{"empty name", "/assets/"},
		{"subtree without slash", "/assets"},
		{"app subtree without slash", "/app"},
		{"index of the build", "/index.html"},
		{"assets index", "/assets/index.html"},
		{"manifest", "/.vite/manifest.json"},
		{"manifest under assets", "/assets/.vite/manifest.json"},
		{"app traversal", "/app/../go.mod"},
		{"unknown asset", "/assets/not-a-file.css"},
		{"old static route", "/static/css/linx.css"},
		{"old favicon", "/favicon.ico"},
	}

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			w := routeRequest(mux, "GET", tc.target, nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404 (body: %q)", tc.target, w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, `"index.html"`) {
				t.Fatalf("GET %s returned the manifest", tc.target)
			}
			if strings.Contains(body, "module github.com/andreimarcu/linx-server") {
				t.Fatalf("GET %s returned go.mod", tc.target)
			}
			if !strings.Contains(body, `"status":404`) {
				t.Fatalf("GET %s did not render the site 404 page: %q", tc.target, body)
			}
		})
	}
}

// TestShellAssetsUnderSitePath checks the same routes behind a path prefix.
func TestShellAssetsUnderSitePath(t *testing.T) {
	setupTestConfig(t)
	Config.SiteURL = "http://linx.example.org/linx/"
	mux := setup()

	entry := uiWebFiles().entry()

	for _, target := range []string{
		"/linx/assets/system.css",
		"/linx/favicon.svg",
		"/linx/robots.txt",
		"/linx/" + entry.File,
	} {
		t.Run("served "+target, func(t *testing.T) {
			w := routeRequest(mux, "GET", target, nil, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", target, w.Code)
			}
		})
	}

	for _, target := range []string{
		"/assets/system.css",
		"/linx/assets/../go.mod",
		"/linx/assets/",
		"/linx/.vite/manifest.json",
	} {
		t.Run("not found "+target, func(t *testing.T) {
			w := routeRequest(mux, "GET", target, nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404 (body: %q)", target, w.Code, w.Body.String())
			}
		})
	}
}

// TestShellShareImageIsOptional checks the coordinator's link-preview image:
// the tag is always emitted, and the file is served when the build carries it.
func TestShellShareImageIsOptional(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	w := routeRequest(mux, "GET", "/", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), `<meta property="og:image" content="/share.jpg">`) {
		t.Fatal("the home page does not name share.jpg")
	}

	share := routeRequest(mux, "GET", "/share.jpg", nil, nil)
	if _, built := uiWebFiles().files["share.jpg"]; built {
		if share.Code != http.StatusOK {
			t.Fatalf("GET /share.jpg = %d, want 200", share.Code)
		}
		if got := share.Header().Get("Content-Type"); got != "image/jpeg" {
			t.Fatalf("share.jpg Content-Type = %q", got)
		}
	} else if share.Code != http.StatusNotFound {
		t.Fatalf("GET /share.jpg = %d, want 404 while the image is not built", share.Code)
	}
}

// TestLoadManifestFailure names the fix when the interface's manifest is
// missing or incomplete.
func TestLoadManifestFailure(t *testing.T) {
	cases := []struct {
		name string
		fsys fstest.MapFS
	}{
		{"missing manifest", fstest.MapFS{}},
		{"unparseable manifest", fstest.MapFS{
			uiManifestPath: &fstest.MapFile{Data: []byte("{")},
		}},
		{"no index entry", fstest.MapFS{
			uiManifestPath: &fstest.MapFile{Data: []byte(`{"other.js":{"file":"other.js"}}`)},
		}},
		{"entry file missing", fstest.MapFS{
			uiManifestPath: &fstest.MapFile{Data: []byte(`{"index.html":{"file":"app/index.js"}}`)},
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadManifest(tc.fsys)
			if err == nil {
				t.Fatal("loadManifest accepted a broken build")
			}
			for _, want := range []string{"the interface is not built", "npm ci && npm run build", "ui/"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not contain %q", err, want)
				}
			}
		})
	}

	t.Run("complete manifest loads", func(t *testing.T) {
		manifest, err := loadManifest(fstest.MapFS{
			uiManifestPath:  &fstest.MapFile{Data: []byte(`{"index.html":{"file":"app/index.js","css":["app/index.css"]}}`)},
			"app/index.js":  &fstest.MapFile{Data: []byte("export {}")},
			"app/index.css": &fstest.MapFile{Data: []byte("body{}")},
		})
		if err != nil {
			t.Fatalf("loadManifest: %v", err)
		}
		if manifest["index.html"].File != "app/index.js" {
			t.Fatalf("manifest = %+v", manifest)
		}
	})
}
