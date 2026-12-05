package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/helpers"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// Error codes an S3 service uses for an object that is not there. GetObject
// answers NoSuchKey, HeadObject answers NotFound from the 404 status.
const (
	errCodeNoSuchKey = "NoSuchKey"
	errCodeNotFound  = "NotFound"
)

type S3Backend struct {
	bucket string
	svc    *s3.Client

	// getObject overrides svc.GetObject when set. It exists so the response
	// handling in ServeFile can be tested without an S3 endpoint.
	getObject func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error)
}

// fetchObject reads an object through the configured getter. The unexported
// indirection keeps the production path identical while allowing tests to
// substitute the GetObject call.
func (b S3Backend) fetchObject(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
	if b.getObject != nil {
		return b.getObject(ctx, input)
	}

	return b.svc.GetObject(ctx, input)
}

// isNotFound reports whether err is the service's answer for a missing object.
func isNotFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == errCodeNoSuchKey || apiErr.ErrorCode() == errCodeNotFound
	}

	return false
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
	result, err := b.svc.HeadObject(context.Background(), &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return metadata, mapNotFound(err)
	}

	metadata, err = unmapMetadata(result.Metadata)

	return metadata, err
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

	return metadata, result.Body, nil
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

func (b S3Backend) ServeFile(key string, w http.ResponseWriter, r *http.Request) (err error) {
	var result *s3.GetObjectOutput

	input := &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	}
	rangeHeader := r.Header.Get("Range")
	if rangeHeader != "" {
		input.Range = aws.String(rangeHeader)
	}

	// The request context bounds the streamed body as well, so a client that
	// goes away stops the transfer from S3.
	result, err = b.fetchObject(r.Context(), input)
	if err != nil {
		return mapNotFound(err)
	}

	if result == nil || result.Body == nil {
		return errors.New("empty GetObject response")
	}
	defer result.Body.Close()

	// Everything needed for the response is present before the status is
	// written, so a failure above cannot leave a committed 206 behind.
	headers, partial := partialResponse(result, rangeHeader != "")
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

	return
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

func (b S3Backend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (m backends.Metadata, err error) {
	tmpDst, err := os.CreateTemp("", "linx-server-upload")
	if err != nil {
		return m, err
	}
	// Close before remove, in that order: Windows refuses to remove an open file, and two separate
	// defers run the other way round (the removal first), which left every upload's spool behind.
	tmpName := tmpDst.Name()
	defer func() {
		tmpDst.Close()
		os.Remove(tmpName)
	}()

	// The size, the checksum and the type are taken during the copy, so the
	// temporary file is read once more only for the upload itself.
	mw := helpers.NewMetadataWriter(tmpDst)
	if _, err = helpers.CopyBuffered(mw, r); err != nil {
		return m, err
	}

	m = mw.Metadata()
	if m.Size == 0 {
		return m, backends.FileEmptyError
	}
	m.Expiry = expiry
	m.DeleteKey = deleteKey
	m.AccessKey = accessKey
	// XXX: we may not be able to write this to AWS easily
	//m.ArchiveFiles, _ = helpers.ListArchiveFiles(m.Mimetype, m.Size, tmpDst)

	_, err = tmpDst.Seek(0, io.SeekStart)
	if err != nil {
		return m, err
	}

	uploader := manager.NewUploader(b.svc)
	input := &s3.PutObjectInput{
		Bucket:   aws.String(b.bucket),
		Key:      aws.String(key),
		Body:     tmpDst,
		Metadata: mapMetadata(m),
	}
	_, err = uploader.Upload(context.Background(), input)
	if err != nil {
		return
	}

	return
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
