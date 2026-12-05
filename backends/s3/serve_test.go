package s3

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type readCloser struct {
	io.Reader
	closed bool
}

func (r *readCloser) Close() error {
	r.closed = true
	return nil
}

type getObjectFunc func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error)

func newTestBackend(get getObjectFunc) S3Backend {
	return S3Backend{bucket: "test-bucket", getObject: get}
}

// TestServeFileRangeErrorDoesNotPanic covers the failure the audit reported:
// GetObject fails while the request carries a Range header. The handler must
// answer 500 and must not commit a 206 or dereference a nil output.
func TestServeFileRangeErrorDoesNotPanic(t *testing.T) {
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if input.Range == nil {
			t.Fatal("the Range header was not forwarded to GetObject")
		}
		return nil, errors.New("backend down")
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-10")

	err := backend.ServeFile("file.txt", w, req)
	if err == nil {
		t.Fatal("ServeFile returned no error for a failed GetObject")
	}
	if err.Error() != "backend down" {
		t.Fatalf("error = %v, want the storage fault unchanged", err)
	}
	if w.Code == http.StatusPartialContent {
		t.Fatalf("ServeFile committed a 206 after a failed GetObject (code %d)", w.Code)
	}
	if w.Code != http.StatusOK {
		// httptest.NewRecorder starts at 200; guarantee nothing else was written.
		t.Fatalf("unexpected status %d after a failed GetObject", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("ServeFile wrote a body after a failed GetObject: %q", w.Body.String())
	}
}

func TestServeFileRangeErrorNotFound(t *testing.T) {
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		return nil, &types.NoSuchKey{}
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-10")

	err := backend.ServeFile("file.txt", w, req)
	if err == nil {
		t.Fatal("ServeFile returned no error for a missing object")
	}
	if err.Error() != "File not found." {
		t.Fatalf("error = %v, want the NotFoundErr mapping", err)
	}
	if w.Code == http.StatusPartialContent {
		t.Fatal("ServeFile committed a 206 for a missing object")
	}
}

// TestServeFileRangeIgnoredByProvider covers the second panic shape: the
// provider answers 200 with the whole object and no ContentRange.
func TestServeFileRangeIgnoredByProvider(t *testing.T) {
	body := &readCloser{Reader: strings.NewReader("0123456789")}
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		return &s3.GetObjectOutput{
			Body:          body,
			ContentLength: aws.Int64(10),
		}, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-4")

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error for a full response: %v", err)
	}

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 when the provider ignored the range", w.Code)
	}
	if got := w.Header().Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range = %q, want it unset", got)
	}
	if got := w.Header().Get("Content-Length"); got != "10" {
		t.Fatalf("Content-Length = %q, want 10", got)
	}
	if w.Body.String() != "0123456789" {
		t.Fatalf("body = %q, want the full object", w.Body.String())
	}
	if !body.closed {
		t.Fatal("ServeFile did not close the GetObject body")
	}
}

func TestServeFileRangeHonoured(t *testing.T) {
	body := &readCloser{Reader: strings.NewReader("01234")}
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if aws.ToString(input.Range) != "bytes=0-4" {
			t.Fatalf("Range = %q, want the client value", aws.ToString(input.Range))
		}
		return &s3.GetObjectOutput{
			Body:          body,
			ContentRange:  aws.String("bytes 0-4/10"),
			ContentLength: aws.Int64(5),
		}, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-4")

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}

	if w.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", w.Code)
	}
	if got := w.Header().Get("Content-Range"); got != "bytes 0-4/10" {
		t.Fatalf("Content-Range = %q", got)
	}
	if got := w.Header().Get("Content-Length"); got != "5" {
		t.Fatalf("Content-Length = %q, want 5", got)
	}
	if got := w.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("Accept-Ranges = %q", got)
	}
	if w.Body.String() != "01234" {
		t.Fatalf("body = %q, want the range content", w.Body.String())
	}
	if !body.closed {
		t.Fatal("ServeFile did not close the GetObject body")
	}
}

func TestServeFileFullObject(t *testing.T) {
	body := &readCloser{Reader: strings.NewReader("whole")}
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if input.Range != nil {
			t.Fatalf("Range = %q, want it unset", aws.ToString(input.Range))
		}
		return &s3.GetObjectOutput{Body: body, ContentLength: aws.Int64(5)}, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if w.Body.String() != "whole" {
		t.Fatalf("body = %q, want the whole object", w.Body.String())
	}
}

