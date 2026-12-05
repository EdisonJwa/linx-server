package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/internal/web"
)

type accessKeySource int

const (
	accessKeySourceNone accessKeySource = iota
	accessKeySourceCookie
	accessKeySourceHeader
	accessKeySourceForm
)

const accessKeyHeaderName = "Linx-Access-Key"
const accessKeyParamName = "access_key"

// maxAccessKeyBody bounds the form body a display request may carry. The only
// field the route reads from it is the access key.
const maxAccessKeyBody = 64 << 10

var (
	errInvalidAccessKey = errors.New("invalid access key")

	cliUserAgentRe = regexp.MustCompile("(?i)(lib)?curl|wget")
)

// A fixed-size credential fits in a cookie regardless of the password's
// characters or length. Legacy raw cookies remain valid until they expire.
func accessCookieValue(key string) string {
	if key == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(key))
	return "v1." + base64.RawURLEncoding.EncodeToString(digest[:])
}

func checkAccessKey(r *http.Request, metadata *backends.Metadata) (accessKeySource, error) {
	key := metadata.AccessKey
	if key == "" {
		return accessKeySourceNone, nil
	}

	// The first source that is present decides. Accept raw cookies issued by
	// earlier releases alongside the encoding for arbitrary passwords.
	if cookie, err := r.Cookie(accessKeyHeaderName); err == nil {
		if keysMatch(cookie.Value, accessCookieValue(key)) || keysMatch(cookie.Value, key) {
			return accessKeySourceCookie, nil
		}
		return accessKeySourceCookie, errInvalidAccessKey
	}

	if headerKey := r.Header.Get(accessKeyHeaderName); headerKey != "" {
		if keysMatch(headerKey, key) {
			return accessKeySourceHeader, nil
		}
		return accessKeySourceHeader, errInvalidAccessKey
	}

	return accessKeySourceNone, errInvalidAccessKey
}

func checkPageAccessKey(w http.ResponseWriter, r *http.Request, metadata *backends.Metadata) (accessKeySource, error) {
	source, err := checkAccessKey(r, metadata)
	if err == nil || source != accessKeySourceNone || r.Method != http.MethodPost {
		return source, err
	}

	// Only the unlock POST reads a form. PostFormValue excludes query keys.
	boundUploadBody(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, maxAccessKeyBody)
	if key := r.PostFormValue(accessKeyParamName); key != "" {
		if keysMatch(key, metadata.AccessKey) {
			return accessKeySourceForm, nil
		}
		return accessKeySourceForm, errInvalidAccessKey
	}
	return source, err
}

// requestIsHTTPS reports whether the browser reached us over TLS, either
// directly or through a proxy that set X-Forwarded-Proto.
func requestIsHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}

	if r.TLS != nil {
		return true
	}

	for _, proto := range strings.Split(r.Header.Get("X-Forwarded-Proto"), ",") {
		if strings.EqualFold(strings.TrimSpace(proto), "https") {
			return true
		}
	}

	return false
}

func setAccessKeyCookies(w http.ResponseWriter, r *http.Request, fileName, value string, expires time.Time) {
	siteURL := getSiteURL(r)
	u, err := url.Parse(siteURL)
	if err != nil {
		log.Printf("cant parse siteURL (%v): %v", siteURL, err)
		return
	}

	// Secure whenever the site is reached over TLS: detected from the request,
	// from a proxy header, or from an HTTPS siteurl the operator configured.
	secure := requestIsHTTPS(r) || strings.EqualFold(u.Scheme, "https")

	// The cookie is for this host alone (no Domain attribute): a sibling
	// subdomain has no business receiving the key that opens a file here.
	w.Header().Set("Cache-Control", "private, no-store")
	cookie := http.Cookie{
		Name:     accessKeyHeaderName,
		Value:    accessCookieValue(value),
		Path:     path.Join(u.Path, fileName),
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}
	http.SetCookie(w, &cookie)

	cookie.Path = path.Join(u.Path, Config.SelifPath, fileName)
	http.SetCookie(w, &cookie)
}

func fileAccessHandler(w http.ResponseWriter, r *http.Request) {
	readMethod := r.Method == http.MethodGet || r.Method == http.MethodHead
	if readMethod && !Config.NoDirectAgents && cliUserAgentRe.MatchString(r.Header.Get("User-Agent")) && !strings.EqualFold("application/json", r.Header.Get("Accept")) {
		fileServeHandler(w, r)
		return
	}

	fileName := r.PathValue("name")

	metadata, err := checkFile(fileName)
	if err == backends.NotFoundErr {
		notFoundHandler(w, r)
		return
	} else if err != nil {
		oopsHandler(w, r, RespAUTO, "Corrupt metadata.")
		return
	}

	if metadata.AccessKey != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}

	if src, err := checkPageAccessKey(w, r, &metadata); err != nil {
		// remove invalid cookie
		if src == accessKeySourceCookie {
			setAccessKeyCookies(w, r, fileName, "", time.Unix(0, 0))
		}

		if strings.EqualFold("application/json", r.Header.Get("Accept")) {
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": errInvalidAccessKey.Error(),
			})

			return
		}

		page := &web.AccessPage{
			Kind:       "access",
			Name:       fileName,
			UnlockPath: Config.SitePath + fileName,
		}
		// The page has never shown a reason on a first visit; it does when a
		// key was supplied from one of the sources and refused. The page speaks
		// to a person who typed a password; a script gets the API's own words
		// (the JSON answer above).
		if src != accessKeySourceNone {
			page.Error = "Incorrect password. Try again."
		}
		view := &shellView{Title: pageTitle(r, "Password protected file")}
		if err := renderPage(w, r, http.StatusOK, page, view); err != nil {
			oopsHandler(w, r, RespHTML, "")
		}

		return
	}

	if metadata.AccessKey != "" {
		var expiry time.Time
		if Config.AccessKeyCookieExpiry != 0 {
			expiry = time.Now().Add(time.Duration(Config.AccessKeyCookieExpiry) * time.Second)
		}
		setAccessKeyCookies(w, r, fileName, metadata.AccessKey, expiry)
	}

	fileDisplayHandler(w, r, fileName, metadata)
}
