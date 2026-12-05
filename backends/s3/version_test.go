package s3

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// versionedBackend builds a backend whose GetObject is the given fake. The
// svc client is nil, so a missing fake is a test failure rather than a network
// call.
func versionedBackend(get getObjectFunc) S3Backend {
	return S3Backend{bucket: "test-bucket", getObject: get}
}

// expectedMetadata is the record the caller read and authorized. Its user
// metadata map is what a real store returns from GetObject.
func expectedMetadata() backends.Metadata {
	return backends.Metadata{
		Expiry:    time.Unix(1700000000, 0),
		DeleteKey: "delete-key",
		AccessKey: "access-key",
		Sha256sum: "abc123",
		Mimetype:  "text/plain",
		Size:      5,
		ETag:      `"etag-1"`,
		Version:   `"etag-1"`,
	}
}

func objectResult(body io.ReadCloser, expected backends.Metadata) *s3.GetObjectOutput {
	return &s3.GetObjectOutput{
		Body:          body,
		ContentLength: aws.Int64(expected.Size),
		ETag:          aws.String(expected.ETag),
		Metadata:      mapMetadata(expected),
	}
}

// TestServeVersionChecksTheAuthorizedObject pins what the conditional read is:
// the application's entity tag is sent as If-Match, no version is named (that
// would need s3:GetObjectVersion), and the requested range is forwarded.
func TestServeVersionChecksTheAuthorizedObject(t *testing.T) {
	expected := expectedMetadata()
	body := &readCloser{Reader: strings.NewReader("01234")}

	var sawInput *s3.GetObjectInput
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		sawInput = input
		result := objectResult(body, expected)
		result.ContentRange = aws.String("bytes 0-4/5")
		return result, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)
	req.Header.Set("Range", "bytes=0-4")

	if err := backend.ServeVersion("file.txt", expected, w, req); err != nil {
		t.Fatalf("ServeVersion returned an error: %v", err)
	}

	if got := aws.ToString(sawInput.IfMatch); got != `"etag-1"` {
		t.Fatalf("If-Match = %q, want the quoted authorized ETag", got)
	}
	if sawInput.VersionId != nil {
		t.Fatalf("VersionId = %q, want it unset: naming a version needs s3:GetObjectVersion", aws.ToString(sawInput.VersionId))
	}
	if got := aws.ToString(sawInput.Range); got != "bytes=0-4" {
		t.Fatalf("Range = %q, want the client value", got)
	}
	if w.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", w.Code)
	}
	if w.Body.String() != "01234" {
		t.Fatalf("body = %q, want the range content", w.Body.String())
	}
	if !body.closed {
		t.Fatal("ServeVersion did not close the GetObject body")
	}
}

// TestServeVersionRefusesADifferentETag is the replacement between the
// authorization check and the read: S3 answers with other bytes (or refuses
// the condition). Either way the old response must not be written.
func TestServeVersionRefusesADifferentETag(t *testing.T) {
	expected := expectedMetadata()
	body := &readCloser{Reader: strings.NewReader("new-bytes")}

	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		result := objectResult(body, expected)
		result.ETag = aws.String(`"etag-2"`)
		return result, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)

	err := backend.ServeVersion("file.txt", expected, w, req)
	if !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("error = %v, want ErrVersionChanged", err)
	}
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("ServeVersion wrote a response for a changed object: status %d, body %q", w.Code, w.Body.String())
	}
	if !body.closed {
		t.Fatal("ServeVersion did not close the body of the refused object")
	}
}

// TestServeVersionRefusesMetadataOnlyChange is the case an ETag alone cannot
// catch: CopyObject rewrote the record (here the access key was removed) while
// the bytes, and therefore the tag, stayed the same. Serving it would answer a
// password-protected request from an object that is now public.
func TestServeVersionRefusesMetadataOnlyChange(t *testing.T) {
	expected := expectedMetadata()
	changed := expected
	changed.AccessKey = ""
	changed.DeleteKey = "other-delete-key"
	changed.Expiry = time.Unix(1800000000, 0)

	body := &readCloser{Reader: strings.NewReader("abc12")}
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		return objectResult(body, changed), nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)

	err := backend.ServeVersion("file.txt", expected, w, req)
	if !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("error = %v, want ErrVersionChanged for the same ETag with new metadata", err)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("ServeVersion wrote a body for a changed record: %q", w.Body.String())
	}
	if !body.closed {
		t.Fatal("ServeVersion did not close the body of the refused object")
	}
}

// TestServeVersionComparesVersionID covers a versioned bucket: the returned
// version proves which generation was read, and a newer one is refused even
// though the metadata map and the tag match.
func TestServeVersionComparesVersionID(t *testing.T) {
	expected := expectedMetadata()
	expected.Version = "version-1"

	body := &readCloser{Reader: strings.NewReader("abc12")}
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		result := objectResult(body, expected)
		result.VersionId = aws.String("version-2")
		return result, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)

	err := backend.ServeVersion("file.txt", expected, w, req)
	if !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("error = %v, want ErrVersionChanged for another version", err)
	}
	if !body.closed {
		t.Fatal("ServeVersion did not close the body of the refused object")
	}
}

