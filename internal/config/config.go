// Package config holds the server's settings: the struct every part of the
// server reads, the flags that fill it, and the INI file that fills the flags
// a command line left empty.
package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// HeaderList is a flag that may be given more than once: -addheader.
type HeaderList []string

func (h *HeaderList) String() string {
	return strings.Join(*h, ",")
}

func (h *HeaderList) Set(value string) error {
	*h = append(*h, value)
	return nil
}

// Config is the server's configuration. Every field has a flag of the same
// meaning (RegisterFlags); a field left empty takes its default at start-up.
type Config struct {
	Bind                      string
	FilesDir                  string
	MetaDir                   string
	SiteName                  string
	SiteURL                   string
	SitePath                  string
	SelifPath                 string
	CertFile                  string
	KeyFile                   string
	TLSMinVersion             string
	TLSPostQuantum            string
	ContentSecurityPolicy     string
	FileContentSecurityPolicy string
	ReferrerPolicy            string
	FileReferrerPolicy        string
	XFrameOptions             string
	MaxSize                   int64
	MaxExpiry                 uint64
	RealIP                    bool
	NoLogs                    bool
	AllowHotlink              bool
	FastCGI                   bool
	RemoteUploads             bool
	RemoteUploadsAllowPrivate bool
	RemoteUploadTimeout       uint64
	BasicAuth                 bool
	AuthFile                  string
	RemoteAuthFile            string
	AddHeaders                HeaderList
	NoDirectAgents            bool
	S3Endpoint                string
	S3Region                  string
	S3Bucket                  string
	S3ForcePathStyle          bool
	ForceRandomFilename       bool
	AccessKeyCookieExpiry     uint64
	CustomPagesDir            string
	CleanupEveryMinutes       uint64
}

// Flags are the two flags that describe the process rather than the server:
// printing the build's identity, and where the INI file is.
type Flags struct {
	Version    bool
	ConfigFile string
}

// RegisterFlags defines every command-line flag, writing into cfg. Names,
// defaults and usage strings are unchanged from the previous INI-based
// version.
func RegisterFlags(fs *flag.FlagSet, cfg *Config) *Flags {
	flags := &Flags{}
	fs.BoolVar(&flags.Version, "version", false, "print the version and exit")
	fs.StringVar(&flags.ConfigFile, "config", "",
		"Path to ini config for using in go flags. May be relative to the current executable path.")
	fs.StringVar(&cfg.Bind, "bind", "127.0.0.1:8080",
		"host to bind to (default: 127.0.0.1:8080)")
	fs.StringVar(&cfg.FilesDir, "filespath", "files/",
		"path to files directory")
	fs.StringVar(&cfg.MetaDir, "metapath", "meta/",
		"path to metadata directory")
	fs.BoolVar(&cfg.BasicAuth, "basicauth", false,
		"allow logging by basic auth password")
	fs.BoolVar(&cfg.NoLogs, "nologs", false,
		"remove stdout output for each request")
	fs.BoolVar(&cfg.AllowHotlink, "allowhotlink", false,
		"Allow hotlinking of files")
	fs.StringVar(&cfg.SiteName, "sitename", "",
		"name of the site")
	fs.StringVar(&cfg.SiteURL, "siteurl", "",
		"site base url (including trailing slash)")
	fs.StringVar(&cfg.SelifPath, "selifpath", "selif",
		"path relative to site base url where files are accessed directly")
	fs.Int64Var(&cfg.MaxSize, "maxsize", 4*1024*1024*1024,
		"maximum upload file size in bytes (default 4GB)")
	fs.Uint64Var(&cfg.MaxExpiry, "maxexpiry", 0,
		"maximum expiration time in seconds (default is 0, which is no expiry)")
	fs.StringVar(&cfg.CertFile, "certfile", "",
		"path to ssl certificate (for https)")
	fs.StringVar(&cfg.KeyFile, "keyfile", "",
		"path to ssl key (for https)")
	fs.StringVar(&cfg.TLSMinVersion, "tlsminversion", "1.3",
		"minimum TLS version for https: 1.3 (default) or 1.2 (a TLS 1.2 connection has no post-quantum key exchange)")
	fs.StringVar(&cfg.TLSPostQuantum, "tlspostquantum", "prefer",
		"post-quantum key exchange for https: prefer (default: X25519MLKEM768 first, a classical key exchange as the fallback) or require (clients without a post-quantum key exchange are refused)")
	fs.BoolVar(&cfg.RealIP, "realip", false,
		"use X-Real-IP/X-Forwarded-For headers as original host")
	fs.BoolVar(&cfg.FastCGI, "fastcgi", false,
		"serve through fastcgi")
	fs.BoolVar(&cfg.RemoteUploads, "remoteuploads", false,
		"enable remote uploads")
	fs.BoolVar(&cfg.RemoteUploadsAllowPrivate, "remoteuploadsallowprivate", false,
		"allow remote uploads to fetch loopback, private and link-local addresses")
	fs.Uint64Var(&cfg.RemoteUploadTimeout, "remoteuploadtimeout", 600,
		"timeout in seconds for remote upload fetches (default 600, 0 disables the timeout)")
	fs.StringVar(&cfg.AuthFile, "authfile", "",
		"path to a file containing newline-separated scrypted auth keys")
	fs.StringVar(&cfg.RemoteAuthFile, "remoteauthfile", "",
		"path to a file containing newline-separated scrypted auth keys for remote uploads")
	fs.StringVar(&cfg.ContentSecurityPolicy, "contentsecuritypolicy",
		"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'self';",
		"value of default Content-Security-Policy header")
	fs.StringVar(&cfg.FileContentSecurityPolicy, "filecontentsecuritypolicy",
		"default-src 'none'; base-uri 'none'; form-action 'none'; img-src 'self'; object-src 'self'; media-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'self';",
		"value of Content-Security-Policy header for file access")
	fs.StringVar(&cfg.ReferrerPolicy, "referrerpolicy",
		"same-origin",
		"value of default Referrer-Policy header")
	fs.StringVar(&cfg.FileReferrerPolicy, "filereferrerpolicy",
		"same-origin",
		"value of Referrer-Policy header for file access")
	fs.StringVar(&cfg.XFrameOptions, "xframeoptions", "SAMEORIGIN",
		"value of X-Frame-Options header")
	fs.Var(&cfg.AddHeaders, "addheader",
		"Add an arbitrary header to the response. This option can be used multiple times.")
	fs.BoolVar(&cfg.NoDirectAgents, "nodirectagents", false,
		"disable serving files directly for wget/curl user agents")
	fs.StringVar(&cfg.S3Endpoint, "s3-endpoint", "",
		"S3 endpoint")
	fs.StringVar(&cfg.S3Region, "s3-region", "",
		"S3 region")
	fs.StringVar(&cfg.S3Bucket, "s3-bucket", "",
		"S3 bucket to use for files and metadata")
	fs.BoolVar(&cfg.S3ForcePathStyle, "s3-force-path-style", false,
		"Force path-style addressing for S3 (e.g. https://s3.amazonaws.com/linx/example.txt)")
	fs.BoolVar(&cfg.ForceRandomFilename, "force-random-filename", false,
		"Force all uploads to use a random filename")
	fs.Uint64Var(&cfg.AccessKeyCookieExpiry, "access-cookie-expiry", 0, "Expiration time for access key cookies in seconds (set 0 to use session cookies)")
	fs.StringVar(&cfg.CustomPagesDir, "custompagespath", "",
		"path to directory containing .md files to render as custom pages")
	fs.Uint64Var(&cfg.CleanupEveryMinutes, "cleanup-every-minutes", 0,
		"How often to clean up expired files in minutes (default is 0, which means files will be cleaned up as they are accessed)")
	return flags
}

