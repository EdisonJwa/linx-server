package middleware

import (
	"net/http"
	"strings"
)

type addheaders struct {
	h       http.Handler
	headers []string
}

func (a addheaders) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, header := range a.headers {
		// A header configured without the ": " separator carries no value to
		// add. setup() refuses those at startup, and skipping one here keeps a
		// second config path from turning into a panic on a request goroutine.
		name, value, ok := strings.Cut(header, ": ")
		if !ok {
			continue
		}
		w.Header().Add(name, value)
	}

	a.h.ServeHTTP(w, r)
}

func AddHeaders(headers []string) func(http.Handler) http.Handler {
	fn := func(h http.Handler) http.Handler {
		return addheaders{h, headers}
	}
	return fn
}
