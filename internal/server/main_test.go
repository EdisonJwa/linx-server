package server

import (
	"os"
	"testing"
)

// TestMain gives the package the built interface tree the binary embeds;
// the tests read it from the repository's build directory.
func TestMain(m *testing.M) {
	webDist = os.DirFS("../../ui/dist")
	os.Exit(m.Run())
}
