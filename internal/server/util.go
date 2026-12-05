package server

import (
	"log"
	"net/http"
	"net/url"
	"strings"
)

func extensionToHlLang(extension string) (hlExt string) {
	hlExt, exists := extensionToHl[extension]
	if !exists {
		hlExt = "text"
	}
	return
}

func supportedBinExtension(extension string) bool {
	_, exists := extensionToHl[extension]
	return exists
}

var extensionToHl = map[string]string{
	"ahk":         "autohotkey",
	"apache":      "apache",
	"applescript": "applescript",
	"bas":         "basic",
	"bash":        "sh",
	"bat":         "dos",
	"c":           "cpp",
	"cfc":         "coldfusion",
	"clj":         "clojure",
	"cmake":       "cmake",
	"coffee":      "coffee",
	"cpp":         "c_cpp",
	"cs":          "csharp",
	"css":         "css",
	"d":           "d",
	"dart":        "dart",
	"diff":        "diff",
	"dockerfile":  "dockerfile",
	"elm":         "elm",
	"erl":         "erlang",
	"for":         "fortran",
	"go":          "go",
	"h":           "cpp",
	"htm":         "html",
	"html":        "html",
	"ini":         "ini",
	"java":        "java",
	"js":          "javascript",
	"json":        "json",
	"jsp":         "jsp",
	"kt":          "kotlin",
	"less":        "less",
	"lisp":        "lisp",
	"lua":         "lua",
	"m":           "objectivec",
	"nginx":       "nginx",
	"ocaml":       "ocaml",
	"php":         "php",
	"pl":          "perl",
	"proto":       "protobuf",
	"ps":          "powershell",
	"py":          "python",
	"rb":          "ruby",
	"rs":          "rust",
	"scala":       "scala",
	"scm":         "scheme",
	"scpt":        "applescript",
	"scss":        "scss",
	"sh":          "sh",
	"sql":         "sql",
	"tcl":         "tcl",
	"tex":         "latex",
	"toml":        "ini",
	"ts":          "typescript",
	"txt":         "text",
	"xml":         "xml",
	"yaml":        "yaml",
	"yml":         "yaml",
}

func getSiteURL(r *http.Request) string {
	if Config.SiteURL != "" {
		return Config.SiteURL
	}

	u := &url.URL{Scheme: "http", Host: r.Host}
	if Config.SitePath != "" {
		u.Path = Config.SitePath
	}
	if Config.CertFile != "" || (r != nil && r.TLS != nil && r.TLS.HandshakeComplete) {
		u.Scheme = "https"
	}
	// Only a real scheme is accepted. The raw header is otherwise copied into
	// the URL, and "https://evil.example/phish#" becomes that host.
	if scheme := forwardedProto(r); scheme != "" {
		u.Scheme = scheme
	}
	return u.String()
}

// forwardedProto returns the closest proxy's scheme when it is exactly http
// or https. Anything else, including a scheme that carries a host, is refused.
func forwardedProto(r *http.Request) string {
	if r == nil {
		return ""
	}
	raw := r.Header.Get("X-Forwarded-Proto")
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, ",")
	scheme := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
	if scheme == "http" || scheme == "https" {
		return scheme
	}
	return ""
}

// safeClientMessage logs err and returns a sentence the client may see. An
// error that carries a filesystem path (an os.PathError, or any message with
// a slash) is replaced by prefix alone.
func safeClientMessage(prefix string, err error) string {
	log.Printf("%s: %v", prefix, err)
	if err == nil {
		return prefix
	}
	msg := err.Error()
	if strings.ContainsAny(msg, `/\`) {
		return prefix
	}
	return prefix + ": " + msg
}
