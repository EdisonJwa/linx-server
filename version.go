package main

// The build's identity, written in with -ldflags by build.sh and the
// Dockerfile (-X main.version=…). A plain `go build` keeps the defaults.
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// buildName is the version line of the start-up log and of -version.
func buildName() string {
	return version + " (" + commit + ", " + buildDate + ")"
}
