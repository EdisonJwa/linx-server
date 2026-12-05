package server

import (
	"encoding/json"
	"errors"
	"github.com/andreimarcu/linx-server/internal/web"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/backends"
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

func checkAccessKey(r *http.Request, metadata *backends.Metadata) (accessKeySource, error) {
	key := metadata.AccessKey
	if key == "" {
		return accessKeySourceNone, nil
	}

	// The first source that is present decides: a key that is there and wrong
	// is a refused key, not the absence of one.
	cookieKey, err := r.Cookie(accessKeyHeaderName)
	if err == nil {
		if keysMatch(cookieKey.Value, key) {
			return accessKeySourceCookie, nil
		}
		return accessKeySourceCookie, errInvalidAccessKey
	}

	headerKey := r.Header.Get(accessKeyHeaderName)
	if headerKey != "" {
		if keysMatch(headerKey, key) {
			return accessKeySourceHeader, nil
		}
		return accessKeySourceHeader, errInvalidAccessKey
	}

	formKey := r.PostFormValue(accessKeyParamName)
	if formKey != "" {
		if keysMatch(formKey, key) {
			return accessKeySourceForm, nil
		}
		return accessKeySourceForm, errInvalidAccessKey
	}

	// A key in the query string is the request line: browser history and any
	// proxy that logs it keep the password. Cookie, header and form body are
	// the channels that carry it.
	return accessKeySourceNone, errInvalidAccessKey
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
	cookie := http.Cookie{
		Name:     accessKeyHeaderName,
		Value:    value,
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
	if !Config.NoDirectAgents && cliUserAgentRe.MatchString(r.Header.Get("User-Agent")) && !strings.EqualFold("application/json", r.Header.Get("Accept")) {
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

	// The key may arrive in a form body that checkAccessKey parses. Bound
	// that body first, or an unauthenticated request for a protected file
	// makes the server read and buffer a body of any size.
	if metadata.AccessKey != "" && r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxAccessKeyBody)
	}

	if src, err := checkAccessKey(r, &metadata); err != nil {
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
