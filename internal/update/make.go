package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The systems releases are built for, next to Windows on amd64. A name outside these is a typo, and a
// copy would never find its file under it.
var (
	systems = map[string]bool{"linux": true, "darwin": true}
	arches  = map[string]bool{"amd64": true, "arm64": true}
)

// Make returns the release list for the built files. They're named
// crayonkat-GOOS-GOARCH, and just CrayonKat.exe for Windows. A copy finds its
// download by the name in this list. Anything unexpected is an error, because the list
// gets signed and every copy out there trusts it.
func Make(version string, notes, paths []string) (List, error) {
	if _, ok := parseVersion(version); !ok {
		return List{}, fmt.Errorf("version %q isn't a release like v1.2.3", version)
	}
	if len(paths) == 0 {
		return List{}, errors.New("no files")
	}
	l := List{Version: version, Notes: notes, Files: map[string]File{}}
	for _, p := range paths {
		name := filepath.Base(p)
		system, err := systemOf(name)
		if err != nil {
			return List{}, err
		}
		if _, dup := l.Files[system]; dup {
			return List{}, fmt.Errorf("two files for %s", system)
		}
		size, sum, err := hashFile(p)
		if err != nil {
			return List{}, err
		}
		if size == 0 {
			return List{}, fmt.Errorf("%s is empty", name)
		}
		l.Files[system] = File{Name: name, Size: size, SHA256: sum}
	}
	return l, nil
}

// Notes returns the points under "## version" in the changelog. None is an
// error: a release that can't say what's new isn't finished.
func Notes(changelog, version string) ([]string, error) {
	var notes []string
	here := false
	for line := range strings.Lines(changelog) {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "## "); ok {
			here = title == version
		} else if note, ok := strings.CutPrefix(line, "- "); ok && here {
			notes = append(notes, note)
		}
	}
	if len(notes) == 0 {
		return nil, fmt.Errorf("the changelog has no points under \"## %s\"", version)
	}
	return notes, nil
}

// systemOf returns "linux/amd64" for "crayonkat-linux-amd64". The Windows file
// is what people see in their Downloads folder, and there's only one, so it
// goes without the system.
func systemOf(name string) (string, error) {
	if name == "CrayonKat.exe" {
		return "windows/amd64", nil
	}
	parts := strings.Split(name, "-")
	if len(parts) != 3 || parts[0] != "crayonkat" || !systems[parts[1]] || !arches[parts[2]] {
		return "", fmt.Errorf("%s: want CrayonKat.exe or a name like crayonkat-linux-amd64", name)
	}
	return parts[1] + "/" + parts[2], nil
}

// hashFile returns the size and SHA-256 of a file. It reads it in pieces, so a
// big file isn't held in memory at once.
func hashFile(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return 0, "", fmt.Errorf("read %s: %w", path, err)
	}
	return size, hex.EncodeToString(h.Sum(nil)), nil
}