// TestServeFileNilOutput guards the defensive branch for a provider that
// returns neither an error nor an output.
func TestServeFileNilOutput(t *testing.T) {
	backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		return nil, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-10")

	err := backend.ServeFile("file.txt", w, req)
	if err == nil {
		t.Fatal("ServeFile returned no error for an empty GetObject response")
	}
	if w.Code == http.StatusPartialContent {
		t.Fatal("ServeFile committed a 206 for an empty GetObject response")
	}
}

// TestServeFileErrorMapping pins the S3 v2 errors that mean "no such object".
// GetObject answers NoSuchKey; HeadObject answers NotFound from the 404 status.
// Everything else must reach the caller unchanged.
func TestServeFileErrorMapping(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantErr string
	}{
		{"NoSuchKey", &types.NoSuchKey{}, "File not found."},
		{"NotFound", &types.NotFound{}, "File not found."},
		{"generic NoSuchKey", &smithy.GenericAPIError{Code: "NoSuchKey"}, "File not found."},
		{"generic NotFound", &smithy.GenericAPIError{Code: "NotFound"}, "File not found."},
		{"wrapped NotFound", &smithy.OperationError{ServiceID: "S3", OperationName: "GetObject", Err: &types.NotFound{}}, "File not found."},
		{"AccessDenied", &smithy.GenericAPIError{Code: "AccessDenied"}, "AccessDenied"},
		{"storage fault", errors.New("connection reset by peer"), "connection reset by peer"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := newTestBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
				return nil, tc.err
			})

			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/file.txt", nil)

			err := backend.ServeFile("file.txt", w, req)
			if err == nil {
				t.Fatal("ServeFile returned no error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
			if w.Code == http.StatusPartialContent {
				t.Fatal("ServeFile committed a 206 for a failed GetObject")
			}
			if w.Body.Len() != 0 {
				t.Fatalf("ServeFile wrote a body after a failed GetObject: %q", w.Body.String())
			}
		})
	}
}

// TestIsNotFound pins the predicate shared by Exists, Head, Get and ServeFile.
func TestIsNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"NoSuchKey", &types.NoSuchKey{}, true},
		{"NotFound", &types.NotFound{}, true},
		{"NoSuchBucket", &types.NoSuchBucket{}, false},
		{"AccessDenied", &smithy.GenericAPIError{Code: "AccessDenied"}, false},
		{"plain error", errors.New("NoSuchKey"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNotFound(tc.err); got != tc.want {
				t.Fatalf("isNotFound(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestPartialResponse(t *testing.T) {
	cases := []struct {
		name           string
		result         *s3.GetObjectOutput
		rangeRequested bool
		wantPartial    bool
		wantRange      string
		wantLength     string
	}{
		{"nil result", nil, true, false, "", ""},
		{"no content range", &s3.GetObjectOutput{ContentLength: aws.Int64(7)}, true, false, "", "7"},
		{"empty content range", &s3.GetObjectOutput{ContentRange: aws.String(""), ContentLength: aws.Int64(7)}, true, false, "", "7"},
		{"nil content length", &s3.GetObjectOutput{ContentRange: aws.String("bytes 0-1/2")}, true, true, "bytes 0-1/2", ""},
		{"full range", &s3.GetObjectOutput{ContentRange: aws.String("bytes 0-9/10"), ContentLength: aws.Int64(10)}, true, true, "bytes 0-9/10", "10"},
		{"content range without a range request", &s3.GetObjectOutput{ContentRange: aws.String("bytes 0-9/10"), ContentLength: aws.Int64(10)}, false, false, "", "10"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers, partial := partialResponse(tc.result, tc.rangeRequested)
			if partial != tc.wantPartial {
				t.Fatalf("partial = %v, want %v", partial, tc.wantPartial)
			}
			if got := headers["Content-Range"]; got != tc.wantRange {
				t.Fatalf("Content-Range = %q, want %q", got, tc.wantRange)
			}
			if got := headers["Content-Length"]; got != tc.wantLength {
				t.Fatalf("Content-Length = %q, want %q", got, tc.wantLength)
			}
			if partial && tc.wantLength != "" {
				if _, err := strconv.Atoi(headers["Content-Length"]); err != nil {
					t.Fatalf("Content-Length is not an integer: %v", err)
				}
			}
		})
	}
}
