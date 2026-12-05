package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

const (

	// uiManifestPath is Vite's build manifest inside the dist tree.
	uiManifestPath = ".vite/manifest.json"

	// uiBuildFix names the command that produces the missing tree, so a failed
	// start-up tells the operator what to do instead of only what is absent.
	uiBuildFix = "the interface is not built: run `npm ci && npm run build` in ui/"
)

// viteManifestEntry is the part of a Vite manifest record this server reads:
// the entry module, its stylesheets and the font files it references.
type viteManifestEntry struct {
	File   string   `json:"file"`
	CSS    []string `json:"css"`
	Assets []string `json:"assets"`
}

type viteManifest map[string]viteManifestEntry

// loadManifest reads and validates the Vite manifest from a filesystem rooted
// at ui/dist. Every missing or unreadable piece is the same operator problem:
// the interface was not built (or was built incompletely), so the error names
// the build command.
func loadManifest(dist fs.FS) (viteManifest, error) {
	data, err := fs.ReadFile(dist, uiManifestPath)
	if err != nil {
		return nil, fmt.Errorf("%s (%s could not be read: %v)", uiBuildFix, uiManifestPath, err)
	}

	var manifest viteManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("%s (%s could not be parsed: %v)", uiBuildFix, uiManifestPath, err)
	}

	entry, ok := manifest["index.html"]
	if !ok || entry.File == "" {
		return nil, fmt.Errorf("%s (%s has no index.html entry)", uiBuildFix, uiManifestPath)
	}

	for _, name := range append([]string{entry.File}, entry.CSS...) {
		if _, err := fs.Stat(dist, name); err != nil {
			return nil, fmt.Errorf("%s (%s names %s, which is not in the build: %v)", uiBuildFix, uiManifestPath, name, err)
		}
	}

	return manifest, nil
}

// webFile is one file served from the embedded interface tree: its bytes, the
// type they are served as, and the validator the client may cache them by.
type webFile struct {
	body        []byte
	contentType string
	etag        string
	immutable   bool
}

// webFiles is the embedded interface tree as the server sees it: URL paths
// ("assets/...", "app/...", "favicon.svg", "robots.txt") map to their bytes.
// It also keeps the manifest entry so the shell can name the hashed module.
type webFiles struct {
	manifest viteManifest
	files    map[string]webFile
}

// entry returns the manifest record for the app shell's entry module.
func (w *webFiles) entry() viteManifestEntry {
	return w.manifest["index.html"]
}

// siteDescription is the page description the shell writes into the head and
// the Open Graph meta tags; it matches ui/index.html.
const siteDescription = "Upload a file or write a paste, and get one link with the expiry you choose."

// robotsTxt is the text the old static/robots.txt carried, byte for byte
// (including its CRLF line endings).
const robotsTxt = "User-agent: *\r\nAllow: /$\r\nDisallow: *\r\n"

// webDist is the built interface tree the server serves: Main is given it
// (the root embeds ui/dist), and the tests open the directory.
var webDist fs.FS

var (
	webFilesOnce sync.Once
	webFilesVal  *webFiles
	webFilesErr  error
)

// loadWebFiles reads the interface build under a filesystem rooted at ui/dist
// and computes the validators once; serve-time lookups then touch no disk.
func loadWebFiles(dist fs.FS) (*webFiles, error) {
	manifest, err := loadManifest(dist)
	if err != nil {
		return nil, err
	}

	files := make(map[string]webFile)
	for _, root := range []string{"assets", "app"} {
		err := fs.WalkDir(dist, root, func(name string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}

			body, readErr := fs.ReadFile(dist, name)
			if readErr != nil {
				return readErr
			}
			files[name] = newWebFile(name, body)

			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("%s (%s could not be read: %v)", uiBuildFix, root, err)
		}
	}

	icon, err := fs.ReadFile(dist, "favicon.svg")
	if err != nil {
		return nil, fmt.Errorf("%s (favicon.svg is not in the build: %v)", uiBuildFix, err)
	}
	files["favicon.svg"] = newWebFile("favicon.svg", icon)

	// The link-preview image is optional: the shell points at it on every
	// page, and until the asset lands the route answers the site's 404.
	if share, err := fs.ReadFile(dist, "share.jpg"); err == nil {
		files["share.jpg"] = newWebFile("share.jpg", share)
	}

	files["robots.txt"] = newWebFile("robots.txt", []byte(robotsTxt))

	return &webFiles{manifest: manifest, files: files}, nil
}

