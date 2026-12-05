package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/helpers"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// Error codes an S3 service uses for an object that is not there, for a
// version that is not there, and for a conditional read that no longer
// matches. GetObject answers NoSuchKey, HeadObject answers NotFound from the
// 404 status, a pinned version answers NoSuchVersion, and If-Match answers
// PreconditionFailed (or a bare 412).
const (
	errCodeNoSuchKey          = "NoSuchKey"
	errCodeNotFound           = "NotFound"
	errCodeNoSuchVersion      = "NoSuchVersion"
	errCodePreconditionFailed = "PreconditionFailed"
	errCodeNotImplemented     = "NotImplemented"
)

// spoolPrefix names the temporary file a staged upload is written to before it
// is sent to the bucket.
const spoolPrefix = "linx-server-upload"

var errEmptyResponse = errors.New("empty GetObject response")

// errNoClient reports a backend built without an S3 client and without a test
// substitute, which only a misconfigured backend can be.
var errNoClient = errors.New("s3: backend has no client")

type S3Backend struct {
	bucket string
	svc    *s3.Client

	// getObject, headObject and upload override the SDK calls when set. They
	// exist so the response handling and the version checks can be tested
	// without an S3 endpoint.
	getObject  func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error)
	headObject func(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error)
	upload     func(ctx context.Context, input *s3.PutObjectInput) (*manager.UploadOutput, error)
}

// The concrete backend keeps the legacy interfaces while also offering staged
// writes and version-bound reads. The compile-time checks keep the contracts
// from drifting apart.
var (
	_ backends.StorageBackend     = S3Backend{}
	_ backends.MetaStorageBackend = S3Backend{}
	_ backends.StagingBackend     = S3Backend{}
	_ backends.VersionedBackend   = S3Backend{}
	_ backends.StagedUpload       = (*stagedUpload)(nil)
)

// fetchObject reads an object through the configured getter. The unexported
// indirection keeps the production path identical while allowing tests to
// substitute the GetObject call.
func (b S3Backend) fetchObject(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
	if b.getObject != nil {
		return b.getObject(ctx, input)
	}
	if b.svc == nil {
		return nil, errNoClient
	}

	return b.svc.GetObject(ctx, input)
}

// fetchHead reads an object's headers through the configured getter.
func (b S3Backend) fetchHead(ctx context.Context, input *s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
	if b.headObject != nil {
		return b.headObject(ctx, input)
	}
	if b.svc == nil {
		return nil, errNoClient
	}

	return b.svc.HeadObject(ctx, input)
}

// uploadObject sends an object through the configured uploader. The context
// bounds the transfer, including every part of a multipart upload.
func (b S3Backend) uploadObject(ctx context.Context, input *s3.PutObjectInput) (*manager.UploadOutput, error) {
	if b.upload != nil {
		return b.upload(ctx, input)
	}
	if b.svc == nil {
		return nil, errNoClient
	}

	uploader := manager.NewUploader(b.svc)
	return uploader.Upload(ctx, input)
}

// isNotFound reports whether err is the service's answer for a missing object.
func isNotFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == errCodeNoSuchKey || apiErr.ErrorCode() == errCodeNotFound
	}

	return false
}

// isNoSuchVersion reports whether the service refused a pinned version that
// no longer exists.
func isNoSuchVersion(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == errCodeNoSuchVersion
	}

	return false
}

// isPreconditionFailed reports whether the service refused an If-Match read.
// Some S3-compatible services answer the bare 412 status without an error code
// in the body, so the status is checked as well.
func isPreconditionFailed(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == errCodePreconditionFailed {
		return true
	}

	var responseErr *smithyhttp.ResponseError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == http.StatusPreconditionFailed
}

// isNotImplemented reports a service that does not support a request feature
// at all, such as a conditional GetObject. It is not a storage fault, so a
// read can fall back to checking what the service returned instead.
func isNotImplemented(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == errCodeNotImplemented {
		return true
	}

	var responseErr *smithyhttp.ResponseError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == http.StatusNotImplemented
}

