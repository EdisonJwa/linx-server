package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/internal/middleware"
	"github.com/andreimarcu/linx-server/internal/pastetype"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
	"github.com/gabriel-vasile/mimetype"
)

var FileTooLargeError = errors.New("File too large.")
var fileBlacklist = map[string]bool{
	"favicon.ico":     true,
	"index.htm":       true,
	"index.html":      true,
	"index.php":       true,
	"robots.txt":      true,
	"crossdomain.xml": true,
}

// Describes metadata directly from the user request
type UploadRequest struct {
	src            io.Reader
	size           int64
	filename       string
	expiry         time.Duration // Seconds until expiry, 0 = never
	deleteKey      string        // Empty string if not defined
	randomBarename bool
	accessKey      string // Empty string if not defined
}

// Metadata associated with a file as it would actually be stored
type Upload struct {
	Filename string // Final filename on disk
	Metadata backends.Metadata
}

func uploadPostHandler(w http.ResponseWriter, r *http.Request) {
	if !middleware.StrictReferrerCheck(r, getSiteURL(r), []string{"Linx-Delete-Key", "Linx-Expiry", "Linx-Randomize", "X-Requested-With"}) {
		badRequestHandler(w, r, RespAUTO, middleware.CrossSiteRefusedMessage)
		return
	}

	// A client that opens the body and stops sending must not hold the
	// handler, its buffers and a storage write forever. The deadline slides
	// on every read, so a slow but steady upload is not cut.
	boundUploadBody(w, r)

	// Bound the request body before any form parsing: without this the
	// multipart parser drains and spools an arbitrarily large body before
	// processUpload can compare its size with Config.MaxSize. The margin
	// leaves room for the non-file form fields.
	r.Body = http.MaxBytesReader(w, r.Body, Config.MaxSize+1<<20)
	// FastCGI does not remove the multipart spool the way http.Server does
	// in finishRequest. Anything over the memory limit would otherwise stay
	// in the temp directory for the life of the process.
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()

	upReq := UploadRequest{}
	uploadHeaderProcess(r, &upReq)

	contentType := r.Header.Get("Content-Type")

	// A multipart body carries an upload in its "file" part. One without that
	// part is a paste sent as multipart (curl -F content=...): its text is the
	// "content" part, a field or a file part, read below like any other paste.
	var file multipart.File
	var fileHeader *multipart.FileHeader
	if strings.HasPrefix(contentType, "multipart/form-data") {
		f, header, err := r.FormFile("file")
		switch {
		case err == nil:
			file, fileHeader = f, header
		case errors.Is(err, http.ErrMissingFile):
			// Not a file upload; the paste fields are read below.
		default:
			if isRequestTimeout(err) {
				requestTimeoutHandler(w, r, RespAUTO)
				return
			}
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				if strings.EqualFold("application/json", r.Header.Get("Accept")) {
					badRequestHandler(w, r, RespJSON, FileTooLargeError.Error())
				} else {
					badRequestHandler(w, r, RespHTML, FileTooLargeError.Error())
				}
				return
			}
			oopsHandler(w, r, RespHTML, "Could not upload file.")
			return
		}
	}

	if file != nil {
		defer file.Close()

		upReq.src = file
		upReq.size = fileHeader.Size
		upReq.filename = fileHeader.Filename
	} else {
		content := r.PostFormValue("content")
		if content == "" {
			var err error
			if content, err = multipartPasteContent(r); err != nil {
				if errors.Is(err, FileTooLargeError) {
					badRequestHandler(w, r, RespAUTO, err.Error())
				} else {
					oopsHandler(w, r, RespHTML, "Could not upload file.")
				}
				return
			}
		}
		if content == "" {
			badRequestHandler(w, r, RespAUTO, "Empty file")
			return
		}
		extension := r.PostFormValue("extension")
		switch extension {
		case "":
			extension = "txt"
		case "auto":
			// The type is read from the text itself, for a script that does not
			// know it (the web client names the type and sends it).
			extension = pastetype.Extension(content)
		}

		upReq.src = strings.NewReader(content)
		upReq.size = int64(len(content))
		upReq.filename = r.PostFormValue("filename") + "." + extension
	}

	// A form field wins when it is present. An empty field must not wipe a
	// Linx-Expiry or Linx-Access-Key header: parseExpiry("") is "never" when
	// -maxexpiry is unset, so a client that uses the same headers as PUT
	// would otherwise store a file with no password and no expiry.
	if expires := r.PostFormValue("expires"); expires != "" {
		upReq.expiry = parseExpiry(expires)
	}
	if accessKey := r.PostFormValue(accessKeyParamName); accessKey != "" {
		upReq.accessKey = accessKey
	}

	if r.PostFormValue("randomize") == "true" {
		upReq.randomBarename = true
	}

	upload, err := processUpload(upReq)

	if strings.EqualFold("application/json", r.Header.Get("Accept")) {
		if err == FileTooLargeError || err == backends.FileEmptyError {
			badRequestHandler(w, r, RespJSON, err.Error())
			return
		} else if err != nil {
			oopsHandler(w, r, RespJSON, safeClientMessage("Could not upload file", err))
			return
		}

		writeUploadJSON(w, r, upload)
	} else {
		if err == FileTooLargeError || err == backends.FileEmptyError {
			badRequestHandler(w, r, RespHTML, err.Error())
			return
		} else if err != nil {
			oopsHandler(w, r, RespHTML, safeClientMessage("Could not upload file", err))
			return
		}

		http.Redirect(w, r, Config.SitePath+upload.Filename, 303)
	}
}

