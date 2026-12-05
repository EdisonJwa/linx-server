package apikeys

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/scrypt"
)

const (
	// scryptSalt is the fixed salt of the legacy auth-file format. It is kept
	// only so existing auth files continue to verify; new entries are created
	// with a per-entry random salt.
	scryptSalt   = "linx-server"
	scryptN      = 16384
	scryptr      = 8
	scryptp      = 1
	scryptKeyLen = 32

	// saltedPrefix introduces the per-entry-salted auth-file format:
	// scrypt$<base64 salt>$<base64 hash>.
	saltedPrefix = "scrypt$"
	saltLen      = 16
)

type AuthOptions struct {
	AuthFile      string
	UnauthMethods []string
	BasicAuth     bool
	SiteName      string
	SitePath      string
}

type ApiKeysMiddleware struct {
	successHandler http.Handler
	authKeys       *KeySet
	o              AuthOptions
}

// emptyKeyDigest is the legacy-format digest of the empty key. An auth file
// containing it would turn a key-less request into an authenticated one, so
// the loader refuses it instead of silently accepting a degenerate credential.
var emptyKeyDigest = sync.OnceValue(func() []byte {
	digest, err := hashKey("", []byte(scryptSalt))
	if err != nil {
		panic("apikeys: failed to compute empty-key digest: " + err.Error())
	}
	return digest
})

// authEntry is one parsed auth-file line. Legacy entries carry no salt of
// their own and are verified with scryptSalt; salted entries carry the random
// salt that was used when the entry was generated.
type authEntry struct {
	salted bool
	salt   []byte
	digest []byte
}

// parseAuthLine parses either the legacy bare-base64-digest format or the
// salted scrypt$<base64 salt>$<base64 hash> format.
func parseAuthLine(line string) (authEntry, error) {
	line = strings.TrimSuffix(line, "\r")

	if strings.HasPrefix(line, saltedPrefix) {
		parts := strings.Split(line, "$")
		if len(parts) != 3 {
			return authEntry{}, fmt.Errorf("invalid salted key format, expected %s<base64 salt>$<base64 hash>", saltedPrefix)
		}

		salt, err := base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return authEntry{}, fmt.Errorf("invalid base64 salt: %v", err)
		}
		if len(salt) == 0 {
			return authEntry{}, errors.New("empty salt")
		}

		digest, err := base64.StdEncoding.DecodeString(parts[2])
		if err != nil {
			return authEntry{}, fmt.Errorf("invalid base64 hash: %v", err)
		}
		if len(digest) != scryptKeyLen {
			return authEntry{}, fmt.Errorf("invalid hash length %d, want %d", len(digest), scryptKeyLen)
		}

		return authEntry{salted: true, salt: salt, digest: digest}, nil
	}

	digest, err := base64.StdEncoding.DecodeString(line)
	if err != nil {
		return authEntry{}, fmt.Errorf("invalid auth key: %v", err)
	}
	if len(digest) != scryptKeyLen {
		return authEntry{}, fmt.Errorf("invalid auth key length %d, want a %d-byte base64 digest", len(digest), scryptKeyLen)
	}

	return authEntry{salt: []byte(scryptSalt), digest: digest}, nil
}

// hashKey derives the scrypt digest for key with the given salt.
func hashKey(key string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(key), salt, scryptN, scryptr, scryptp, scryptKeyLen)
}

// verifyEntry reports whether key matches a parsed auth-file entry. Digests
// are compared in constant time.
func verifyEntry(entry authEntry, key string) (bool, error) {
	digest, err := hashKey(key, entry.salt)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(digest, entry.digest) == 1, nil
}

// GenerateKey hashes key with a fresh random salt and returns an auth-file
// line in the scrypt$<base64 salt>$<base64 hash> format. It refuses empty or
// whitespace-only keys so a degenerate credential cannot be generated.
func GenerateKey(key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("key must not be empty")
	}

	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("failed to generate salt: %v", err)
	}

	digest, err := hashKey(key, salt)
	if err != nil {
		return "", err
	}

	return saltedPrefix + base64.StdEncoding.EncodeToString(salt) + "$" + base64.StdEncoding.EncodeToString(digest), nil
}

