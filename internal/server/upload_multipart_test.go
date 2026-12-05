package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

func TestPostMultipartBodyIsBounded(t *testing.T) {
	cases := []struct {
		name       string
		accept     string
		wantSubstr string
	}{
		{"html", "", ""},
		{"json", "application/json", "File too large"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupTestConfig(t)
			Config.MaxSize = 1024
			mux := setup()

			// More than maxSize + the 1 MiB form-field margin, so the body is
			// cut by MaxBytesReader during multipart parsing.
			payload := bytes.Repeat([]byte("A"), int(Config.MaxSize)+(1<<20)+1)
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			fw, err := mw.CreateFormFile("file", "too-big.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fw.Write(payload); err != nil {
				t.Fatal(err)
			}
			if err := mw.Close(); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest("POST", "/upload/", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("Referer", Config.SiteURL)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}

			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)

			if w.Code != 400 {
				t.Fatalf("status code = %d, want 400 (body: %s)", w.Code, w.Body.String())
			}
			if tc.wantSubstr == "" {
				// The HTML 400 template does not render the message; make sure
				// the oversized body did not take the generic failure path.
				if strings.Contains(w.Body.String(), "Could not upload file") {
					t.Fatalf("oversized body produced the generic upload error: %s", w.Body.String())
				}
			} else if !strings.Contains(w.Body.String(), tc.wantSubstr) {
				t.Fatalf("response %q does not contain %q", w.Body.String(), tc.wantSubstr)
			}

			files, err := os.ReadDir(Config.FilesDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 0 {
				t.Fatalf("handler stored %d file(s) despite the oversized body", len(files))
			}
			meta, err := os.ReadDir(Config.MetaDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(meta) != 0 {
				t.Fatalf("handler stored %d metadata file(s) despite the oversized body", len(meta))
			}
		})
	}
}

// fakeStorageBackend is an in-memory StorageBackend whose Put can be blocked
// and whose concurrency can be observed.
type fakeStorageBackend struct {
	mu    sync.Mutex
	files map[string]string
	metas map[string]backends.Metadata

	putStarted     chan string
	release        chan struct{}
	inFlight       int32
	maxPutInFlight int32
}

func newFakeStorageBackend() *fakeStorageBackend {
	return &fakeStorageBackend{
		files:      make(map[string]string),
		metas:      make(map[string]backends.Metadata),
		putStarted: make(chan string, 8),
	}
}

func (b *fakeStorageBackend) Delete(key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, key)
	delete(b.metas, key)
	return nil
}

func (b *fakeStorageBackend) Exists(key string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.files[key]
	return ok, nil
}

func (b *fakeStorageBackend) Head(key string) (backends.Metadata, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.metas[key]
	if !ok {
		return backends.Metadata{}, backends.NotFoundErr
	}
	return m, nil
}

func (b *fakeStorageBackend) Get(key string) (backends.Metadata, io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.metas[key]
	if !ok {
		return backends.Metadata{}, nil, backends.NotFoundErr
	}
	return m, io.NopCloser(strings.NewReader(b.files[key])), nil
}

func (b *fakeStorageBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	n := atomic.AddInt32(&b.inFlight, 1)
	defer atomic.AddInt32(&b.inFlight, -1)
	for {
		max := atomic.LoadInt32(&b.maxPutInFlight)
		if n <= max || atomic.CompareAndSwapInt32(&b.maxPutInFlight, max, n) {
			break
		}
	}

	if b.putStarted != nil {
		select {
		case b.putStarted <- key:
		default:
		}
	}
	if b.release != nil {
		<-b.release
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return backends.Metadata{}, err
	}

	m := backends.Metadata{
		DeleteKey: deleteKey,
		AccessKey: accessKey,
		Size:      int64(len(data)),
	}

	b.mu.Lock()
	b.files[key] = string(data)
	b.metas[key] = m
	b.mu.Unlock()

	return m, nil
}

func (b *fakeStorageBackend) PutMetadata(key string, m backends.Metadata) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.metas[key] = m
	return nil
}