// mapNotFound translates a missing-object error into backends.NotFoundErr and
// leaves every other error, including storage faults, untouched.
func mapNotFound(err error) error {
	if isNotFound(err) {
		return backends.NotFoundErr
	}

	return err
}

func (b S3Backend) Delete(key string) error {
	_, err := b.svc.DeleteObject(context.Background(), &s3.DeleteObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return err
	}
	return nil
}

// Exists reports whether an object is stored under key. An object that is
// simply not there is (false, nil); only a storage fault is an error.
func (b S3Backend) Exists(key string) (bool, error) {
	_, err := b.svc.HeadObject(context.Background(), &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err == nil {
		return true, nil
	}
	if isNotFound(err) {
		return false, nil
	}
	return false, err
}

func (b S3Backend) Head(key string) (metadata backends.Metadata, err error) {
	result, err := b.fetchHead(context.Background(), &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return metadata, mapNotFound(err)
	}
	if result == nil {
		return metadata, errEmptyResponse
	}

	metadata, err = unmapMetadata(result.Metadata)
	if err != nil {
		return metadata, err
	}

	// The validator is not part of the user metadata this backend writes: it
	// describes the stored object and is only reported by the service itself.
	metadata = withVersion(metadata, result.VersionId, result.ETag)

	return metadata, nil
}

func (b S3Backend) Get(key string) (metadata backends.Metadata, r io.ReadCloser, err error) {
	result, err := b.svc.GetObject(context.Background(), &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return metadata, nil, mapNotFound(err)
	}

	metadata, err = unmapMetadata(result.Metadata)
	if err != nil {
		result.Body.Close()
		return metadata, nil, err
	}
	metadata = withVersion(metadata, result.VersionId, result.ETag)

	return metadata, result.Body, nil
}

// withVersion records the object identity S3 reported. A versioned bucket
// answers with a version ID, which pins the exact generation of the object;
// without one the ETag is the only validator, so it becomes the version too.
func withVersion(m backends.Metadata, versionID, etag *string) backends.Metadata {
	if value := aws.ToString(etag); value != "" {
		m.ETag = value
	}
	if value := aws.ToString(versionID); value != "" {
		m.Version = value
	} else if m.ETag != "" {
		m.Version = m.ETag
	}
	return m
}

// pinnedVersion reports whether Version names a version rather than an ETag.
func pinnedVersion(m backends.Metadata) bool {
	return m.Version != "" && m.Version != m.ETag
}

// normalizeETag drops the quoting S3 uses in the header so the same tag
// written by different S3-compatible services still compares equal.
func normalizeETag(etag string) string {
	return strings.Trim(etag, "\"")
}

// ifMatchValue is the conditional header value for etag. RFC 9110 wants the
// entity tag quoted; services that report it unquoted are quoted here.
func ifMatchValue(etag string) string {
	return `"` + normalizeETag(etag) + `"`
}

// sameRecord reports whether the user metadata S3 returned describes the
// record the caller authorized. This is the check that survives an ETag:
// replacing an object's metadata through CopyObject rewrites the access key,
// expiry or delete key while the bytes, and therefore the tag, stay the same.
func sameRecord(input map[string]string, expected backends.Metadata) bool {
	current, err := unmapMetadata(input)
	if err != nil {
		return false
	}

	if expected.Sha256sum != "" && current.Sha256sum != expected.Sha256sum {
		return false
	}
	if expected.Size != 0 && current.Size != expected.Size {
		return false
	}
	if expected.Mimetype != "" && current.Mimetype != expected.Mimetype {
		return false
	}
	if !expected.Expiry.IsZero() && current.Expiry.Unix() != expected.Expiry.Unix() {
		return false
	}
	// The access key is what authorized the read, and the delete key is what
	// authorizes a replacement: both must still describe the same object.
	return current.AccessKey == expected.AccessKey && current.DeleteKey == expected.DeleteKey
}

// matchesExpected reports whether the object S3 answered with is still the one
// the caller authorized.
//
// A matching ETag alone is not proof: a metadata-only replacement (a new
// access key or expiry, written with CopyObject) leaves the tag of identical
// bytes unchanged, so the same tag can describe a record that no longer
// applies. The returned user metadata is therefore always compared. A version
// ID, when both sides report one, pins the exact generation as well and is
// checked too.
func matchesExpected(result *s3.GetObjectOutput, expected backends.Metadata) bool {
	if pinnedVersion(expected) {
		if got := aws.ToString(result.VersionId); got != "" && got != expected.Version {
			return false
		}
	}
	if expected.ETag != "" {
		if got := aws.ToString(result.ETag); got != "" && normalizeETag(got) != normalizeETag(expected.ETag) {
			return false
		}
	}

	return sameRecord(result.Metadata, expected)
}

// partialResponse describes the headers for a GetObject result. When a range
// was requested and the provider answered with a Content-Range, the response is
// a 206 for that range and its length. Any other result (a provider that
// ignored the Range header, or a request without one) is a normal 200 whose
// length is the one the provider reported. A Content-Range that does not
// describe the response is dropped rather than emitted with a 200.
func partialResponse(result *s3.GetObjectOutput, rangeRequested bool) (headers map[string]string, partial bool) {
	headers = map[string]string{}

	if result == nil {
		return headers, false
	}

	if rangeRequested && result.ContentRange != nil && *result.ContentRange != "" {
		headers["Content-Range"] = *result.ContentRange
		partial = true
	}

	if result.ContentLength != nil {
		headers["Content-Length"] = strconv.FormatInt(*result.ContentLength, 10)
	}

	return headers, partial
}

// getObjectInput builds the read for key. An empty rangeHeader asks for the
// whole object.
func getObjectInput(bucket, key, rangeHeader string) *s3.GetObjectInput {
	input := &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	}
	if rangeHeader != "" {
		input.Range = aws.String(rangeHeader)
	}

	return input
}