func uploadPutHandler(w http.ResponseWriter, r *http.Request) {
	upReq := UploadRequest{}
	uploadHeaderProcess(r, &upReq)

	defer r.Body.Close()
	boundUploadBody(w, r)
	upReq.filename = r.PathValue("name")
	if r.ContentLength >= 0 {
		upReq.size = r.ContentLength
	}
	upReq.src = http.MaxBytesReader(w, r.Body, Config.MaxSize)

	upload, err := processUpload(upReq)

	if strings.EqualFold("application/json", r.Header.Get("Accept")) {
		if err == FileTooLargeError || err == backends.FileEmptyError {
			badRequestHandler(w, r, RespJSON, err.Error())
			return
		} else if isRequestTimeout(err) {
			requestTimeoutHandler(w, r, RespJSON)
			return
		} else if err != nil {
			oopsHandler(w, r, RespJSON, safeClientMessage("Could not upload file", err))
			return
		}

		writeUploadJSON(w, r, upload)
	} else {
		if err == FileTooLargeError || err == backends.FileEmptyError {
			badRequestHandler(w, r, RespPLAIN, err.Error())
			return
		} else if isRequestTimeout(err) {
			requestTimeoutHandler(w, r, RespPLAIN)
			return
		} else if err != nil {
			oopsHandler(w, r, RespPLAIN, safeClientMessage("Could not upload file", err))
			return
		}

		fmt.Fprintf(w, "%s\n", getSiteURL(r)+upload.Filename)
	}
}

// multipartPasteContent returns the text of a paste that a multipart body
// carries as a file part named "content" (curl -F content=@notes.txt does
// that), or "" when there is none. A part over the upload limit is reported
// as FileTooLargeError rather than cut short.
func multipartPasteContent(r *http.Request) (string, error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File["content"]) == 0 {
		return "", nil
	}

	part, err := r.MultipartForm.File["content"][0].Open()
	if err != nil {
		return "", err
	}
	defer part.Close()

	data, err := io.ReadAll(io.LimitReader(part, Config.MaxSize+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > Config.MaxSize {
		return "", FileTooLargeError
	}

	return string(data), nil
}

func uploadHeaderProcess(r *http.Request, upReq *UploadRequest) {
	if r.Header.Get("Linx-Randomize") == "yes" {
		upReq.randomBarename = true
	}

	upReq.deleteKey = r.Header.Get("Linx-Delete-Key")
	upReq.accessKey = r.Header.Get(accessKeyHeaderName)

	// Get seconds until expiry. Non-integer responses never expire.
	expStr := r.Header.Get("Linx-Expiry")
	upReq.expiry = parseExpiry(expStr)
}

func processUpload(upReq UploadRequest) (upload Upload, err error) {
	if upReq.size > Config.MaxSize {
		return upload, FileTooLargeError
	}

	// Determine the appropriate filename
	barename, extension := barePlusExt(upReq.filename)
	randomize := false

	// Randomize the "barename" (filename without extension) if needed
	if upReq.randomBarename || len(barename) == 0 {
		barename = generateBarename()
		randomize = true
	}

	var header []byte
	if len(extension) == 0 {
		// Pull the first 512 bytes off for use in MIME detection
		header = make([]byte, 512)
		n, _ := upReq.src.Read(header)
		if n == 0 {
			return upload, backends.FileEmptyError
		}
		header = header[:n]

		// Determine the type of file from header
		kind := mimetype.Detect(header)
		if len(kind.Extension()) < 2 {
			extension = "file"
		} else {
			extension = kind.Extension()[1:] // remove leading "."
		}
	}

	upload.Filename = strings.Join([]string{barename, extension}, ".")
	upload.Filename = strings.Replace(upload.Filename, " ", "", -1)

	// Serialize the existence check, the delete-key authorization and the
	// storage write for this filename, so two concurrent uploads of the same
	// new name cannot both pass the check and then overwrite each other.
	unlock := uploadNameLocks.lock(upload.Filename)
	defer func() { unlock() }()

	// An error here is not "the file is free": it is unknown, and unknown
	// never ends in an overwrite.
	fileexists, err := storageBackend.Exists(upload.Filename)
	if err != nil {
		return upload, fmt.Errorf("could not tell whether %s exists: %w", upload.Filename, err)
	}

	// Check if the delete key matches, in which case overwrite
	if fileexists {
		metad, merr := storageBackend.Head(upload.Filename)
		if merr == nil {
			if keysMatch(upReq.deleteKey, metad.DeleteKey) {
				fileexists = false
			} else if Config.ForceRandomFilename == true {
				// the file exists
				// the delete key doesn't match
				// force random filenames is enabled
				randomize = true
			}
		}
	} else if Config.ForceRandomFilename == true {
		// the file doesn't exist
		// force random filenames is enabled
		randomize = true

		// set fileexists to true to generate a new barename
		fileexists = true
	}

	for fileexists {
		if randomize {
			barename = generateBarename()
		} else {
			counter, cerr := strconv.Atoi(string(barename[len(barename)-1]))
			if cerr != nil {
				barename = barename + "1"
			} else {
				barename = barename[:len(barename)-1] + strconv.Itoa(counter+1)
			}
		}
		newFilename := strings.Join([]string{barename, extension}, ".")

		// Release the previous name before taking the next one: two uploads
		// that rename into each other's names must not deadlock. The
		// existence check below is repeated under the new lock.
		unlock()
		unlock = uploadNameLocks.lock(newFilename)
		upload.Filename = newFilename

		fileexists, err = storageBackend.Exists(upload.Filename)
		if err != nil {
			return upload, fmt.Errorf("could not tell whether %s exists: %w", upload.Filename, err)
		}
	}

	if fileBlacklist[strings.ToLower(upload.Filename)] {
		return upload, errors.New("Prohibited filename")
	}
	if err := validateUserKeys(upReq.deleteKey, upReq.accessKey); err != nil {
		return upload, err
	}

	// Get the rest of the metadata needed for storage
	var fileExpiry time.Time
	if upReq.expiry == 0 {
		fileExpiry = expiry.NeverExpire
	} else {
		fileExpiry = time.Now().Add(upReq.expiry)
	}

	if upReq.deleteKey == "" {
		upReq.deleteKey = generateDeleteKey()
	}

	upload.Metadata, err = storageBackend.Put(upload.Filename, io.MultiReader(bytes.NewReader(header), upReq.src), fileExpiry, upReq.deleteKey, upReq.accessKey)
	if err != nil {
		return upload, err
	}

	return
}

// writeUploadJSON sends the upload result. The body contains the delete key and
// the access key, so a shared cache must not store it.
func writeUploadJSON(w http.ResponseWriter, r *http.Request, upload Upload) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(generateJSONresponse(upload, r))
}

