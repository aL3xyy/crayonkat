// Package update finds, checks and installs new versions of CrayonKat.
package update

// List is release.json, the signed note that comes with every release. The
// release script writes it and every copy of CrayonKat reads it, so both use
// this one type. Fields can be added later, but never renamed or removed:
// copies out there would stop finding them.
type List struct {
	Version string `json:"version"`
	// Notes says what's new, one short sentence each. Missing before v0.2.1.
	Notes []string `json:"notes,omitempty"`
	// Files are keyed by GOOS/GOARCH, like "windows/amd64".
	Files map[string]File `json:"files"`
	// Setup is the Windows installer, from v0.4.0 on. It's here so people can
	// check it with the same keys. Running copies never download it: they
	// update with their file in Files.
	Setup *File `json:"setup,omitempty"`
}

// File is one download in a release.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // in hex
}
