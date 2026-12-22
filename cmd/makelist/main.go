// Command makelist writes release.json for the files scripts/release.sh
// built, and checks it once it's signed. It uses update.List and update.Check,
// the same code every copy reads it with, so the two can't drift apart. It
// writes to a file instead of stdout because PowerShell's > saves UTF-16, and
// the signature covers the exact bytes.
//
//	go run ./cmd/makelist -version v0.1.1 -o dist/release.json dist/upload/* dist/setup/CrayonKat-Setup.exe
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
	changelog := flag.String("changelog", "CHANGELOG.md", "where the points about this release are")
	out := flag.String("o", "release.json", "file to write")
	check := flag.String("check", "", "instead of writing, check this signed list (and its .sig) the way every copy will")
	flag.Parse()

	var err error
	if *check != "" {
		err = checkList(*check, *version)
	} else {
		err = write(*out, *version, *changelog, flag.Args())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func write(path, version, changelog string, files []string) error {
	text, err := os.ReadFile(changelog)
	if err != nil {
		return err
	}
	notes, err := update.Notes(string(text), version)
	if err != nil {
		return err
	}
	list, err := update.Make(version, notes, files)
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
	setup := "no setup"
	if l.Setup != nil {
		setup = "with " + l.Setup.Name
	}
	fmt.Println("ok: signed by a CrayonKat key,", l.Version, "for", len(l.Files), "systems,", setup)
	return nil
}