func generateJSONresponse(upload Upload, r *http.Request) []byte {
	js, _ := json.Marshal(map[string]string{
		"url":        getSiteURL(r) + upload.Filename,
		"direct_url": getSiteURL(r) + Config.SelifPath + upload.Filename,
		"filename":   upload.Filename,
		"delete_key": upload.Metadata.DeleteKey,
		"access_key": upload.Metadata.AccessKey,
		"expiry":     strconv.FormatInt(upload.Metadata.Expiry.Unix(), 10),
		"size":       strconv.FormatInt(upload.Metadata.Size, 10),
		"mimetype":   upload.Metadata.Mimetype,
		"sha256sum":  upload.Metadata.Sha256sum,
	})
	return js
}

var bareRe = regexp.MustCompile(`[^A-Za-z0-9\-]`)
var extRe = regexp.MustCompile(`[^A-Za-z0-9\-\.]`)
var compressedExts = map[string]bool{
	".bz2": true,
	".gz":  true,
	".xz":  true,
}
var archiveExts = map[string]bool{
	".tar": true,
}

func barePlusExt(filename string) (barename, extension string) {
	filename = strings.TrimSpace(filename)
	filename = strings.ToLower(filename)

	extension = path.Ext(filename)
	barename = filename[:len(filename)-len(extension)]
	if compressedExts[extension] {
		ext2 := path.Ext(barename)
		if archiveExts[ext2] {
			barename = barename[:len(barename)-len(ext2)]
			extension = ext2 + extension
		}
	}

	extension = extRe.ReplaceAllString(extension, "")
	barename = bareRe.ReplaceAllString(barename, "")

	extension = strings.Trim(extension, "-.")
	barename = strings.Trim(barename, "-")

	return
}

// maxExpirySeconds is the largest second count that survives conversion to a
// time.Duration. time.Duration is an int64 of nanoseconds, so a larger count
// wraps when multiplied by time.Second and the file expires in the past.
const maxExpirySeconds = uint64(int64(^uint64(0)>>1) / int64(time.Second))

func expirySeconds(seconds uint64) time.Duration {
	if seconds > maxExpirySeconds {
		seconds = maxExpirySeconds
	}
	return time.Duration(seconds) * time.Second
}

func parseExpiry(expStr string) time.Duration {
	if expStr == "" {
		return expirySeconds(Config.MaxExpiry)
	}
	fileExpiry, err := strconv.ParseUint(expStr, 10, 64)
	if err != nil {
		return expirySeconds(Config.MaxExpiry)
	}
	if Config.MaxExpiry > 0 && (fileExpiry > Config.MaxExpiry || fileExpiry == 0) {
		fileExpiry = Config.MaxExpiry
	}
	return expirySeconds(fileExpiry)
}
