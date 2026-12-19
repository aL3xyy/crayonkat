package update

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The files in testdata were signed by the real ssh-keygen with a throwaway
// key, so these tests check against what the release script will make. How
// they were made is in testdata/README.md.
func TestCheck(t *testing.T) {
	list := read(t, "release.json")
	good := read(t, "release.json.sig")
	testKey := string(read(t, "test.pub"))

	tests := []struct {
		name    string
		list    []byte
		sig     []byte
		trusted []string
		current string
		wantErr error
	}{
		{name: "good", list: list, sig: good, trusted: []string{testKey}, current: "v0.1.0"},
		// The spare key is the second one programs know, and it has to work too.
		{name: "second key", list: list, sig: good, trusted: []string{releaseKey, testKey}, current: "v0.1.0"},
		{name: "list changed", list: bytes.Replace(list, []byte("8123456"), []byte("8123457"), 1), sig: good, trusted: []string{testKey}, current: "v0.1.0", wantErr: ErrSignature},
		{name: "key nobody trusts", list: list, sig: read(t, "release.json.stranger.sig"), trusted: []string{testKey}, current: "v0.1.0", wantErr: ErrSignature},
		{name: "signed for git", list: list, sig: read(t, "release.json.git.sig"), trusted: []string{testKey}, current: "v0.1.0", wantErr: ErrSignature},
		{name: "not a signature", list: list, sig: []byte("hello"), trusted: []string{testKey}, current: "v0.1.0", wantErr: ErrSignature},
		{name: "same version", list: list, sig: good, trusted: []string{testKey}, current: "v0.1.1", wantErr: ErrNotNewer},
		{name: "older version", list: list, sig: good, trusted: []string{testKey}, current: "v0.2.0", wantErr: ErrNotNewer},
		// v0.1.10 is newer than v0.1.1, even though "v0.1.1" sorts later as text.
		{name: "numbers, not text", list: list, sig: good, trusted: []string{testKey}, current: "v0.1.10", wantErr: ErrNotNewer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := check(tt.list, tt.sig, tt.trusted, tt.current)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got.Version != "v0.1.1" {
				t.Errorf("version = %q, want v0.1.1", got.Version)
			}
		})
	}
}

func TestNewer(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"v0.1.1", "v0.1.0", true},
		{"v0.1.10", "v0.1.9", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.2.0", false},
		// Anything that isn't a plain release never counts as newer.
		{"v0.2.0-rc1", "v0.1.0", false},
		{"v0.0.0-20261219163328-4d94d1fc3a02", "v0.0.0", false},
		{"0.2.0", "v0.1.0", false},
		{"v0.2", "v0.1.0", false},
		{"v0.2.0", "dev", false},
	}
	for _, tt := range tests {
		if got := newer(tt.a, tt.b); got != tt.want {
			t.Errorf("newer(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

// A typo in a built-in key would make every update fail, and only after the
// release is out.
func TestBuiltInKeys(t *testing.T) {
	for _, k := range trustedKeys {
		if _, err := parseKey(k); err != nil {
			t.Errorf("parse %q: %v", k, err)
		}
	}
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
