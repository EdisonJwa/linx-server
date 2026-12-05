package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// deadlineWriter records the read deadlines the server sets, standing in for
// the real connection a handler cannot reach from a test.
type deadlineWriter struct {
	http.ResponseWriter
	deadlines []time.Time
}

func (w *deadlineWriter) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestBoundUploadBodySlidesReadDeadline(t *testing.T) {
	w := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	r := httptest.NewRequest("PUT", "/upload/slow.txt", strings.NewReader("body"))
	before := time.Now()

	boundUploadBody(w, r)

	if len(w.deadlines) != 1 {
		t.Fatalf("deadlines set while arming = %d, want 1", len(w.deadlines))
	}
	if _, err := io.ReadAll(r.Body); err != nil {
		t.Fatalf("reading the body: %v", err)
	}
	// io.ReadAll reads the four bytes and then reads once more for the EOF.
	if len(w.deadlines) != 3 {
		t.Fatalf("deadlines set after two reads = %d, want 3", len(w.deadlines))
	}
	for i, deadline := range w.deadlines {
		if !deadline.After(before) {
			t.Fatalf("deadline %d = %v, want a time after %v", i, deadline, before)
		}
		if deadline.Sub(before) > 2*uploadReadIdleTimeout {
			t.Fatalf("deadline %d = %v is further than %v after %v", i, deadline, 2*uploadReadIdleTimeout, before)
		}
	}
}

func TestBoundUploadBodyWithoutDeadlineSupport(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PUT", "/upload/slow.txt", strings.NewReader("body"))
	original := r.Body

	boundUploadBody(w, r)

	if r.Body != original {
		t.Fatal("body was wrapped although the writer cannot hold a read deadline")
	}
}

func TestIsRequestTimeout(t *testing.T) {
	if !isRequestTimeout(os.ErrDeadlineExceeded) {
		t.Fatal("a deadline error was not recognised")
	}
	if !isRequestTimeout(fmt.Errorf("copying the body: %w", os.ErrDeadlineExceeded)) {
		t.Fatal("a wrapped deadline error was not recognised")
	}
	if isRequestTimeout(io.ErrUnexpectedEOF) {
		t.Fatal("an unexpected EOF was reported as a timeout")
	}
}

// timeoutReader fails every read the way an expired connection read deadline
// does.
type timeoutReader struct{}

func (timeoutReader) Read([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }

func TestPutUploadReportsBodyTimeoutAs408(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	body := io.MultiReader(strings.NewReader("partial body"), timeoutReader{})
	w := routeRequest(h, "PUT", "/upload/slow.txt", body, nil)

	if w.Code != http.StatusRequestTimeout {
		t.Fatalf("PUT with an expiring body = %d, want 408 (body: %q)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "The upload stopped before the file arrived.") {
		t.Fatalf("body = %q, want the timeout message", w.Body.String())
	}
}

func TestPostUploadReportsBodyTimeoutAs408(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	const boundary = "linx-timeout-boundary"
	body := io.MultiReader(
		strings.NewReader("--"+boundary+"\r\nContent-Disposition: form-data; name=\"file\"; filename=\"slow.txt\"\r\n\r\npartial"),
		timeoutReader{},
	)
	w := routeRequest(h, "POST", "/upload", body, map[string]string{
		"Content-Type": "multipart/form-data; boundary=" + boundary,
		"Referer":      "http://linx.example.org/",
	})

	if w.Code != http.StatusRequestTimeout {
		t.Fatalf("POST with an expiring body = %d, want 408 (body: %q)", w.Code, w.Body.String())
	}
}

// The deadline has to travel through the middleware's response writer, which
// only exposes the connection through Unwrap.
func TestUploadArmsDeadlineThroughMiddleware(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	rec := httptest.NewRecorder()
	w := &deadlineWriter{ResponseWriter: rec}
	r := httptest.NewRequest("PUT", "/upload/deadline.txt", strings.NewReader("body"))
	h.ServeHTTP(w, r)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d, want 200 (body: %q)", rec.Code, rec.Body.String())
	}
	if len(w.deadlines) < 2 {
		t.Fatalf("deadlines set = %d, want the arm plus one per read", len(w.deadlines))
	}
}