// ResolvePath resolves a -config path the way the previous loader did: a
// path that starts with "./" (or is absolute) is used as given, anything else
// is relative to the directory of the running executable.
func ResolvePath(configPath, executablePath string) string {
	if configPath == "" || strings.HasPrefix(configPath, "./") || filepath.IsAbs(configPath) {
		return configPath
	}
	return filepath.Join(filepath.Dir(executablePath), configPath)
}

// ApplyFile reads path as an INI file and sets every flag that was not
// already set on the command line. Keys are matched case-insensitively and
// without dashes, so force-random-filename, forceRandomFilename and
// forcerandomfilename all address the same flag.
func ApplyFile(fs *flag.FlagSet, path string, setOnCommandLine map[string]bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("could not read config file %s: %w", path, err)
	}

	byNormalizedName := make(map[string]*flag.Flag)
	fs.VisitAll(func(f *flag.Flag) {
		byNormalizedName[normalizeFlagKey(f.Name)] = f
	})

	content := strings.TrimPrefix(string(data), "\ufeff")
	for i, rawLine := range strings.Split(content, "\n") {
		lineNum := i + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || line[0] == '#' || line[0] == ';' || line[0] == '[' {
			continue
		}

		key, rawValue, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("config file %s: line %d: cannot parse %q as key = value", path, lineNum, line)
		}
		key = strings.TrimSpace(key)
		value, err := unquoteINIValue(rawValue)
		if err != nil {
			return fmt.Errorf("config file %s: line %d: key %q: %w", path, lineNum, key, err)
		}

		f := byNormalizedName[normalizeFlagKey(key)]
		if f == nil {
			return fmt.Errorf("config file %s: line %d: unknown flag %q", path, lineNum, key)
		}
		if setOnCommandLine[f.Name] {
			continue
		}
		if err := f.Value.Set(value); err != nil {
			return fmt.Errorf("config file %s: line %d: invalid value %q for flag %q: %w", path, lineNum, value, key, err)
		}
	}

	return nil
}

// normalizeFlagKey makes INI keys insensitive to case and dashes.
func normalizeFlagKey(key string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "")
}

// unquoteINIValue strips surrounding quotes and escapes like the previous
// loader did, or drops an unquoted trailing comment. A comment starts at a
// '#' or a ';' that follows whitespace, so a value that itself holds those
// characters (a Content-Security-Policy, a header with several directives)
// survives unquoted; quote it to be certain.
func unquoteINIValue(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}

	if value[0] == '"' {
		end := strings.LastIndex(value, `"`)
		if end == 0 {
			return "", errors.New("unclosed quoted value")
		}
		value = value[1:end]
		value = strings.ReplaceAll(value, `\"`, `"`)
		value = strings.ReplaceAll(value, `\n`, "\n")
		value = strings.ReplaceAll(value, `\\`, `\`)
		return value, nil
	}

	return stripInlineComment(value), nil
}

// stripInlineComment cuts a trailing comment off an unquoted value: the first
// '#' or ';' that comes after a space or a tab, and nothing after it.
func stripInlineComment(value string) string {
	for i := 1; i < len(value); i++ {
		if (value[i] == '#' || value[i] == ';') && (value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i])
		}
	}
	return strings.TrimSpace(value)
}
