package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"testing"
)

var testCSPHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'none'; style-src 'self';",
	"Referrer-Policy":         "strict-origin-when-cross-origin",
	"X-Frame-Options":         "SAMEORIGIN",
}

func TestContentSecurityPolicy(t *testing.T) {
	oldConfig := Config
	t.Cleanup(func() { Config = oldConfig })

	Config.SiteURL = "http://linx.example.org/"
	Config.FilesDir = path.Join(os.TempDir(), generateBarename())
	Config.MetaDir = Config.FilesDir + "_meta"
	Config.MaxSize = 1024 * 1024 * 1024
	Config.NoLogs = true
	Config.SiteName = "linx"
	Config.SelifPath = "selif"
	Config.ContentSecurityPolicy = testCSPHeaders["Content-Security-Policy"]
	Config.ReferrerPolicy = testCSPHeaders["Referrer-Policy"]
	Config.XFrameOptions = testCSPHeaders["X-Frame-Options"]
	mux := setup()

	w := httptest.NewRecorder()

	req, err := http.NewRequest("GET", "/", nil)
	if err != nil {
		t.Fatal(err)
	}

	mux.ServeHTTP(w, req)

	for k, v := range testCSPHeaders {
		if w.HeaderMap[k][0] != v {
			t.Fatalf("%s header did not match expected value set by middleware", k)
		}
	}
}
