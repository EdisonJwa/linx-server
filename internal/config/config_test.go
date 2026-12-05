package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newConfigTestFlagSet() (*flag.FlagSet, *bool, *int, *string) {
	fs := flag.NewFlagSet("config-test", flag.ContinueOnError)
	forceRandom := fs.Bool("force-random-filename", false, "")
	maxsize := fs.Int("maxsize", 0, "")
	siteName := fs.String("site-name", "", "")
	return fs, forceRandom, maxsize, siteName
}

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "linx.ini")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("could not write config file: %v", err)
	}
	return path
}

func TestLoadINIConfigKeyMatchingIsCaseAndDashInsensitive(t *testing.T) {
	for _, key := range []string{
		"force-random-filename",
		"forceRandomFilename",
		"forcerandomfilename",
		"FORCE-RANDOM-FILENAME",
	} {
		t.Run(key, func(t *testing.T) {
			fs, forceRandom, _, _ := newConfigTestFlagSet()
			path := writeConfigFile(t, key+" = true\n")

			if err := ApplyFile(fs, path, nil); err != nil {
				t.Fatalf("loadINIConfig: %v", err)
			}
			if !*forceRandom {
				t.Fatalf("key %q did not set -force-random-filename", key)
			}
		})
	}
}

func TestLoadINIConfigCommandLineWins(t *testing.T) {
	fs, _, maxsize, _ := newConfigTestFlagSet()
	if err := fs.Parse([]string{"-maxsize=99"}); err != nil {
		t.Fatalf("flag parse: %v", err)
	}

	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	path := writeConfigFile(t, "maxsize = 5\n")
	if err := ApplyFile(fs, path, set); err != nil {
		t.Fatalf("loadINIConfig: %v", err)
	}
	if *maxsize != 99 {
		t.Fatalf("maxsize = %d, want the command-line value 99", *maxsize)
	}
}

func TestLoadINIConfigCommentsSectionsBOMAndQuotes(t *testing.T) {
	fs, _, maxsize, siteName := newConfigTestFlagSet()

	content := "\ufeff# leading comment\n\n[server]\nmaxsize = 7 # trailing comment\nsite-name = \"a#b;c\" ; comment\n; another comment\n"
	path := writeConfigFile(t, content)

	if err := ApplyFile(fs, path, nil); err != nil {
		t.Fatalf("loadINIConfig: %v", err)
	}
	if *maxsize != 7 {
		t.Fatalf("maxsize = %d, want 7", *maxsize)
	}
	if *siteName != "a#b;c" {
		t.Fatalf("site-name = %q, want %q", *siteName, "a#b;c")
	}
}

func TestLoadINIConfigUnknownKey(t *testing.T) {
	fs, _, _, _ := newConfigTestFlagSet()
	path := writeConfigFile(t, "# comment\nnot-a-flag = 1\n")

	err := ApplyFile(fs, path, nil)
	if err == nil {
		t.Fatal("loadINIConfig accepted an unknown key")
	}
	for _, want := range []string{path, "line 2", "not-a-flag"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoadINIConfigInvalidValue(t *testing.T) {
	fs, _, _, _ := newConfigTestFlagSet()
	path := writeConfigFile(t, "maxsize = not-a-number\n")

	err := ApplyFile(fs, path, nil)
	if err == nil {
		t.Fatal("loadINIConfig accepted an invalid value")
	}
	for _, want := range []string{path, "line 1", "maxsize"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoadINIConfigMissingFile(t *testing.T) {
	fs, _, _, _ := newConfigTestFlagSet()
	path := filepath.Join(t.TempDir(), "missing.ini")

	err := ApplyFile(fs, path, nil)
	if err == nil {
		t.Fatal("loadINIConfig accepted a missing config file")
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("error %q does not mention the missing path %q", err, path)
	}
}

func TestLoadINIConfigMalformedLine(t *testing.T) {
	fs, _, _, _ := newConfigTestFlagSet()
	path := writeConfigFile(t, "maxsize\n")

	err := ApplyFile(fs, path, nil)
	if err == nil {
		t.Fatal("loadINIConfig accepted a line without '='")
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("error %q does not name the file and line", err)
	}
}

func TestResolveConfigPath(t *testing.T) {
	exe := filepath.Join("opt", "linx", "linx-server")
	exeDir := filepath.Dir(exe)
	absolute, err := filepath.Abs("linx.ini")
	if err != nil {
		t.Fatalf("could not build an absolute path: %v", err)
	}

	cases := []struct {
		name   string
		config string
		want   string
	}{
		{"plain relative is exe relative", "linx.ini", filepath.Join(exeDir, "linx.ini")},
		{"dot relative stays relative", "./linx.ini", "./linx.ini"},
		{"absolute stays absolute", absolute, absolute},
		{"empty", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolvePath(tc.config, exe); got != tc.want {
				t.Fatalf("ResolvePath(%q, %q) = %q, want %q", tc.config, exe, got, tc.want)
			}
		})
	}
}

func TestRegisterFlagsDefinesHistoricalNames(t *testing.T) {
	var cfg Config

	// A fresh set is used so this test does not touch flag.CommandLine.
	fs := flag.NewFlagSet("register-flags-test", flag.ContinueOnError)
	RegisterFlags(fs, &cfg)

	for _, name := range []string{
		"config", "bind", "filespath", "metapath", "basicauth", "nologs",
		"allowhotlink", "sitename", "siteurl", "selifpath", "maxsize",
		"maxexpiry", "certfile", "keyfile", "realip", "fastcgi",
		"remoteuploads", "remoteuploadsallowprivate", "remoteuploadtimeout",
		"authfile", "remoteauthfile", "contentsecuritypolicy",
		"filecontentsecuritypolicy", "referrerpolicy", "filereferrerpolicy",
		"xframeoptions", "addheader", "nodirectagents", "s3-endpoint",
		"s3-region", "s3-bucket", "s3-force-path-style",
		"force-random-filename", "access-cookie-expiry", "custompagespath",
		"cleanup-every-minutes",
	} {
		if fs.Lookup(name) == nil {
			t.Errorf("flag -%s is not registered", name)
		}
	}

	// Flags owned by the removed library must not come back.
	for _, name := range []string{"allowUnknownFlags", "allowMissingConfig", "dumpflags", "configUpdateInterval"} {
		if fs.Lookup(name) != nil {
			t.Errorf("flag -%s should not be registered", name)
		}
	}
}

func TestConfigFileAppliesProductionFlag(t *testing.T) {
	var cfg Config
	fs := flag.NewFlagSet("production-flag-test", flag.ContinueOnError)
	RegisterFlags(fs, &cfg)

	path := writeConfigFile(t, "max-expiry = 7\n")
	if err := ApplyFile(fs, path, nil); err != nil {
		t.Fatalf("ApplyFile: %v", err)
	}
	if cfg.MaxExpiry != 7 {
		t.Fatalf("maxexpiry = %d, want 7", cfg.MaxExpiry)
	}
}