// TestServeVersionAcceptsAStoreWithoutValidators keeps the compatible-store
// path working: an endpoint that reports neither an ETag nor a version ID is
// held to the user metadata it returned, which is the only identity it offers.
func TestServeVersionAcceptsAStoreWithoutValidators(t *testing.T) {
	expected := expectedMetadata()
	expected.ETag = ""
	expected.Version = ""

	body := &readCloser{Reader: strings.NewReader("abc12")}
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if input.IfMatch != nil {
			t.Fatalf("If-Match = %q, want it unset without a known ETag", aws.ToString(input.IfMatch))
		}
		return &s3.GetObjectOutput{
			Body:          body,
			ContentLength: aws.Int64(expected.Size),
			Metadata:      mapMetadata(expected),
		}, nil
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil)

	if err := backend.ServeVersion("file.txt", expected, w, req); err != nil {
		t.Fatalf("ServeVersion returned an error for an unchanged object: %v", err)
	}
	if w.Body.String() != "abc12" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

// TestServeVersionMapsPreconditionFailed covers the answers a conditional read
// gets when the object changed: an error code and a bare 412 status, which is
// all some S3-compatible services send.
func TestServeVersionMapsPreconditionFailed(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"error code", &smithy.GenericAPIError{Code: "PreconditionFailed", Message: "At least one of the pre-conditions you specified did not hold"}},
		{"bare status", &smithyhttp.ResponseError{
			Response: &smithyhttp.Response{Response: &http.Response{StatusCode: http.StatusPreconditionFailed}},
			Err:      errors.New("PreconditionFailed"),
		}},
		{"NoSuchVersion", &smithy.GenericAPIError{Code: "NoSuchVersion", Message: "The specified version does not exist."}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
				return nil, tc.err
			})

			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/file.txt", nil)

			err := backend.ServeVersion("file.txt", expectedMetadata(), w, req)
			if !errors.Is(err, backends.ErrVersionChanged) {
				t.Fatalf("error = %v, want ErrVersionChanged", err)
			}
			if w.Body.Len() != 0 {
				t.Fatalf("ServeVersion wrote a body for a refused read: %q", w.Body.String())
			}
		})
	}
}

// TestGetVersionChecksBeforeReturning pins the checked read used for a display
// or a torrent: the body is only handed out when the object is still the one
// authorized, and a refused body is closed rather than leaked.
func TestGetVersionChecksBeforeReturning(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		expected := expectedMetadata()
		body := &readCloser{Reader: strings.NewReader("abc12")}
		backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return objectResult(body, expected), nil
		})

		reader, err := backend.GetVersion(context.Background(), "file.txt", expected)
		if err != nil {
			t.Fatalf("GetVersion returned an error: %v", err)
		}
		if reader == nil {
			t.Fatal("GetVersion returned no reader")
		}
		defer reader.Close()

		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("reading the returned body: %v", err)
		}
		if string(got) != "abc12" {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("changed", func(t *testing.T) {
		expected := expectedMetadata()
		body := &readCloser{Reader: strings.NewReader("abc12")}
		backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			result := objectResult(body, expected)
			result.ETag = aws.String(`"etag-2"`)
			return result, nil
		})

		reader, err := backend.GetVersion(context.Background(), "file.txt", expected)
		if !errors.Is(err, backends.ErrVersionChanged) {
			t.Fatalf("error = %v, want ErrVersionChanged", err)
		}
		if reader != nil {
			reader.Close()
			t.Fatal("GetVersion returned a reader for a changed object")
		}
		if !body.closed {
			t.Fatal("GetVersion did not close the refused body")
		}
	})
}

// TestCheckedReadFallsBackWhenConditionalReadsAreUnsupported: a store that
// answers NotImplemented for a conditional GetObject is read unconditionally
// and held to the metadata it returns, instead of failing every download.
func TestCheckedReadFallsBackWhenConditionalReadsAreUnsupported(t *testing.T) {
	expected := expectedMetadata()
	body := &readCloser{Reader: strings.NewReader("abc12")}

	calls := 0
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		calls++
		if input.IfMatch != nil {
			return nil, &smithy.GenericAPIError{Code: "NotImplemented", Message: "A header you provided implies functionality that is not implemented"}
		}
		return objectResult(body, expected), nil
	})

	reader, err := backend.GetVersion(context.Background(), "file.txt", expected)
	if err != nil {
		t.Fatalf("GetVersion returned an error for an unchanged object: %v", err)
	}
	defer reader.Close()

	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("reading the returned body: %v", err)
	}
	if string(got) != "abc12" {
		t.Fatalf("body = %q", got)
	}
	if calls != 2 {
		t.Fatalf("GetObject called %d time(s), want the conditional read and its fallback", calls)
	}
}

