package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/andreimarcu/linx-server/backends"
)

// The handler-level access-key behaviour lives in serve_access_test.go. These
// tests target checkAccessKey itself: which source supplied the key, and which
// source wins when more than one is present.

func newAccessKeyRequest(method, target string, form url.Values, cookieValue, headerValue string) *http.Request {
	body := ""
	if form != nil {
		body = form.Encode()
	}

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookieValue != "" {
		req.AddCookie(&http.Cookie{Name: accessKeyHeaderName, Value: cookieValue})
	}
	if headerValue != "" {
		req.Header.Set(accessKeyHeaderName, headerValue)
	}

	return req
}

// A file without an access key is open, whatever the client sends.
func TestCheckAccessKeyNoStoredKey(t *testing.T) {
	metadata := backends.Metadata{}

	cases := []struct {
		name string
		req  *http.Request
	}{
		{"no key", newAccessKeyRequest(http.MethodGet, "/file", nil, "", "")},
		{"a cookie", newAccessKeyRequest(http.MethodGet, "/file", nil, "anything", "")},
		{"a header", newAccessKeyRequest(http.MethodGet, "/file", nil, "", "anything")},
		{"a form field", newAccessKeyRequest(http.MethodPost, "/file", url.Values{"access_key": {"anything"}}, "", "")},
		{"a query parameter", newAccessKeyRequest(http.MethodGet, "/file?access_key=anything", nil, "", "")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := checkAccessKey(tc.req, &metadata)
			if src != accessKeySourceNone || err != nil {
				t.Fatalf("checkAccessKey = (%v, %v), want (%v, nil)", src, err, accessKeySourceNone)
			}
		})
	}
}

func TestCheckAccessKeySources(t *testing.T) {
	metadata := backends.Metadata{AccessKey: "secret"}

	cases := []struct {
		name     string
		req      *http.Request
		wantSrc  accessKeySource
		wantFail bool
	}{
		{"cookie match", newAccessKeyRequest(http.MethodGet, "/file", nil, "secret", ""), accessKeySourceCookie, false},
		{"cookie mismatch", newAccessKeyRequest(http.MethodGet, "/file", nil, "wrong", ""), accessKeySourceCookie, true},
		{"header match", newAccessKeyRequest(http.MethodGet, "/file", nil, "", "secret"), accessKeySourceHeader, false},
		{"header mismatch", newAccessKeyRequest(http.MethodGet, "/file", nil, "", "wrong"), accessKeySourceHeader, true},
		{"form match", newAccessKeyRequest(http.MethodPost, "/file", url.Values{"access_key": {"secret"}}, "", ""), accessKeySourceForm, false},
		{"form mismatch", newAccessKeyRequest(http.MethodPost, "/file", url.Values{"access_key": {"wrong"}}, "", ""), accessKeySourceForm, true},
		{"query match", newAccessKeyRequest(http.MethodGet, "/file?access_key=secret", nil, "", ""), accessKeySourceQuery, false},
		{"query mismatch", newAccessKeyRequest(http.MethodGet, "/file?access_key=wrong", nil, "", ""), accessKeySourceQuery, true},
		{"no key", newAccessKeyRequest(http.MethodGet, "/file", nil, "", ""), accessKeySourceNone, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := checkAccessKey(tc.req, &metadata)
			if src != tc.wantSrc {
				t.Fatalf("checkAccessKey source = %v, want %v", src, tc.wantSrc)
			}
			if tc.wantFail {
				if !errors.Is(err, errInvalidAccessKey) {
					t.Fatalf("checkAccessKey error = %v, want %v", err, errInvalidAccessKey)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkAccessKey error = %v, want nil", err)
			}
		})
	}
}

// The first source that carries a key decides, even when a later source would
// have matched.
func TestCheckAccessKeyFirstPresentSourceDecides(t *testing.T) {
	metadata := backends.Metadata{AccessKey: "secret"}

	cases := []struct {
		name     string
		req      *http.Request
		wantSrc  accessKeySource
		wantFail bool
	}{
		{
			"a wrong cookie shadows a right header",
			newAccessKeyRequest(http.MethodGet, "/file", nil, "wrong", "secret"),
			accessKeySourceCookie, true,
		},
		{
			"a right cookie shadows a wrong header",
			newAccessKeyRequest(http.MethodGet, "/file", nil, "secret", "wrong"),
			accessKeySourceCookie, false,
		},
		{
			"a wrong header shadows a right form field",
			newAccessKeyRequest(http.MethodPost, "/file", url.Values{"access_key": {"secret"}}, "", "wrong"),
			accessKeySourceHeader, true,
		},
		{
			"a wrong form field shadows a right query parameter",
			newAccessKeyRequest(http.MethodPost, "/file?access_key=secret", url.Values{"access_key": {"wrong"}}, "", ""),
			accessKeySourceForm, true,
		},
		{
			"a right form field shadows a wrong query parameter",
			newAccessKeyRequest(http.MethodPost, "/file?access_key=wrong", url.Values{"access_key": {"secret"}}, "", ""),
			accessKeySourceForm, false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := checkAccessKey(tc.req, &metadata)
			if src != tc.wantSrc {
				t.Fatalf("checkAccessKey source = %v, want %v", src, tc.wantSrc)
			}
			if tc.wantFail {
				if !errors.Is(err, errInvalidAccessKey) {
					t.Fatalf("checkAccessKey error = %v, want %v", err, errInvalidAccessKey)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkAccessKey error = %v, want nil", err)
			}
		})
	}
}
