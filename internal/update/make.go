package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The systems releases are built for, next to Windows on amd64. A name outside these is a typo, and a
// copy would never find its file under it.
var (
	systems = map[string]bool{"linux": true, "darwin": true}
	arches  = map[string]bool{"amd64": true, "arm64": true}
)

// SetupName is the Windows installer's file, the one people download first.
const SetupName = "CrayonKat-Setup.exe"

// Make returns the release list for the built files. They're named
// crayonkat-GOOS-GOARCH, and just CrayonKat.exe for Windows. A copy finds its
// download by the name in this list. The Windows installer, if there is one,
// goes into Setup. Anything unexpected is an error, because the list gets
// signed and every copy out there trusts it.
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
		if name == SetupName {
			if l.Setup != nil {
				return List{}, errors.New("two setups")
			}
			f, err := fileOf(p)
			if err != nil {
				return List{}, err
			}
			l.Setup = &f
			continue
		}
		system, err := systemOf(name)
		if err != nil {
			return List{}, err
		}
		if _, dup := l.Files[system]; dup {
			return List{}, fmt.Errorf("two files for %s", system)
		}
		f, err := fileOf(p)
		if err != nil {
			return List{}, err
		}
		l.Files[system] = f
	}
	// The setup brings CrayonKat.exe along, and that program updates itself
	// from Files later. One without the other is a release script gone wrong.
	if _, ok := l.Files["windows/amd64"]; l.Setup != nil && !ok {
		return List{}, fmt.Errorf("%s without CrayonKat.exe", SetupName)
	}
	return l, nil
}

// fileOf returns a list entry for a built file. An empty one is an error: a
// build that failed halfway can leave one behind.
func fileOf(path string) (File, error) {
	name := filepath.Base(path)
	size, sum, err := hashFile(path)
	if err != nil {
		return File{}, err
	}
	if size == 0 {
		return File{}, fmt.Errorf("%s is empty", name)
	}
	return File{Name: name, Size: size, SHA256: sum}, nil
}

// Version is a release with its points from the changelog.
type Version struct {
	Version string
	Notes   []string
}

// Versions returns the releases in the changelog that have points, in the
// order they're in there.
func Versions(changelog string) []Version {
	var all []Version
	for line := range strings.Lines(changelog) {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "## "); ok {
			all = append(all, Version{Version: title})
		} else if note, ok := strings.CutPrefix(line, "- "); ok && len(all) > 0 {
			last := &all[len(all)-1]
			last.Notes = append(last.Notes, note)
		}
	}
	return slices.DeleteFunc(all, func(v Version) bool { return len(v.Notes) == 0 })
}

// Notes returns the points under "## version" in the changelog. None is an
// error: a release that can't say what's new isn't finished.
func Notes(changelog, version string) ([]string, error) {
	for _, v := range Versions(changelog) {
		if v.Version == version {
			return v.Notes, nil
		}
	}
	return nil, fmt.Errorf("the changelog has no points under \"## %s\"", version)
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
