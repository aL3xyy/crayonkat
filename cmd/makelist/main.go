// Command makelist writes release.json for the files scripts/release.sh
// built, and checks it once it's signed. It uses update.List and update.Check,
// the same code every copy reads it with, so the two can't drift apart. It
// writes to a file instead of stdout because PowerShell's > saves UTF-16, and
// the signature covers the exact bytes.
//
//	go run ./cmd/makelist -version v0.1.1 -o dist/release.json dist/crayonkat-*
//	go run ./cmd/makelist -version v0.1.1 -check dist/release.json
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
	check := flag.String("check", "", "instead of writing, check this signed list (and its .sig) the way every copy will")
	flag.Parse()

	var err error
	if *check != "" {
		err = checkList(*check, *version)
	} else {
		err = write(*out, *version, flag.Args())
	}
	if err != nil {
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

// checkList catches a list signed with a key CrayonKat doesn't know. ssh-keygen
// would still call that signature good, and every copy would quietly ignore
// the release.
func checkList(path, version string) error {
	list, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(path + ".sig")
	if err != nil {
		return err
	}
	// v0.0.0 is older than any release, so only the signature can fail.
	l, err := update.Check(list, sig, "v0.0.0")
	if err != nil {
		return err
	}
	if l.Version != version {
		return fmt.Errorf("list says %s, want %s", l.Version, version)
	}
	fmt.Println("ok: signed by a CrayonKat key,", l.Version, "for", len(l.Files), "systems")
	return nil
}
