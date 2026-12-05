package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/andreimarcu/linx-server/backends"
)

func deleteHandler(w http.ResponseWriter, r *http.Request) {
	requestKey := r.Header.Get("Linx-Delete-Key")

	filename := r.PathValue("name")

	// Same lock as an upload of this name, so a delete authorized against the
	// old record cannot remove the file a replacement just stored.
	unlock := uploadNameLocks.lock(filename)
	defer unlock()

	// Ensure that file exists and delete key is correct
	metadata, err := storageBackend.Head(filename)
	if err == backends.NotFoundErr {
		notFoundHandler(w, r) // 404 - file doesn't exist
		return
	} else if err != nil {
		deleteUnauthorized(w, r) // 401 - no metadata available
		return
	}

	if keysMatch(requestKey, metadata.DeleteKey) {
		err := storageBackend.Delete(filename)
		if err != nil {
			oopsHandler(w, r, RespPLAIN, "Could not delete")
			return
		}

		fmt.Fprintf(w, "DELETED")
		return
	}

	deleteUnauthorized(w, r) // 401: a wrong key, or none at all
}

// deleteUnauthorized refuses a delete whose key is missing or wrong. The
// status and the HTML page are unchanged for existing clients; a client that
// asked for JSON gets a machine-readable code so it can tell a bad delete key
// from the API-key gate (which answers code "api_key_required").
func deleteUnauthorized(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold("application/json", r.Header.Get("Accept")) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "The delete key is missing or incorrect.",
			"code":  "invalid_delete_key",
		})
		return
	}

	unauthorizedHandler(w, r)
}
