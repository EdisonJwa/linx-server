package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/backends"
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
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": errInvalidAccessKey.Error(),
			})

			return
		}

		unauthorizedHandler(w, r)

		return
	}

	_, f, err := storageBackend.Get(fileName)
	if err == backends.NotFoundErr {
		notFoundHandler(w, r)
		return
	} else if err == backends.BadMetadata {
		oopsHandler(w, r, RespAUTO, "Corrupt metadata.")
		return
	} else if err != nil {
		oopsHandler(w, r, RespAUTO, safeClientMessage("Could not read the file", err))
		return
	}
	if f == nil {
		oopsHandler(w, r, RespAUTO, "Could not read file.")
		return
	}
	defer f.Close()

	encoded, err := createTorrent(fileName, f, r)
	if err != nil {
		oopsHandler(w, r, RespHTML, "Could not create torrent.")
		return
	}

	w.Header().Set(`Content-Disposition`, fmt.Sprintf(`attachment; filename="%s.torrent"`, fileName))
	http.ServeContent(w, r, "", time.Now(), bytes.NewReader(encoded))
}
