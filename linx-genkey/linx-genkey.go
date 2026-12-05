package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/andreimarcu/linx-server/auth/apikeys"
)

var errNoInput = errors.New("no key provided on standard input")

// readKeyLine reads exactly one line (without its trailing newline) from r.
// It reports an error when the input ends before a line is available, or when
// the scanner itself fails.
func readKeyLine(r io.Reader) (string, error) {
	if f, ok := r.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(os.Stderr, "Enter key to hash: ")
		pw, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("failed to read key: %v", err)
		}
		if len(pw) == 0 {
			return "", errNoInput
		}
		return string(pw), nil
	}

	scanner := bufio.NewScanner(r)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", fmt.Errorf("failed to read key: %v", err)
		}
		return "", errNoInput
	}

	return scanner.Text(), nil
}

// generateKey turns a key into a salted auth-file line. It refuses empty or
// whitespace-only keys so linx-genkey can never mint a degenerate credential.
func generateKey(key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("refusing to hash an empty or whitespace-only key")
	}

	return apikeys.GenerateKey(key)
}

func main() {
	key, err := readKeyLine(os.Stdin)
	if err != nil {
		fatalf("%v", err)
	}

	line, err := generateKey(key)
	if err != nil {
		fatalf("%v", err)
	}

	fmt.Println(line)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "linx-genkey: "+format+"\n", args...)
	os.Exit(1)
}