// TestCheckedReadRefusesAChangedObjectAfterFallback: the fallback is not a way
// around the check. A store that cannot do conditional reads still has to
// return metadata for the object the caller authorized.
func TestCheckedReadRefusesAChangedObjectAfterFallback(t *testing.T) {
	expected := expectedMetadata()
	changed := expected
	changed.AccessKey = ""

	body := &readCloser{Reader: strings.NewReader("abc12")}
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		if input.IfMatch != nil {
			return nil, &smithy.GenericAPIError{Code: "NotImplemented"}
		}
		return objectResult(body, changed), nil
	})

	reader, err := backend.GetVersion(context.Background(), "file.txt", expected)
	if !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("error = %v, want ErrVersionChanged", err)
	}
	if reader != nil {
		reader.Close()
		t.Fatal("GetVersion returned a reader for a changed record")
	}
	if !body.closed {
		t.Fatal("GetVersion did not close the refused body")
	}
}

// TestGetVersionCancelledBeforeReading: a request that is already gone must not
// start an S3 read.
func TestGetVersionCancelledBeforeReading(t *testing.T) {
	called := false
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		called = true
		return nil, errors.New("should not be called")
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := backend.GetVersion(ctx, "file.txt", expectedMetadata())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("GetVersion started a read for a cancelled context")
	}
}

// TestServeVersionPropagatesReadCancellation: the request context bounds the
// S3 read itself, so a client that went away stops the transfer.
func TestServeVersionPropagatesReadCancellation(t *testing.T) {
	backend := versionedBackend(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
		return nil, ctx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file.txt", nil).WithContext(ctx)

	err := backend.ServeVersion("file.txt", expectedMetadata(), w, req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestCommitReportsObjectIdentity: the metadata an upload returns carries the
// tag S3 assigned, so the very next ServeVersion can pin it.
func TestCommitReportsObjectIdentity(t *testing.T) {
	var uploaded []byte
	backend := S3Backend{
		bucket: "test-bucket",
		upload: func(ctx context.Context, input *s3.PutObjectInput) (*manager.UploadOutput, error) {
			data, err := io.ReadAll(input.Body)
			if err != nil {
				return nil, err
			}
			uploaded = data
			return &manager.UploadOutput{ETag: aws.String(`"etag-new"`)}, nil
		},
	}

	staged, err := backend.Stage(context.Background(), strings.NewReader("abc12"), true)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	defer staged.Close()

	m, err := staged.Commit(context.Background(), "file.txt", time.Unix(1700000000, 0), "delete", "access")
	if err != nil {
		t.Fatalf("Commit returned an error: %v", err)
	}
	if string(uploaded) != "abc12" {
		t.Fatalf("uploaded body = %q, want the staged bytes", uploaded)
	}
	if m.ETag != `"etag-new"` {
		t.Fatalf("ETag = %q, want the uploaded object's tag", m.ETag)
	}
	if m.Version != `"etag-new"` {
		t.Fatalf("Version = %q, want the tag when the store reports no version ID", m.Version)
	}
	if m.AccessKey != "access" || m.DeleteKey != "delete" || m.Size != 5 || m.Sha256sum == "" {
		t.Fatalf("metadata = %+v, want the committed record", m)
	}
}

// TestCommitPropagatesCancellation: a cancelled request stops the upload
// instead of finishing it for nobody. The staged bytes stay owned until Close.
func TestCommitPropagatesCancellation(t *testing.T) {
	backend := S3Backend{
		bucket: "test-bucket",
		upload: func(ctx context.Context, input *s3.PutObjectInput) (*manager.UploadOutput, error) {
			return nil, ctx.Err()
		},
	}

	staged, err := backend.Stage(context.Background(), strings.NewReader("abc12"), false)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	defer staged.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := staged.Commit(ctx, "file.txt", time.Time{}, "delete", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Commit error = %v, want context.Canceled", err)
	}
}

// TestCommitRefusesASecondUse: a staged upload is committed once. Reusing it
// must fail rather than resend bytes that Close may already have removed.
func TestCommitRefusesASecondUse(t *testing.T) {
	backend := S3Backend{
		bucket: "test-bucket",
		upload: func(ctx context.Context, input *s3.PutObjectInput) (*manager.UploadOutput, error) {
			return &manager.UploadOutput{}, nil
		},
	}

	staged, err := backend.Stage(context.Background(), strings.NewReader("abc12"), false)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	if _, err := staged.Commit(context.Background(), "file.txt", time.Time{}, "delete", ""); err != nil {
		t.Fatalf("first Commit: %v", err)
	}
	if _, err := staged.Commit(context.Background(), "file.txt", time.Time{}, "delete", ""); err == nil {
		t.Fatal("second Commit succeeded on a spent staged upload")
	}
	if err := staged.Close(); err != nil {
		t.Fatalf("Close after Commit: %v", err)
	}
}
