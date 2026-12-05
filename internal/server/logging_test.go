package server

import (
	"bytes"
	"log"
	"net/http/httptest"
	"testing"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	oldWriter := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})
	return &buf
}

func TestRequestLoggerHonoursNoLogs(t *testing.T) {
	setupTestConfig(t)
	Config.NoLogs = true
	mux := setup()

	buf := captureLog(t)

	req := httptest.NewRequest("GET", "/?secret=value", nil)
	mux.ServeHTTP(httptest.NewRecorder(), req)

	if buf.Len() != 0 {
		t.Fatalf("-nologs still wrote a request log line: %q", buf.String())
	}
}
