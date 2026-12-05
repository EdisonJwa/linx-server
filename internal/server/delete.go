package server

import (
	"fmt"
	"net/http"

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
		unauthorizedHandler(w, r) // 401 - no metadata available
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

	unauthorizedHandler(w, r) // 401: a wrong key, or none at all
}
