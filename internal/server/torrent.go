package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/internal/middleware"
	"github.com/andreimarcu/linx-server/torrent"
	"github.com/zeebo/bencode"
)

func createTorrent(fileName string, f io.Reader, r *http.Request) ([]byte, error) {
	url := getSiteURL(r) + Config.SelifPath + fileName
	chunk := make([]byte, torrent.TORRENT_PIECE_LENGTH)

	t := torrent.Torrent{
		Encoding: "UTF-8",
		Info: torrent.TorrentInfo{
			PieceLength: torrent.TORRENT_PIECE_LENGTH,
			Name:        fileName,
		},
		UrlList: []string{url},
	}

	for {
		n, err := io.ReadFull(f, chunk)
		if err == io.EOF {
			break
		} else if err != nil && err != io.ErrUnexpectedEOF {
			return []byte{}, err
		}

		t.Info.Length += int64(n)
		t.Info.Pieces += string(torrent.HashPiece(chunk[:n]))
	}

	data, err := bencode.EncodeBytes(&t)
	if err != nil {
		return []byte{}, err
	}

	return data, nil
}

var (
	// errTorrentSourceMissing reports a backend that answered without a reader.
	errTorrentSourceMissing = errors.New("torrent source is missing")
	// errTorrentGenerate marks a failure while reading and hashing the content,
	// which the handler reports as a torrent failure rather than a read failure.
	errTorrentGenerate = errors.New("could not create torrent")
)

// torrentCacheLimit caps the number of cached torrents. An entry is one SHA-1
// per 256 KiB of content, so the entries stay small; the limit only stops a
// server that serves torrents for very many files from growing without end.
const torrentCacheLimit = 1024

// torrentCacheKey names one cached torrent. The site URL is part of it because
// the encoded torrent advertises that URL, and two Host names must not serve
// each other's links.
type torrentCacheKey struct {
	fileName  string
	sha256sum string
	siteURL   string
}

type torrentCacheSet struct {
	mu      sync.Mutex
	entries map[torrentCacheKey][]byte
}

var torrentCache = torrentCacheSet{entries: make(map[torrentCacheKey][]byte)}

func (c *torrentCacheSet) get(key torrentCacheKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.entries[key]
	return data, ok
}

func (c *torrentCacheSet) put(key torrentCacheKey, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= torrentCacheLimit {
		c.entries = make(map[torrentCacheKey][]byte)
	}
	c.entries[key] = data
}

// torrentNameLocks serializes generating the torrent for one file name. The
// upload path keeps its own lock set, so a long read here never blocks an
// upload of the same name.
var torrentNameLocks uploadNameLockSet

// cachedTorrent returns the encoded torrent for key. A torrent is a pure
// function of the file name, its content hash and the site URL, so an entry
// stays valid while all three are the same. One request generates an uncached
// torrent; concurrent requests for the same name wait and then read the cache
// instead of each reading the whole stored object.
func cachedTorrent(key torrentCacheKey, generate func() ([]byte, error)) ([]byte, error) {
	if data, ok := torrentCache.get(key); ok {
		return data, nil
	}

	unlock := torrentNameLocks.lock(key.fileName)
	defer unlock()

	if data, ok := torrentCache.get(key); ok {
		return data, nil
	}

	data, err := generate()
	if err != nil {
		return nil, err
	}
	torrentCache.put(key, data)
	return data, nil
}

func fileTorrentHandler(w http.ResponseWriter, r *http.Request) {
	fileName := r.PathValue("name")

	// Read only the metadata first: the torrent carries content-derived piece
	// hashes and the exact size, so the same per-file access-key check the
	// display and direct routes apply must run before the stored object is
	// opened.
	metadata, err := checkFile(fileName)
	if err == backends.NotFoundErr {
		notFoundHandler(w, r)
		return
	} else if err != nil {
		oopsHandler(w, r, RespAUTO, "Corrupt metadata.")
		return
	}

	if src, err := checkAccessKey(r, &metadata); err != nil {
		// remove invalid cookie
		if src == accessKeySourceCookie {
			setAccessKeyCookies(w, r, fileName, "", time.Unix(0, 0))
		}

		if strings.EqualFold("application/json", r.Header.Get("Accept")) {
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": errInvalidAccessKey.Error(),
			})

			return
		}

		unauthorizedHandler(w, r)

		return
	}

	// A torrent handed to another site names the file and its exact size;
	// refuse it the same way the direct route refuses a hotlink.
	if !Config.AllowHotlink {
		referer := r.Header.Get("Referer")
		u, _ := url.Parse(referer)
		p, _ := url.Parse(getSiteURL(r))
		if referer != "" && !middleware.SameOrigin(u, p) {
			http.Redirect(w, r, Config.SitePath+fileName, 303)
			return
		}
	}

	generate := func() ([]byte, error) {
		f, err := getFileVersion(r.Context(), fileName, metadata)
		if f != nil {
			defer f.Close()
		}
		if err != nil {
			return nil, err
		}
		if f == nil {
			return nil, errTorrentSourceMissing
		}

		data, err := createTorrent(fileName, f, r)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errTorrentGenerate, err)
		}
		return data, nil
	}

	// The cache key carries the content hash, and an overwrite keeps the file
	// name. A record without a hash has nothing that proves a cached encoding
	// still matches the bytes under the name, so it is generated every time.
	var encoded []byte
	if metadata.Sha256sum == "" {
		encoded, err = generate()
	} else {
		key := torrentCacheKey{fileName: fileName, sha256sum: metadata.Sha256sum, siteURL: getSiteURL(r)}
		encoded, err = cachedTorrent(key, generate)
	}
	switch {
	case errors.Is(err, backends.NotFoundErr), errors.Is(err, backends.ErrVersionChanged):
		notFoundHandler(w, r)
		return
	case errors.Is(err, backends.BadMetadata):
		oopsHandler(w, r, RespAUTO, "Corrupt metadata.")
		return
	case errors.Is(err, errTorrentSourceMissing):
		oopsHandler(w, r, RespAUTO, "Could not read file.")
		return
	case errors.Is(err, errTorrentGenerate):
		oopsHandler(w, r, RespHTML, "Could not create torrent.")
		return
	case err != nil:
		oopsHandler(w, r, RespAUTO, safeClientMessage("Could not read the file", err))
		return
	}

	w.Header().Set("Content-Security-Policy", Config.FileContentSecurityPolicy)
	w.Header().Set("Referrer-Policy", Config.FileReferrerPolicy)
	w.Header().Set("Content-Type", "application/x-bittorrent")
	// The torrent describes a file that may be password protected: a shared
	// cache must not keep it.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(`Content-Disposition`, fmt.Sprintf(`attachment; filename="%s.torrent"`, fileName))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(encoded))
}
