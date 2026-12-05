package main

import (
	"embed"
	"io/fs"

	"github.com/andreimarcu/linx-server/internal/server"
)

// The built web interface, embedded whole. The all: prefix includes dot
// directories such as .vite/manifest.json, which a plain pattern skips.
//
//go:embed all:ui/dist
var uiDist embed.FS

// distFS is the embedded interface tree, rooted at the build directory.
func distFS() fs.FS {
	dist, err := fs.Sub(uiDist, "ui/dist")
	if err != nil {
		panic(err)
	}
	return dist
}

func main() {
	server.Main(distFS(), buildName())
}
