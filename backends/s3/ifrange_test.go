package s3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// newIfRangeBackend builds a backend whose GetObject answers with one full
// object and whose HeadObject reports one modification time.
func newIfRangeBackend(modified time.Time) S3Backend {
	return S3Backend{
		bucket: "test-bucket",
		getObject: func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return &s3.GetObjectOutput{
				Body:          &readCloser{Reader: strings.NewReader("0123456789")},
				ContentLength: aws.Int64(10),
			}, nil
		},
		headObject: func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
			return &s3.HeadObjectOutput{LastModified: aws.Time(modified)}, nil
		},
	}
}

// rangeRequest builds the request the application's file handler makes: the
// response already carries the ETag it advertises for the public object.
func rangeRequest(rangeHeader, ifRange, etag string) (*httptest.ResponseRecorder, *http.Request) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", rangeHeader)
	if ifRange != "" {
		req.Header.Set("If-Range", ifRange)
	}
	if etag != "" {
		w.Header().Set("Etag", etag)
	}
	return w, req
}

// TestIfRangeStaleETagSendsTheWholeObject is the reported defect: the client's
// If-Range names the representation it ranged against, the stored file has
// since been replaced, so the ranges describe bytes that are not there any
// more. The whole current object must be sent as a 200 rather than a slice of
// it as a 206.
func TestIfRangeStaleETagSendsTheWholeObject(t *testing.T) {
	backend := newIfRangeBackend(time.Time{})

	w, req := rangeRequest("bytes=0-4", `"stale"`, `"current"`)

	var sawInput *s3.GetObjectInput
	backend.getObject = func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		sawInput = input
		return &s3.GetObjectOutput{
			Body:          &readCloser{Reader: strings.NewReader("0123456789")},
			ContentLength: aws.Int64(10),
		}, nil
	}

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}

	if sawInput.Range != nil {
		t.Fatalf("Range = %q, want it dropped for a stale If-Range", aws.ToString(sawInput.Range))
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range = %q, want it unset for a full response", got)
	}
	if w.Body.String() != "0123456789" {
		t.Fatalf("body = %q, want the whole object", w.Body.String())
	}
}

// TestIfRangeMatchingETagKeepsTheRange is the other side: the same validator
// the response advertises lets the backend ask for the range and answer 206.
func TestIfRangeMatchingETagKeepsTheRange(t *testing.T) {
	backend := newIfRangeBackend(time.Time{})
	backend.getObject = func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if got := aws.ToString(input.Range); got != "bytes=0-4" {
			t.Fatalf("Range = %q, want the client value", got)
		}
		return &s3.GetObjectOutput{
			Body:          &readCloser{Reader: strings.NewReader("01234")},
			ContentRange:  aws.String("bytes 0-4/10"),
			ContentLength: aws.Int64(5),
		}, nil
	}

	w, req := rangeRequest("bytes=0-4", `"current"`, `"current"`)

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}
	if w.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", w.Code)
	}
	if got := w.Header().Get("Content-Range"); got != "bytes 0-4/10" {
		t.Fatalf("Content-Range = %q", got)
	}
	if w.Body.String() != "01234" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

// TestIfRangeWeakETagNeverMatches: a weak tag only ever satisfies the weak
// comparison, and If-Range requires a strong one.
func TestIfRangeWeakETagNeverMatches(t *testing.T) {
	backend := newIfRangeBackend(time.Time{})

	w, req := rangeRequest("bytes=0-4", `W/"current"`, `"current"`)

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 for a weak If-Range tag", w.Code)
	}
	if w.Body.String() != "0123456789" {
		t.Fatalf("body = %q, want the whole object", w.Body.String())
	}
}

// TestIfRangeDate covers the date form: only an exactly matching modification
// time keeps the range, and an unknown one drops it.
func TestIfRangeDate(t *testing.T) {
	modified := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name       string
		ifRange    string
		wantStatus int
		wantRange  bool
	}{
		{"matching date", modified.Format(http.TimeFormat), http.StatusPartialContent, true},
		{"stale date", modified.Add(-time.Hour).Format(http.TimeFormat), http.StatusOK, false},
		{"unparseable", "not a date", http.StatusOK, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := newIfRangeBackend(modified)
			sawRange := false
			backend.getObject = func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
				if input.Range != nil {
					sawRange = true
					return &s3.GetObjectOutput{
						Body:          &readCloser{Reader: strings.NewReader("01234")},
						ContentRange:  aws.String("bytes 0-4/10"),
						ContentLength: aws.Int64(5),
					}, nil
				}
				return &s3.GetObjectOutput{
					Body:          &readCloser{Reader: strings.NewReader("0123456789")},
					ContentLength: aws.Int64(10),
				}, nil
			}

			w, req := rangeRequest("bytes=0-4", tc.ifRange, "")

			if err := backend.ServeFile("file.txt", w, req); err != nil {
				t.Fatalf("ServeFile returned an error: %v", err)
			}
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantStatus)
			}
			if sawRange != tc.wantRange {
				t.Fatalf("Range forwarded = %v, want %v", sawRange, tc.wantRange)
			}
		})
	}
}