// checkedGet reads an object only if it is still the generation the caller
// authorized. The entity tag is sent as an If-Match condition, so a
// replacement with different bytes is refused by the service itself instead of
// being streamed. A metadata-only replacement keeps the tag, which the
// returned user metadata catches, and a version ID, when the bucket reports
// one, is compared as well.
//
// The read does not name a version: asking for one would require the
// s3:GetObjectVersion permission, and If-Match on the current object plus the
// checks on what S3 returned pin the same generation with the read permission
// the server already has.
func (b S3Backend) checkedGet(ctx context.Context, key string, expected backends.Metadata, rangeHeader string) (*s3.GetObjectOutput, error) {
	input := getObjectInput(b.bucket, key, rangeHeader)
	conditional := expected.ETag != ""
	if conditional {
		input.IfMatch = aws.String(ifMatchValue(expected.ETag))
	}

	result, err := b.fetchObject(ctx, input)
	if err != nil && conditional && isNotImplemented(err) {
		// A store that does not implement conditional reads is not a failure:
		// read it and hold the answer to the metadata, which is the same check
		// the store without validators gets.
		input.IfMatch = nil
		result, err = b.fetchObject(ctx, input)
	}
	if err != nil {
		if isPreconditionFailed(err) || isNoSuchVersion(err) {
			return nil, backends.ErrVersionChanged
		}
		return nil, mapNotFound(err)
	}
	if result == nil || result.Body == nil {
		return nil, errEmptyResponse
	}
	if !matchesExpected(result, expected) {
		result.Body.Close()
		return nil, backends.ErrVersionChanged
	}

	return result, nil
}

// ServeFile streams the stored object. It is the legacy entry point: the
// caller has read the metadata separately, so the object itself is not checked
// against a version here.
func (b S3Backend) ServeFile(key string, w http.ResponseWriter, r *http.Request) error {
	return b.serveObject(key, nil, w, r)
}

// ServeVersion streams the exact generation the caller authorized. The read is
// conditional on that generation, so a replacement stored after the
// authorization was checked cannot be served under it.
func (b S3Backend) ServeVersion(key string, expected backends.Metadata, w http.ResponseWriter, r *http.Request) error {
	return b.serveObject(key, &expected, w, r)
}

