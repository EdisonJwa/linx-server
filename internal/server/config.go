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
	configPath, err := resolveConfigPath(flags.ConfigFile)
	if err != nil {
		log.Fatal(err)
	}
	if err := config.ApplyFile(flag.CommandLine, configPath, setOnCommandLine); err != nil {
		log.Fatal(err)
	}
}

// resolveConfigPath resolves -config against the running executable's path.
// os.Args[0] is not enough: it can be a bare command found on PATH or a
// symlink, so a relative config path would name the wrong directory.
func resolveConfigPath(configPath string) (string, error) {
	executablePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("could not locate the running executable to resolve -config %q: %w", configPath, err)
	}
	return config.ResolvePath(configPath, executablePath), nil
}