// newWebFile wraps one file with its content type and cache validator. Hashed
// files under app/ never change under the same name, so they are immutable;
// the kit's stable names are revalidated by a content hash.
func newWebFile(name string, body []byte) webFile {
	sum := sha256.Sum256(body)
	file := webFile{
		body:        body,
		contentType: assetContentType(name),
		immutable:   strings.HasPrefix(name, "app/"),
	}
	if !file.immutable {
		file.etag = `"` + hex.EncodeToString(sum[:]) + `"`
	}
	return file
}

// assetContentType maps a file name to the Content-Type it is served with.
// Only the extensions the build ships need an entry; anything else is served
// as opaque bytes, never guessed from the body.
func assetContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".svg":
		return "image/svg+xml"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".json", ".map":
		return "application/json"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// cleanAssetName reports whether name is a clean, relative, slash-separated
// path inside one of the served subtrees. The embedded tree is not an OS
// filesystem, but the same spelling is refused everywhere so a request can
// never name a traversal, a platform separator or a NUL byte.
func cleanAssetName(name string) bool {
	if name == "" || name == "." || strings.HasPrefix(name, "/") {
		return false
	}
	if strings.ContainsRune(name, '\\') || strings.ContainsRune(name, ':') {
		return false
	}
	if strings.ContainsRune(name, 0) {
		return false
	}
	if !fs.ValidPath(name) || path.Clean(name) != name {
		return false
	}
	return true
}

// uiWebFiles returns the embedded interface tree, loading it once. A broken
// build stops the process with the message that names the fix, the same way
// the old template and asset setup did.
func uiWebFiles() *webFiles {
	webFilesOnce.Do(func() {
		dist := webDist
		webFilesVal, webFilesErr = loadWebFiles(dist)
	})
	if webFilesErr != nil {
		log.Fatal(webFilesErr)
	}
	return webFilesVal
}

// webAssetHandler serves the built interface: the kit under assets/, the
// app's hashed module, chunks, fonts and stylesheet under app/, and the icon.
// Every other name, and any name that is not clean, is the site's 404.
func webAssetHandler(w http.ResponseWriter, r *http.Request) {
	sitePath := Config.SitePath
	requestPath := r.URL.Path

	var key string
	switch {
	case requestPath == sitePath+"favicon.svg":
		key = "favicon.svg"
	case requestPath == sitePath+"share.jpg":
		key = "share.jpg"
	case requestPath == sitePath+"robots.txt":
		key = "robots.txt"
	case strings.HasPrefix(requestPath, sitePath+"assets/"):
		name := strings.TrimPrefix(requestPath, sitePath+"assets/")
		if !cleanAssetName(name) {
			notFoundHandler(w, r)
			return
		}
		key = "assets/" + name
	case strings.HasPrefix(requestPath, sitePath+"app/"):
		name := strings.TrimPrefix(requestPath, sitePath+"app/")
		if !cleanAssetName(name) {
			notFoundHandler(w, r)
			return
		}
		key = "app/" + name
	default:
		notFoundHandler(w, r)
		return
	}

	web := uiWebFiles()
	file, ok := web.files[key]
	if !ok {
		notFoundHandler(w, r)
		return
	}

	// X-Content-Type-Options is set by the CSP middleware on every response;
	// do not duplicate it here.
	w.Header().Set("Content-Type", file.contentType)
	if file.immutable {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	if file.etag != "" {
		w.Header().Set("Etag", file.etag)
		if ifNoneMatch := r.Header.Get("If-None-Match"); ifNoneMatch != "" && etagListMatches(ifNoneMatch, file.etag, false) {
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Length")
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	w.Header().Set("Content-Length", strconv.Itoa(len(file.body)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(file.body)
}
