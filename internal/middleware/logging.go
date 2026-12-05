package middleware

import (
	"log"
	"net/http"
	"time"
)

// RequestLogger logs one line per request with the method, the URL path (never
// the query string, which can carry access keys and other credentials), the
// remote address, the response status and the duration.
func RequestLogger(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lw := &responseRecorder{ResponseWriter: w}
		start := time.Now()

		h.ServeHTTP(lw, r)

		status := lw.status
		if status == 0 {
			status = http.StatusOK
		}
		log.Printf("%s %q from %s -> %03d in %s",
			r.Method, r.URL.Path, r.RemoteAddr, status, time.Since(start))
	})
}