// TestIfRangeUsesTheAdvertisedLastModified: when the response already carries a
// modification date, the comparison uses it and no HeadObject call is made.
func TestIfRangeUsesTheAdvertisedLastModified(t *testing.T) {
	modified := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	headCalls := 0
	backend := S3Backend{
		bucket: "test-bucket",
		getObject: func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return &s3.GetObjectOutput{
				Body:          &readCloser{Reader: strings.NewReader("01234")},
				ContentRange:  aws.String("bytes 0-4/10"),
				ContentLength: aws.Int64(5),
			}, nil
		},
		headObject: func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
			headCalls++
			return &s3.HeadObjectOutput{LastModified: aws.Time(modified)}, nil
		},
	}

	w, req := rangeRequest("bytes=0-4", modified.Format(http.TimeFormat), "")
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}
	if headCalls != 0 {
		t.Fatalf("HeadObject called %d time(s) with the date already advertised", headCalls)
	}
	if w.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", w.Code)
	}
}

// TestIfRangeWithoutRangeHeaderSkipsTheCheck: If-Range matters only beside a
// Range, so a plain GET must not cost a HeadObject call.
func TestIfRangeWithoutRangeHeaderSkipsTheCheck(t *testing.T) {
	headCalls := 0
	backend := S3Backend{
		bucket: "test-bucket",
		getObject: func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			if input.Range != nil {
				t.Fatal("Range was forwarded without a Range header")
			}
			return &s3.GetObjectOutput{
				Body:          &readCloser{Reader: strings.NewReader("whole")},
				ContentLength: aws.Int64(5),
			}, nil
		},
		headObject: func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
			headCalls++
			return &s3.HeadObjectOutput{}, nil
		},
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("If-Range", `"something"`)

	if err := backend.ServeFile("file.txt", w, req); err != nil {
		t.Fatalf("ServeFile returned an error: %v", err)
	}
	if headCalls != 0 {
		t.Fatalf("HeadObject called %d time(s) without a Range header", headCalls)
	}
	if w.Code != http.StatusOK || w.Body.String() != "whole" {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
}

// TestIfRangeDatePropagatesStorageFault: a failed lookup is reported rather
// than silently treated as "not modified", which would serve the wrong bytes
// for the range.
func TestIfRangeDatePropagatesStorageFault(t *testing.T) {
	storageErr := errors.New("backend down")
	backend := S3Backend{
		bucket: "test-bucket",
		getObject: func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return &s3.GetObjectOutput{
				Body:          &readCloser{Reader: strings.NewReader("ignored")},
				ContentLength: aws.Int64(7),
			}, nil
		},
		headObject: func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
			return nil, storageErr
		},
	}

	w, req := rangeRequest("bytes=0-4", time.Now().UTC().Format(http.TimeFormat), "")

	err := backend.ServeFile("file.txt", w, req)
	if !errors.Is(err, storageErr) {
		t.Fatalf("error = %v, want the storage fault", err)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("ServeFile wrote a body after a failed lookup: %q", w.Body.String())
	}
}

// TestIfRangeMissingHeadIsNotFound maps a vanished object while resolving the
// date, so the handler answers 404 rather than a range of nothing.
func TestIfRangeMissingHeadIsNotFound(t *testing.T) {
	backend := S3Backend{
		bucket: "test-bucket",
		getObject: func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return nil, errors.New("should not be called")
		},
		headObject: func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
			return nil, &types.NotFound{}
		},
	}

	w, req := rangeRequest("bytes=0-4", time.Now().UTC().Format(http.TimeFormat), "")

	err := backend.ServeFile("file.txt", w, req)
	if !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("error = %v, want NotFoundErr", err)
	}
}