func (b S3Backend) serveObject(key string, expected *backends.Metadata, w http.ResponseWriter, r *http.Request) error {
	rangeHeader := r.Header.Get("Range")
	if rangeHeader != "" {
		allowed, err := b.ifRangeAllows(r.Context(), key, w, r)
		if err != nil {
			return err
		}
		if !allowed {
			// The client validated the ranges against another representation, so
			// the whole current object is sent and no 206 is committed.
			rangeHeader = ""
		}
	}

	var result *s3.GetObjectOutput
	var err error
	if expected != nil {
		result, err = b.checkedGet(r.Context(), key, *expected, rangeHeader)
	} else {
		// The request context bounds the streamed body too, so a client that
		// goes away stops the transfer from S3.
		result, err = b.fetchObject(r.Context(), getObjectInput(b.bucket, key, rangeHeader))
		if err != nil {
			err = mapNotFound(err)
		} else if result == nil || result.Body == nil {
			err = errEmptyResponse
		}
	}
	if err != nil {
		return err
	}
	defer result.Body.Close()

	// Everything needed for the response is present before the status is
	// written, so a failure above cannot leave a committed 206 behind.
	headers, partial := partialResponse(result, rangeHeader != "")
	if !partial {
		// A full response must not keep a Content-Range: it would describe a
		// range that is not being sent.
		w.Header().Del("Content-Range")
	}
	for name, value := range headers {
		w.Header().Set(name, value)
	}
	if partial && result.ContentLength == nil {
		// A 206 must carry the length of the range; the caller set the full
		// object size, which would be wrong here. Without any length the
		// response falls back to chunked encoding.
		w.Header().Del("Content-Length")
	}
	w.Header().Set("Accept-Ranges", "bytes")

	status := http.StatusOK
	if partial {
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)

	_, err = helpers.CopyBuffered(w, result.Body)

	return err
}

// ifRangeAllows reports whether the Range header may be applied. RFC 9110
// section 13.1.5 requires a strong comparison against the validator the
// response advertises: the entity tag the application set for the public
// object, or the modification date when that is known. A validator that does
// not match means the client's ranges describe another representation, so the
// whole current object is sent instead.
func (b S3Backend) ifRangeAllows(ctx context.Context, key string, w http.ResponseWriter, r *http.Request) (bool, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true, nil
	}

	validator := strings.TrimSpace(r.Header.Get("If-Range"))
	if validator == "" {
		return true, nil
	}

	// A weak entity tag never satisfies a strong comparison.
	if strings.HasPrefix(validator, "W/") {
		return false, nil
	}
	if strings.HasPrefix(validator, "\"") {
		etag := strings.TrimSpace(w.Header().Get("Etag"))
		return etag != "" && !strings.HasPrefix(etag, "W/") && etag == validator, nil
	}

	modified, known, err := b.lastModified(ctx, key, w)
	if err != nil {
		return false, err
	}
	date, err := http.ParseTime(validator)
	if err != nil || !known {
		// An unparseable date, or one whose modification time is unknown,
		// cannot be compared strongly, so the range is not applied.
		return false, nil
	}

	return date.Unix() == modified.Unix(), nil
}

// lastModified returns the modification time of the stored object: the one the
// response already advertises, or the one HeadObject reports.
func (b S3Backend) lastModified(ctx context.Context, key string, w http.ResponseWriter) (time.Time, bool, error) {
	if header := w.Header().Get("Last-Modified"); header != "" {
		if modified, err := http.ParseTime(header); err == nil {
			return modified, true, nil
		}
	}

	result, err := b.fetchHead(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return time.Time{}, false, mapNotFound(err)
	}
	if result == nil || result.LastModified == nil {
		return time.Time{}, false, nil
	}

	return *result.LastModified, true, nil
}

// GetVersion opens the bytes the caller authorized. The object is read only if
// S3 still holds that generation, and the same generation is returned, so a
// read for a protected file cannot be answered with bytes stored after the
// access key was checked.
func (b S3Backend) GetVersion(ctx context.Context, key string, expected backends.Metadata) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	result, err := b.checkedGet(ctx, key, expected, "")
	if err != nil {
		return nil, err
	}

	return result.Body, nil
}

