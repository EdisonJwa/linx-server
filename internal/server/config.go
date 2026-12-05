package server

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/andreimarcu/linx-server/internal/config"
)

// buildIdentity is the version line of the start-up log and of -version, set
// by Main from the root's build name.
var buildIdentity = "dev"

// parseFlags parses the command line and then applies the -config file. Values
// given on the command line win over values from the file.
func parseFlags() {
	flags := config.RegisterFlags(flag.CommandLine, &Config)
	flag.Parse()

	if flags.Version {
		fmt.Println("linx-server " + buildIdentity)
		os.Exit(0)
	}

	if flags.ConfigFile == "" {
		return
	}

	setOnCommandLine := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		setOnCommandLine[f.Name] = true
	})
	if err := config.ApplyFile(flag.CommandLine, config.ResolvePath(flags.ConfigFile, os.Args[0]), setOnCommandLine); err != nil {
		log.Fatal(err)
	}
}
