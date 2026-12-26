// Command makenotices writes THIRD_PARTY_NOTICES.txt: the licenses of all the
// code and files of others that are in CrayonKat. Most of them ask that their
// text goes with every copy of the program, so it's built in and the settings
// link to it.
//
//	go generate .
//
// Run it after adding or updating a dependency. A test fails if it's forgotten.
package main

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// systems are the ones that releases and the Docker image are built for. Each
// one uses other packages.
var systems = []string{"windows/amd64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

// goName is Go itself. Its library is in every Go program.
const goName = "Go (the language and its library)"

// bundled is what was copied into this repository. go list doesn't know about it.
// The logos from simpleicons.org are CC0, which asks for nothing,
// and the ones from Wikimedia Commons are public domain.
var bundled = map[string]string{
	"Dashboard Icons (the Marvel Rivals logo)": "internal/status/licenses/dashboard-icons.txt",
	"Lucide (the webhook icon)":                "internal/status/licenses/lucide.txt",
	"net-merge (Net Fusion's engine)":          "internal/netmerge/LICENSE",
	"Wintun driver (wintun.dll)":               "internal/wintun/LICENSE.txt",
	"circle-flags (the country flags)":         "internal/status/flags/LICENSE",
	"JetBrains Mono (the font)":                "internal/status/fonts/OFL.txt",
}

var licenseFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([-_.].*)?$`)

func main() {
	out := flag.String("o", "THIRD_PARTY_NOTICES.txt", "file to write")
	flag.Parse()
	if err := write(*out); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func write(path string) error {
	// The program builds the file in, so go list fails while there's none.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	text, err := notices(".")
	if err != nil {
		return err
	}
	return os.WriteFile(path, text, 0o644)
}

// notices makes the whole text. root is the top folder of the repository.
func notices(root string) ([]byte, error) {
	names, err := collect(root)
	if err != nil {
		return nil, err
	}
	// Many use the very same text, so it's there once, below all their names.
	type notice struct{ who, text string }
	var list []notice
	for text, who := range names {
		slices.Sort(who)
		list = append(list, notice{strings.Join(slices.Compact(who), "\n"), text})
	}
	slices.SortFunc(list, func(a, b notice) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.who), strings.ToLower(b.who)), strings.Compare(a.text, b.text))
	})
	var b bytes.Buffer
	b.WriteString("CrayonKat contains code and files made by others. Thank you!\n" +
		"These are their names and licenses. CrayonKat itself is MIT licensed.\n")
	line := strings.Repeat("=", 78)
	for _, n := range list {
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n%s\n", line, n.who, line, n.text)
	}
	return b.Bytes(), nil
}

// collect returns who uses which license text.
func collect(root string) (map[string][]string, error) {
	names := map[string][]string{}
	add := func(who, path string) error {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// The same on every system, whatever git did to the line endings.
		clean := strings.Trim(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n")
		names[clean] = append(names[clean], who)
		return nil
	}
	for who, path := range bundled {
		if err := add(who, filepath.Join(root, path)); err != nil {
			return nil, err
		}
	}
	goRoot, err := run(root, "", "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"LICENSE", "PATENTS"} {
		if err := add(goName, filepath.Join(strings.TrimSpace(goRoot), f)); err != nil {
			return nil, err
		}
	}

	found := map[string]bool{} // By module: has a license.
	seen := map[string]bool{}  // Folders that were looked at.
	for _, system := range systems {
		const format = `{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Dir}}|{{.Dir}}{{range .EmbedFiles}}|{{.}}{{end}}{{end}}{{end}}`
		packages, err := run(root, system, "list", "-deps", "-f", format, "./cmd/crayonkat")
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(packages) {
			f := strings.Split(strings.TrimSpace(line), "|")
			if len(f) < 3 {
				continue
			}
			module, top, dir := f[0], f[1], f[2]
			found[module] = found[module] || false
			// A part copied from somebody else has its license next to it, in
			// any folder up to the module's own. The same for built-in files.
			from := []string{dir}
			for _, embedded := range f[3:] {
				from = append(from, filepath.Dir(filepath.Join(dir, embedded)))
			}
			for _, d := range from {
				for ; !seen[d]; d = filepath.Dir(d) {
					seen[d] = true
					entries, err := os.ReadDir(d)
					if err != nil {
						return nil, err
					}
					for _, e := range entries {
						if e.IsDir() || !licenseFile.MatchString(e.Name()) {
							continue
						}
						who := module
						if d != top {
							rel, err := filepath.Rel(top, d)
							if err != nil {
								return nil, err
							}
							who += "/" + filepath.ToSlash(rel)
						}
						if err := add(who, filepath.Join(d, e.Name())); err != nil {
							return nil, err
						}
						found[module] = true
					}
					if d == top {
						break
					}
				}
			}
		}
	}
	if len(found) == 0 {
		return nil, errors.New("go list found no dependencies")
	}
	for module, ok := range found {
		if !ok {
			return nil, fmt.Errorf("%s has no license file. Without one nobody may pass it on", module)
		}
	}
	return names, nil
}

// run runs the go command in root, for another system if one is given.
func run(root, system string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if goos, arch, ok := strings.Cut(system, "/"); ok {
		cmd.Env = append(cmd.Env, "GOOS="+goos, "GOARCH="+arch)
	}
	var problem bytes.Buffer
	cmd.Stderr = &problem
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w: %s", args[0], err, problem.String())
	}
	return string(out), nil
}
