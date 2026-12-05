package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

// uploadReadIdleTimeout is how long an upload request may go without sending a
// byte. The deadline slides forward before every read, so a slow but steady
// upload is never cut, while a client that opens an upload and then stalls is
// disconnected instead of holding the handler, its buffers and a storage
// write for as long as it likes.
const uploadReadIdleTimeout = time.Minute

// deadlineBody slides the connection's read deadline forward before each read.
type deadlineBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	_ = b.rc.SetReadDeadline(time.Now().Add(uploadReadIdleTimeout))
	return b.ReadCloser.Read(p)
}

// boundUploadBody arms the sliding read deadline on an upload body. Call it
// before wrapping the body in a MaxBytesReader: the wrapper then sits
// underneath the limiter, so every read through the limiter still slides the
// deadline. FastCGI and the test recorders cannot carry a deadline, and there
// the body is left as it was.
func boundUploadBody(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(uploadReadIdleTimeout)); err != nil {
		return
	}
	r.Body = &deadlineBody{ReadCloser: r.Body, rc: rc}
}

// isRequestTimeout reports whether err is the connection's read deadline
// expiring mid-body, as opposed to a failure of the storage backend.
func isRequestTimeout(err error) bool {
	return errors.Is(err, os.ErrDeadlineExceeded)
}
