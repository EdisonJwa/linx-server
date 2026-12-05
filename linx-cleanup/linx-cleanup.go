package main

import (
	"flag"
	"io"
	"log"
	"os"

	"github.com/andreimarcu/linx-server/cleanup"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run performs one cleanup pass and reports the outcome as an exit code: 0 on
// success, 1 when the store could not be cleaned, 2 for a usage error. The
// error is printed instead of panicking so a scheduled cleanup job fails
// visibly without a crash.
func run(args []string, stderr io.Writer) int {
	var filesDir string
	var metaDir string
	var noLogs bool

	fs := flag.NewFlagSet("linx-cleanup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&filesDir, "filespath", "files/",
		"path to files directory")
	fs.StringVar(&metaDir, "metapath", "meta/",
		"path to metadata directory")
	fs.BoolVar(&noLogs, "nologs", false,
		"don't log deleted files")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if err := cleanup.Cleanup(filesDir, metaDir, noLogs); err != nil {
		logger := log.New(stderr, "", 0)
		logger.Print(err)
		return 1
	}

	return 0
}
