package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseExpiryDoesNotOverflow(t *testing.T) {
	old := Config.MaxExpiry
	Config.MaxExpiry = 0
	t.Cleanup(func() { Config.MaxExpiry = old })

	got := parseExpiry("10000000000")
	if got <= 0 {
		t.Fatalf("parseExpiry(10000000000) = %s, want a positive duration", got)
	}
	if got != expirySeconds(maxExpirySeconds) {
		t.Fatalf("parseExpiry(10000000000) = %s, want the largest duration that fits", got)
	}
}

func TestInFlightReplacementKeepsOldFileReadable(t *testing.T) {
	setupTestConfig(t)
	mux := setup()
	const name = "staged.txt"
	serveUpload(t, name, "old content", "")

	body, input := io.Pipe()
	defer body.Close()
	defer input.Close()
	uploadDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		uploadDone <- routeRequest(mux, http.MethodPut, "/upload/"+name, body, map[string]string{"Linx-Delete-Key": "delete-key"})
	}()
	if _, err := io.WriteString(input, "replacement"); err != nil {
		t.Fatal(err)
	}

	downloadDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		downloadDone <- doServeRequest(mux, "/"+Config.SelifPath+name, nil)
	}()
	var download *httptest.ResponseRecorder
	select {
	case download = <-downloadDone:
	case <-time.After(3 * time.Second):
		t.Error("download waited for the upload body")
	}

	input.Close()
	upload := <-uploadDone
	if download == nil {
		<-downloadDone
	} else if download.Code != http.StatusOK || download.Body.String() != "old content" {
		t.Errorf("download during upload = %d %q", download.Code, download.Body.String())
	}
	if upload.Code != http.StatusOK {
		t.Fatalf("replacement = %d %q", upload.Code, upload.Body.String())
	}
}

func TestPasteLimitIsSeparateFromFileLimit(t *testing.T) {
	setupTestConfig(t)
	Config.MaxSize = 2 * maxPasteSize
	mux := setup()

	content := strings.Repeat("a", maxPasteSize+1)
	form := url.Values{"content": {content}}
	w := routeRequest(mux, http.MethodPost, "/upload", strings.NewReader(form.Encode()), map[string]string{
		"Content-Type":     "application/x-www-form-urlencoded",
		"Accept":           "application/json",
		"X-Requested-With": "test",
	})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), FileTooLargeError.Error()) {
		t.Fatalf("oversized paste = %d, body %q", w.Code, w.Body.String())
	}
	w = routeRequest(mux, http.MethodPut, "/upload/notes.txt", strings.NewReader(content), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("regular file = %d, body %q", w.Code, w.Body.String())
	}
}

func TestPostKeepsHeaderAccessKeyAndExpiry(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "headered.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("from the headers")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "/upload/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "http://linx.example.org")
	req.Header.Set("Referer", Config.SiteURL)
	req.Header.Set("Linx-Expiry", "120")
	req.Header.Set(accessKeyHeaderName, "header-password")

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", w.Header().Get("Cache-Control"))
	}

	var payload map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if payload["access_key"] != "header-password" {
		t.Fatalf("access_key = %q, want the Linx-Access-Key header", payload["access_key"])
	}
	expiryUnix, err := strconv.ParseInt(payload["expiry"], 10, 64)
	if err != nil {
		t.Fatalf("expiry = %q", payload["expiry"])
	}
	delta := time.Until(time.Unix(expiryUnix, 0))
	if delta < 90*time.Second || delta > 150*time.Second {
		t.Fatalf("expiry is %s from now, want about 120s", delta)
	}
}
