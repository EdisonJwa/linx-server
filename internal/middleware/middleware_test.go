package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecovererWrites500AndLogsStack(t *testing.T) {
	buf := captureLog(t)

	handler := Recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/panic?secret=value", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if w.Body.String() != "Internal Server Error\n" {
		t.Fatalf("body = %q, want the generic error text", w.Body.String())
	}

	logged := buf.String()
	for _, want := range []string{"panic serving GET", "/panic", "boom", "goroutine"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log %q does not contain %q", logged, want)
		}
	}
	if strings.Contains(logged, "secret=value") {
		t.Fatalf("panic log leaked the query string: %q", logged)
	}
}

func TestRecovererDoesNotWriteASecondStatusLine(t *testing.T) {
	buf := captureLog(t)

	handler := Recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("partial"))
		panic("late boom")
	}))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/partial", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want the already written 200", w.Code)
	}
	if w.Body.String() != "partial" {
		t.Fatalf("body = %q, want only the partial response", w.Body.String())
	}
	if !strings.Contains(buf.String(), "late boom") {
		t.Fatalf("log %q does not contain the panic value", buf.String())
	}
}

func TestRealIP(t *testing.T) {
	cases := []struct {
		name       string
		realIP     string
		forwarded  string
		remoteAddr string
		want       string
	}{
		{
			name:       "X-Real-IP wins",
			realIP:     "203.0.113.9",
			forwarded:  "198.51.100.1, 198.51.100.2",
			remoteAddr: "192.0.2.10:1234",
			want:       "203.0.113.9",
		},
		{
			name:       "last X-Forwarded-For value",
			forwarded:  "198.51.100.1, 198.51.100.2",
			remoteAddr: "192.0.2.10:1234",
			want:       "198.51.100.2",
		},
		{
			name:       "single X-Forwarded-For value",
			forwarded:  "198.51.100.7",
			remoteAddr: "192.0.2.10:1234",
			want:       "198.51.100.7",
		},
		{
			name:       "no headers",
			remoteAddr: "192.0.2.10:1234",
			want:       "192.0.2.10:1234",
		},
		{
			name:       "invalid X-Real-IP falls through",
			realIP:     "not an address\ninjected",
			forwarded:  "198.51.100.4",
			remoteAddr: "192.0.2.10:1234",
			want:       "198.51.100.4",
		},
		{
			name:       "invalid forwarding is ignored",
			realIP:     "203.0.113.9\nforged",
			forwarded:  "also bad",
			remoteAddr: "192.0.2.10:1234",
			want:       "192.0.2.10:1234",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			handler := RealIP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.RemoteAddr
			}))

			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			handler.ServeHTTP(httptest.NewRecorder(), req)

			if got != tc.want {
				t.Fatalf("RemoteAddr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRequestLoggerFormatAndNoQuery(t *testing.T) {
	buf := captureLog(t)

	handler := RequestLogger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	req := httptest.NewRequest("GET", "/upload?url=https://secret.example/x?key=abc", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	handler.ServeHTTP(httptest.NewRecorder(), req)

	line := strings.TrimSpace(buf.String())
	if !strings.HasPrefix(line, `GET "/upload" from 192.0.2.10:1234 -> 418 in `) {
		t.Fatalf("log line = %q, want the historical format", line)
	}
	for _, forbidden := range []string{"secret.example", "key=abc", "?"} {
		if strings.Contains(line, forbidden) {
			t.Fatalf("log line %q leaked query data %q", line, forbidden)
		}
	}
}