func mapMetadata(m backends.Metadata) map[string]string {
	return map[string]string{
		"Expiry":    strconv.FormatInt(m.Expiry.Unix(), 10),
		"Deletekey": m.DeleteKey,
		"Size":      strconv.FormatInt(m.Size, 10),
		"Mimetype":  m.Mimetype,
		"Sha256sum": m.Sha256sum,
		"AccessKey": m.AccessKey,
	}
}

// metaValue reads the first non-empty metadata value. The AWS SDK v2 returns
// user-metadata keys in lower case (x-amz-meta-accesskey becomes "accesskey"),
// while objects written before that, and the map this process builds, use the
// mixed-case names. Both have to resolve: a miss on AccessKey would look like
// a file with no password.
func metaValue(input map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := input[key]; value != "" {
			return value
		}
	}
	return ""
}

func unmapMetadata(input map[string]string) (m backends.Metadata, err error) {
	expiry, err := strconv.ParseInt(metaValue(input, "Expiry", "expiry"), 10, 64)
	if err != nil {
		return m, err
	}
	m.Expiry = time.Unix(expiry, 0)

	m.Size, err = strconv.ParseInt(metaValue(input, "Size", "size"), 10, 64)
	if err != nil {
		return
	}

	m.DeleteKey = metaValue(input, "Deletekey", "deletekey", "Delete_key", "delete_key")
	m.Mimetype = metaValue(input, "Mimetype", "mimetype")
	m.Sha256sum = metaValue(input, "Sha256sum", "sha256sum")
	m.AccessKey = metaValue(input, "AccessKey", "accesskey", "Accesskey")

	return
}

// stagedUpload owns the spool file a Stage wrote. Commit sends those bytes to
// the bucket; Close discards what Commit did not send.
type stagedUpload struct {
	backend  S3Backend
	file     *os.File
	name     string
	metadata backends.Metadata

	mu   sync.Mutex
	done bool
}

// Stage copies r to a temporary file before the caller takes any per-key lock,
// so a slow client body is read and hashed before a name is chosen and held.
// The upload is sent to the bucket only by Commit.
//
// protected selects nothing on S3: an object is protected through the access
// key stored in its metadata, which Commit writes. The parameter belongs to
// the staging contract so both backends can be called the same way.
func (b S3Backend) Stage(ctx context.Context, r io.Reader, protected bool) (backends.StagedUpload, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, backends.FileEmptyError
	}

	tmpDst, err := os.CreateTemp("", spoolPrefix)
	if err != nil {
		return nil, err
	}
	// Close before remove, in that order: Windows refuses to remove an open file, and two separate
	// defers run the other way round (the removal first), which left every upload's spool behind.
	tmpName := tmpDst.Name()
	keep := false
	defer func() {
		if !keep {
			tmpDst.Close()
			os.Remove(tmpName)
		}
	}()

	// The size, the checksum and the type are taken during the copy, so the
	// temporary file is read once more only for the upload itself.
	mw := helpers.NewMetadataWriter(tmpDst)
	if _, err = helpers.CopyBuffered(mw, contextReader{ctx: ctx, r: r}); err != nil {
		return nil, err
	}

	m := mw.Metadata()
	if m.Size == 0 {
		return nil, backends.FileEmptyError
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	keep = true
	return &stagedUpload{
		backend:  b,
		file:     tmpDst,
		name:     tmpName,
		metadata: m,
	}, nil
}

// Commit sends the staged bytes to the bucket under key. The upload is bounded
// by ctx, so a client that is gone stops the transfer instead of completing it
// for nobody. The returned metadata records the object identity S3 reported.
func (s *stagedUpload) Commit(ctx context.Context, key string, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done || s.file == nil {
		return backends.Metadata{}, errors.New("s3: staged upload already closed")
	}
	if err := ctx.Err(); err != nil {
		return s.metadata, err
	}

	m := s.metadata
	m.Expiry = expiry
	m.DeleteKey = deleteKey
	m.AccessKey = accessKey
	// XXX: we may not be able to write this to AWS easily
	//m.ArchiveFiles, _ = helpers.ListArchiveFiles(m.Mimetype, m.Size, tmpDst)

	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return m, err
	}

	result, err := s.backend.uploadObject(ctx, &s3.PutObjectInput{
		Bucket:   aws.String(s.backend.bucket),
		Key:      aws.String(key),
		Body:     s.file,
		Metadata: mapMetadata(m),
	})
	if err != nil {
		return m, err
	}

	if result != nil {
		m = withVersion(m, result.VersionID, result.ETag)
	}
	// The upload has consumed the spool. Releasing the handle here keeps a
	// closed but not yet removed temporary file out of the way on Windows;
	// if the close fails, Close still retries it before removing the name.
	if err := s.file.Close(); err == nil {
		s.file = nil
	}
	s.done = true

	return m, nil
}