func (b *fakeStorageBackend) ServeFile(key string, w http.ResponseWriter, r *http.Request) error {
	return nil
}

func (b *fakeStorageBackend) Size(key string) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.files[key]
	if !ok {
		return 0, backends.NotFoundErr
	}
	return int64(len(data)), nil
}

type uploadResult struct {
	upload Upload
	err    error
}

func installFakeBackend(t *testing.T, backend *fakeStorageBackend) {
	t.Helper()

	oldBackend := storageBackend
	storageBackend = backend
	t.Cleanup(func() {
		storageBackend = oldBackend
	})
}

func TestConcurrentSameNameUploadDoesNotOverwrite(t *testing.T) {
	setupTestConfig(t)

	backend := newFakeStorageBackend()
	backend.release = make(chan struct{})
	installFakeBackend(t, backend)

	results := make(chan uploadResult, 2)

	go func() {
		up, err := processUpload(UploadRequest{
			src:       strings.NewReader("first"),
			filename:  "race.txt",
			deleteKey: "key-one-ok",
		})
		results <- uploadResult{upload: up, err: err}
	}()

	// The first upload is now inside Put while it holds the per-name lock.
	select {
	case key := <-backend.putStarted:
		if key != "race.txt" {
			t.Fatalf("first Put was for %q, want race.txt", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first upload never reached Put")
	}

	// The second upload wants the same name with a different delete key.
	go func() {
		up, err := processUpload(UploadRequest{
			src:       strings.NewReader("second"),
			filename:  "race.txt",
			deleteKey: "key-two-ok",
		})
		results <- uploadResult{upload: up, err: err}
	}()

	// With the per-name lock the second upload cannot reach Put while the
	// first one is still writing that exact name.
	select {
	case key := <-backend.putStarted:
		t.Fatalf("second upload reached Put for %q while the first was still writing", key)
	case <-time.After(200 * time.Millisecond):
	}

	close(backend.release)

	got := []uploadResult{<-results, <-results}

	var kept, renamed *uploadResult
	for i := range got {
		if got[i].err != nil {
			t.Fatalf("upload failed: %v", got[i].err)
		}
		if got[i].upload.Filename == "race.txt" {
			kept = &got[i]
		} else {
			renamed = &got[i]
		}
	}

	if kept == nil {
		t.Fatal("neither upload landed at race.txt")
	}
	if renamed == nil {
		t.Fatal("second upload did not pick a different filename")
	}
	if kept.upload.Metadata.DeleteKey != "key-one-ok" {
		t.Fatalf("race.txt delete key = %q, want key-one-ok", kept.upload.Metadata.DeleteKey)
	}
	if got := atomic.LoadInt32(&backend.maxPutInFlight); got != 1 {
		t.Fatalf("%d Puts ran concurrently, want 1", got)
	}

	backend.mu.Lock()
	content := backend.files["race.txt"]
	meta := backend.metas["race.txt"]
	backend.mu.Unlock()

	if content != "first" {
		t.Fatalf("race.txt content = %q, want %q", content, "first")
	}
	if meta.DeleteKey != "key-one-ok" {
		t.Fatalf("race.txt delete key = %q, want key-one-ok", meta.DeleteKey)
	}
}

func TestSameNameWithDeleteKeyStillOverwrites(t *testing.T) {
	setupTestConfig(t)

	release := make(chan struct{})
	close(release)
	backend := newFakeStorageBackend()
	backend.release = release
	installFakeBackend(t, backend)

	first, err := processUpload(UploadRequest{
		src:       strings.NewReader("first"),
		filename:  "same.txt",
		deleteKey: "shared-key",
	})
	if err != nil {
		t.Fatalf("first upload failed: %v", err)
	}
	second, err := processUpload(UploadRequest{
		src:       strings.NewReader("second"),
		filename:  "same.txt",
		deleteKey: "shared-key",
	})
	if err != nil {
		t.Fatalf("second upload failed: %v", err)
	}

	if first.Filename != "same.txt" || second.Filename != "same.txt" {
		t.Fatalf("filenames = %q, %q, want same.txt", first.Filename, second.Filename)
	}

	backend.mu.Lock()
	content := backend.files["same.txt"]
	backend.mu.Unlock()
	if content != "second" {
		t.Fatalf("same.txt content = %q, want %q", content, "second")
	}
}

// TestPostPasteAsMultipart: a paste sent as multipart/form-data works like one
// sent url-encoded, whether its text is a form field (curl -F content=...) or
// a file part (curl -F content=@notes.txt). It used to be answered with a 500,
// because the handler only looked for a "file" part.
func TestPostPasteAsMultipart(t *testing.T) {
	cases := []struct {
		name     string
		asFile   bool
		content  string
		wantName string
		json     bool
	}{
		{"field", false, "{\"a\":1}", "notes.json", true},
		{"file part", true, "# Title\n\ntext", "notes.md", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupTestConfig(t)
			mux := setup()

			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			var part io.Writer
			var err error
			if tc.asFile {
				part, err = mw.CreateFormFile("content", "notes.txt")
			} else {
				part, err = mw.CreateFormField("content")
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write([]byte(tc.content)); err != nil {
				t.Fatal(err)
			}
			for _, field := range [][2]string{{"filename", "notes"}, {"extension", "auto"}} {
				if err := mw.WriteField(field[0], field[1]); err != nil {
					t.Fatal(err)
				}
			}
			if err := mw.Close(); err != nil {
				t.Fatal(err)
			}

			headers := map[string]string{
				"Content-Type":     mw.FormDataContentType(),
				"X-Requested-With": "curl",
			}
			if tc.json {
				headers["Accept"] = "application/json"
			}
			w := routeRequest(mux, "POST", "/upload/", &body, headers)
			if tc.json {
				// A script asking for JSON gets the metadata, as for a file upload.
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"url":"`+Config.SiteURL+tc.wantName+`"`) {
					t.Fatalf("POST /upload/ = %d %q, want 200 with the url %q", w.Code, w.Body.String(), Config.SiteURL+tc.wantName)
				}
			} else {
				// A form gets a redirect to the paste's page, as it always has.
				if w.Code != http.StatusSeeOther || w.Header().Get("Location") != Config.SitePath+tc.wantName {
					t.Fatalf("POST /upload/ = %d location %q, want 303 to %q", w.Code, w.Header().Get("Location"), Config.SitePath+tc.wantName)
				}
			}
			metadata, reader, err := storageBackend.Get(tc.wantName)
			if err != nil {
				t.Fatalf("the paste was not stored as %s: %v", tc.wantName, err)
			}
			reader.Close()
			if metadata.Size != int64(len(tc.content)) {
				t.Fatalf("stored size = %d, want %d", metadata.Size, len(tc.content))
			}
		})
	}

	t.Run("neither file nor content", func(t *testing.T) {
		setupTestConfig(t)
		mux := setup()

		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		if err := mw.WriteField("filename", "nothing"); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}

		w := routeRequest(mux, "POST", "/upload/", &body, map[string]string{
			"Content-Type":     mw.FormDataContentType(),
			"X-Requested-With": "curl",
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("POST /upload/ without a file or content = %d, want 400 (body: %q)", w.Code, w.Body.String())
		}
	})

	t.Run("content over the limit", func(t *testing.T) {
		setupTestConfig(t)
		Config.MaxSize = 16
		mux := setup()

		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("content", "big.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(bytes.Repeat([]byte("A"), 4096)); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}

		w := routeRequest(mux, "POST", "/upload/", &body, map[string]string{
			"Content-Type":     mw.FormDataContentType(),
			"X-Requested-With": "curl",
			"Accept":           "application/json",
		})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "File too large") {
			t.Fatalf("POST /upload/ with an oversized content part = %d %q, want 400 File too large", w.Code, w.Body.String())
		}
	})
}
