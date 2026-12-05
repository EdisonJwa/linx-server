package server

import (
	"github.com/andreimarcu/linx-server/internal/markdown"
	"log"
	"os"
	"path"
	"strings"
)

// initializeCustomPages renders every Markdown file in customPagesDir as a
// page of its own, named after the file without the extension.
func initializeCustomPages(customPagesDir string) {
	entries, err := os.ReadDir(customPagesDir)
	if err != nil {
		log.Fatal("Error reading the custom pages directory: ", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fileName := entry.Name()

		extension := ".md"
		if len(fileName) <= len(extension) || !strings.EqualFold(fileName[len(fileName)-len(extension):], extension) {
			continue
		}

		contents, err := os.ReadFile(path.Join(customPagesDir, fileName))
		if err != nil {
			log.Fatalf("Error reading file %s", fileName)
		}

		name := fileName[:len(fileName)-len(extension)]
		customPages[name] = string(markdown.Render(contents))
		customPagesNames[name] = strings.ReplaceAll(name, "_", " ")
	}
}
