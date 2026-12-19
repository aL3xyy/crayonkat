// Package update finds, checks and installs new versions of CrayonKat.
package update

// List is release.json, the signed note that comes with every release. The
// release script writes it and every copy of CrayonKat reads it, so both use
// this one type. Fields can be added later, but never renamed or removed:
// copies out there would stop finding them.
type List struct {
	Version string `json:"version"`
	// Files are keyed by GOOS/GOARCH, like "windows/amd64".
	Files map[string]File `json:"files"`
}

// File is one download in a release.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // in hex
}