// readAuthKeys loads and validates auth-file entries. Blank lines, lines that
// contain only whitespace, and lines beginning with '#' are ignored. It
// returns an error naming the line number for a malformed entry or for a
// legacy digest of the empty key.
func readAuthKeys(authFile string) ([]string, error) {
	var authKeys []string

	f, err := os.Open(authFile)
	if err != nil {
		return nil, fmt.Errorf("Failed to open authfile: %v", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		entry, err := parseAuthLine(line)
		if err != nil {
			return nil, fmt.Errorf("Malformed auth key in %s at line %d: %v", authFile, lineNo, err)
		}
		if !entry.salted && bytes.Equal(entry.digest, emptyKeyDigest()) {
			return nil, fmt.Errorf("Authfile %s line %d is the hash of an empty key; refusing to load it. Remove that line and generate a key from non-empty input with linx-genkey", authFile, lineNo)
		}

		authKeys = append(authKeys, line)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("Scanner error while reading authfile: %v", err)
	}

	return authKeys, nil
}

func ReadAuthKeys(authFile string) []string {
	authKeys, err := readAuthKeys(authFile)
	if err != nil {
		log.Fatal(err)
	}

	return authKeys
}

func (a ApiKeysMiddleware) getSitePrefix() string {
	prefix := a.o.SitePath
	if len(prefix) <= 0 || prefix[0] != '/' {
		prefix = "/" + prefix
	}
	return prefix
}

func (a ApiKeysMiddleware) goodAuthorizationHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Location", a.getSitePrefix())
	w.WriteHeader(http.StatusFound)
}

func (a ApiKeysMiddleware) badAuthorizationHandler(w http.ResponseWriter, r *http.Request) {
	// A DELETE client that asks for JSON gets a code it can act on. The
	// non-JSON answer below keeps its status, text and Basic challenge.
	if r.Method == http.MethodDelete && wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "A valid API key is required.",
			"code":  "api_key_required",
		})
		return
	}

	if a.o.BasicAuth {
		rs := ""
		if a.o.SiteName != "" {
			rs = fmt.Sprintf(` realm="%s"`, a.o.SiteName)
		}
		w.Header().Set("WWW-Authenticate", `Basic`+rs)
	}
	http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
}

// wantsJSON reports whether the request's Accept header names application/json.
func wantsJSON(r *http.Request) bool {
	for _, value := range r.Header.Values("Accept") {
		for _, part := range strings.Split(value, ",") {
			mediaType := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
			if strings.EqualFold(mediaType, "application/json") {
				return true
			}
		}
	}
	return false
}

func (a ApiKeysMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var successHandler http.Handler
	prefix := a.getSitePrefix()

	if r.URL.Path == prefix+"auth" {
		successHandler = http.HandlerFunc(a.goodAuthorizationHandler)
	} else {
		successHandler = a.successHandler
	}

	if sliceContains(a.o.UnauthMethods, r.Method) && r.URL.Path != prefix+"auth" {
		// allow unauthenticated methods
		successHandler.ServeHTTP(w, r)
		return
	}

	key := r.Header.Get("Linx-Api-Key")
	if key == "" && a.o.BasicAuth {
		_, password, ok := r.BasicAuth()
		if ok {
			key = password
		}
	}

	if !a.authKeys.Check(key) {
		http.HandlerFunc(a.badAuthorizationHandler).ServeHTTP(w, r)
		return
	}

	successHandler.ServeHTTP(w, r)
}

func NewApiKeysMiddleware(o AuthOptions) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return ApiKeysMiddleware{
			successHandler: h,
			authKeys:       MustLoadAuthKeys(o.AuthFile),
			o:              o,
		}
	}
}

func sliceContains(slice []string, s string) bool {
	for _, v := range slice {
		if s == v {
			return true
		}
	}

	return false
}