// Close discards the spool file. It is safe to call after Commit and safe to
// call more than once.
func (s *stagedUpload) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	name := s.name
	f := s.file
	s.name = ""
	s.file = nil
	s.done = true

	if f == nil && name == "" {
		return nil
	}

	var closeErr error
	if f != nil {
		// Close before remove: Windows refuses to remove an open file.
		closeErr = f.Close()
	}
	removeErr := os.Remove(name)
	if errors.Is(removeErr, fs.ErrNotExist) {
		removeErr = nil
	}

	return errors.Join(closeErr, removeErr)
}

// Put is the legacy entry point: the body is staged first and then committed
// exactly like an upload that used Stage.
func (b S3Backend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	staged, err := b.Stage(context.Background(), r, accessKey != "")
	if err != nil {
		return backends.Metadata{}, err
	}
	defer staged.Close()

	return staged.Commit(context.Background(), key, expiry, deleteKey, accessKey)
}

func (b S3Backend) PutMetadata(key string, m backends.Metadata) (err error) {
	_, err = b.svc.CopyObject(context.Background(), &s3.CopyObjectInput{
		Bucket:            aws.String(b.bucket),
		Key:               aws.String(key),
		CopySource:        aws.String("/" + b.bucket + "/" + key),
		Metadata:          mapMetadata(m),
		MetadataDirective: types.MetadataDirectiveReplace,
	})
	if err != nil {
		return
	}

	return
}

func (b S3Backend) Size(key string) (int64, error) {
	input := &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	}
	result, err := b.svc.HeadObject(context.Background(), input)
	if err != nil {
		return 0, err
	}

	return *result.ContentLength, nil
}

func (b S3Backend) List() ([]string, error) {
	var output []string
	input := &s3.ListObjectsV2Input{
		Bucket: aws.String(b.bucket),
	}

	for {
		results, err := b.svc.ListObjectsV2(context.Background(), input)
		if err != nil {
			return nil, err
		}

		for _, object := range results.Contents {
			if object.Key != nil {
				output = append(output, *object.Key)
			}
		}
		if results.IsTruncated == nil || !*results.IsTruncated || results.NextContinuationToken == nil {
			return output, nil
		}
		input.ContinuationToken = results.NextContinuationToken
	}
}

// contextReader stops staging when the request is cancelled instead of writing
// bytes for a client that is gone.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// NewS3Backend builds the backend from the same inputs as before. Region,
// endpoint and path-style addressing are applied only when they are set, and
// credentials come from the default provider chain: environment variables, the
// shared credentials/config file and the instance or container role.
func NewS3Backend(bucket string, region string, endpoint string, forcePathStyle bool) S3Backend {
	ctx := context.Background()

	loadOptions := []func(*config.LoadOptions) error{}
	if region != "" {
		loadOptions = append(loadOptions, config.WithRegion(region))
	}

	awsConfig, err := config.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		// The previous SDK panicked through session.Must on a configuration
		// error, and this function has no error return.
		panic(fmt.Sprintf("s3: unable to load the AWS configuration: %v", err))
	}

	svc := s3.NewFromConfig(awsConfig, func(options *s3.Options) {
		if endpoint != "" {
			options.BaseEndpoint = aws.String(endpoint)
		}
		if forcePathStyle {
			options.UsePathStyle = true
		}
		// The v1 client sent no checksum headers. v2 adds a CRC32 checksum to
		// uploads by default, which S3-compatible stores do not all accept, so
		// keep the wire behaviour the backend had before.
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})

	return S3Backend{bucket: bucket, svc: svc}
}
