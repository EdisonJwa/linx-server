package middleware

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	oldWriter := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})
	return &buf
}

func TestRequestLoggerNeverLogsQuery(t *testing.T) {
	buf := captureLog(t)

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	handler := RequestLogger(inner)

	req := httptest.NewRequest("GET",
		"/upload?access_key=ACCESS_SECRET&key=REMOTE_SECRET&url=http%3A%2F%2Fexample.com", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	handler.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	for _, forbidden := range []string{"access_key", "ACCESS_SECRET", "REMOTE_SECRET", "url=", "?"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("log line %q contains query data %q", out, forbidden)
		}
	}
	for _, want := range []string{"/upload", "GET", "418", "192.0.2.10:1234"} {
		if !strings.Contains(out, want) {
			t.Errorf("log line %q is missing %q", out, want)
		}
	}
}
