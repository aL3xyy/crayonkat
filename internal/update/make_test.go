package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMake(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	win := write("crayonkat-windows-amd64.exe", "hello")
	linux := write("crayonkat-linux-arm64", "hi")

	got, err := Make("v0.1.1", []string{"A gear on every page"}, []string{win, linux})
	if err != nil {
		t.Fatal(err)
	}
	want := List{
		Version: "v0.1.1",
		Files: map[string]File{
			// sha256 of "hello" and "hi", from sha256sum.
			"windows/amd64": {Name: "crayonkat-windows-amd64.exe", Size: 5, SHA256: "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"},
			"linux/arm64":   {Name: "crayonkat-linux-arm64", Size: 2, SHA256: "8f434346648f6b96df89dda901c5176b10a6d83961dd3c1ac88b59b2dc327aa4"},
		},
	}
	if len(got.Notes) != 1 || got.Notes[0] != "A gear on every page" {
		t.Errorf("notes = %q", got.Notes)
	}
	if got.Version != want.Version || len(got.Files) != len(want.Files) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for k, w := range want.Files {
		if got.Files[k] != w {
			t.Errorf("%s = %+v, want %+v", k, got.Files[k], w)
		}
	}
}

// Every mistake here ends up in a signed release, so Make refuses instead of
// guessing.
func TestMakeRefuses(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	empty := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name    string
		version string
		files   []string
	}{
		{"no files", "v0.1.1", nil},
		{"build between tags", "v0.1.1-0.20261219163328-4d94d1fc3a02", []string{file("crayonkat-linux-amd64")}},
		{"dirty build", "v0.1.1+dirty", []string{file("crayonkat-linux-amd64")}},
		{"name without system", "v0.1.1", []string{file("crayonkat.exe")}},
		{"someone else's file", "v0.1.1", []string{file("other-linux-amd64")}},
		{"typo in the system", "v0.1.1", []string{file("crayonkat-lnux-amd64")}},
		{"windows without .exe", "v0.1.1", []string{file("crayonkat-windows-amd64")}},
		{".exe that isn't windows", "v0.1.1", []string{file("crayonkat-linux-amd64.exe")}},
		{"same system twice", "v0.1.1", []string{file("crayonkat-darwin-arm64"), filepath.Join(dir, "crayonkat-darwin-arm64")}},
		{"missing file", "v0.1.1", []string{filepath.Join(dir, "crayonkat-darwin-amd64")}},
		// A build that failed halfway can leave one behind.
		{"empty file", "v0.1.1", []string{empty("crayonkat-windows-amd64.exe")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Make(tt.version, nil, tt.files); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestNotes(t *testing.T) {
	const log = "# What's new\r\n\r\n- not a version\r\n\r\n## v0.2.10\r\n\r\n- ten\r\n\r\n## v0.2.1\r\n\r\n- one\r\n- two\r\n\r\n## v0.2.0\r\n"
	got, err := Notes(log, "v0.2.1")
	if err != nil || len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Errorf("Notes = %q, %v, want one and two", got, err)
	}
	// Forgotten, and there but empty.
	for _, v := range []string{"v0.2.2", "v0.2.0"} {
		if got, err := Notes(log, v); err == nil {
			t.Errorf("%s: no error, got %q", v, got)
		}
	}
}
