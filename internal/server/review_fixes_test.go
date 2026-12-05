package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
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
