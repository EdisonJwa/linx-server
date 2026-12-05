package server

import (
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
	"github.com/andreimarcu/linx-server/internal/markdown"
	"github.com/andreimarcu/linx-server/internal/web"
	"github.com/dustin/go-humanize"
)

const maxDisplayFileSizeBytes = 1024 * 512

// errTooLargeToDisplay reports a stored object that is not read for an inline
// preview because it is over the limit. The caller then shows the download
// page for it, which is an expected outcome and not a failure.
var errTooLargeToDisplay = errors.New("file is too large to display")

// readDisplayContents loads the stored object for an inline preview. The
// reader is closed on every path. An error other than errTooLargeToDisplay
// means the storage failed, and the page answers 500 rather than a download
// page that hides the failure.
func readDisplayContents(r *http.Request, fileName string, metadata backends.Metadata) (contents []byte, err error) {
	reader, err := getFileVersion(r.Context(), fileName, metadata)
	if reader != nil {
		defer reader.Close()
	}
	if err != nil {
		return nil, err
	}

	if reader == nil {
		return nil, errors.New("storage returned no reader")
	}

	if metadata.Size >= maxDisplayFileSizeBytes {
		return nil, errTooLargeToDisplay
	}

	contents, err = io.ReadAll(io.LimitReader(reader, maxDisplayFileSizeBytes))
	if err == nil && len(contents) >= maxDisplayFileSizeBytes {
		return nil, errTooLargeToDisplay
	}
	return contents, err
}

// inlineContents returns the text a file page may show inline, or nil when
// the file is over the limit. ok is false when the page must stop here: the
// response is then already written.
func inlineContents(w http.ResponseWriter, r *http.Request, fileName string, metadata backends.Metadata) (contents []byte, ok bool) {
	contents, err := readDisplayContents(r, fileName, metadata)
	if errors.Is(err, backends.ErrVersionChanged) || errors.Is(err, backends.NotFoundErr) {
		notFoundHandler(w, r)
		return nil, false
	}
	if err != nil && !errors.Is(err, errTooLargeToDisplay) {
		// The storage's own words go to the log, not to the page: they can name
		// a path or a provider.
		log.Printf("could not read %s for display: %v", fileName, err)
		oopsHandler(w, r, RespHTML, "Could not read the file.")
		return nil, false
	}
	return contents, true
}

func fileDisplayHandler(w http.ResponseWriter, r *http.Request, fileName string, metadata backends.Metadata) {
	var expiryHuman string
	if metadata.Expiry != expiry.NeverExpire {
		expiryHuman = humanize.RelTime(time.Now(), metadata.Expiry, "", "")
	}
	sizeHuman := humanize.Bytes(uint64(metadata.Size))

	extension := strings.TrimPrefix(filepath.Ext(fileName), ".")

	if strings.EqualFold("application/json", r.Header.Get("Accept")) {
		js, _ := json.Marshal(map[string]string{
			"filename":   fileName,
			"direct_url": getSiteURL(r) + Config.SelifPath + fileName,
			"expiry":     strconv.FormatInt(metadata.Expiry.Unix(), 10),
			"size":       strconv.FormatInt(metadata.Size, 10),
			"mimetype":   metadata.Mimetype,
			"sha256sum":  metadata.Sha256sum,
		})
		w.Write(js)
		return
	}

	info := &web.FileInfo{
		Name:        fileName,
		Size:        metadata.Size,
		SizeHuman:   sizeHuman,
		MimeType:    metadata.Mimetype,
		ExpiryHuman: expiryHuman,
		Sha256:      metadata.Sha256sum,
		Kind:        "file",
		DirectURL:   Config.SitePath + Config.SelifPath + fileName,
		TorrentURL:  Config.SitePath + fileName + "/torrent",
		Extension:   extension,
	}
	if metadata.AccessKey != "" {
		// the page tells its reader that the file is protected, so a copy of it
		// starts out protected too
		info.Protected = true
	}
	if metadata.Expiry != expiry.NeverExpire {
		info.ExpiryUnix = metadata.Expiry.Unix()
	}
	if len(metadata.ArchiveFiles) > 0 {
		info.ArchiveFiles = metadata.ArchiveFiles
	}

	// The order of these branches is the old templates': a file whose type the
	// browser can show is shown, whatever its extension; then a story, a
	// markdown document, and finally any text or highlighted source file.
	if strings.HasPrefix(metadata.Mimetype, "image/") {
		info.Kind = "image"

	} else if strings.HasPrefix(metadata.Mimetype, "video/") {
		info.Kind = "video"

	} else if strings.HasPrefix(metadata.Mimetype, "audio/") {
		info.Kind = "audio"

	} else if metadata.Mimetype == "application/pdf" {
		info.Kind = "pdf"

	} else if extension == "story" {
		contents, ok := inlineContents(w, r, fileName, metadata)
		if !ok {
			return
		}

		if contents != nil {
			info.Kind = "story"
			info.Content = string(contents)
			info.Lines = strings.Split(info.Content, "\n")
			info.Extension = "story"
		}

	} else if extension == "md" {
		contents, ok := inlineContents(w, r, fileName, metadata)
		if !ok {
			return
		}

		if contents != nil {
			// markdown.Render sanitizes with bluemonday; only then may the
			// result reach the template as HTML.
			rendered := markdown.Render(contents)
			info.Kind = "markdown"
			info.Content = string(rendered)
			info.ContentHTML = template.HTML(rendered)
		}

	} else if strings.HasPrefix(metadata.Mimetype, "text/") || supportedBinExtension(extension) {
		contents, ok := inlineContents(w, r, fileName, metadata)
		if !ok {
			return
		}

		if contents != nil {
			info.Kind = "text"
			info.Content = string(contents)
			info.Language = extensionToHlLang(extension)
		}
	}

	page := &web.FilePage{Kind: "file", File: info}
	view := &shellView{Title: pageTitle(r, fileName)}
	if err := renderPage(w, r, http.StatusOK, page, view); err != nil {
		oopsHandler(w, r, RespHTML, "")
	}
}
