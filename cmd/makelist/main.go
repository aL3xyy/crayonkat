// Command makelist writes release.json for the files scripts/release.sh
// built. It uses update.List, the same type every copy reads it with, so the
// two can't drift apart. It writes to a file instead of stdout because
// PowerShell's > saves UTF-16, and the signature covers the exact bytes.
//
//	go run ./cmd/makelist -version v0.1.1 -o dist/release.json dist/crayonkat-*
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/aL3xyy/crayonkat/internal/update"
)

func main() {
	version := flag.String("version", "", "the release, like v0.1.1")
	out := flag.String("o", "release.json", "file to write")
	flag.Parse()

	if err := write(*out, *version, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func write(path, version string, files []string) error {
	list, err := update.Make(version, files)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("encode list: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
