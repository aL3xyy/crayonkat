package update

import (
	"bytes"
	"encoding/binary"
	"encoding/pem"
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

// The signature is read by hand, so each part of it is broken on purpose
// here. Every one must be refused, and none may crash.
func TestVerifyDamagedSignatures(t *testing.T) {
	list := read(t, "release.json")
	block, _ := pem.Decode(read(t, "release.json.sig"))
	if block == nil {
		t.Fatal("test signature isn't PEM")
	}
	trusted := []string{string(read(t, "test.pub"))}
	tests := []struct {
		name   string
		damage func(b []byte) []byte
	}{
		{"cut short", func(b []byte) []byte { return b[:len(b)-1] }},
		{"cut after the header", func(b []byte) []byte { return b[:10] }},
		{"a byte too many", func(b []byte) []byte { return append(b, 0) }},
		{"wrong magic", func(b []byte) []byte { b[0] = 'X'; return b }},
		{"format version 2", func(b []byte) []byte { b[9] = 2; return b }},
		// The length of the first string, right after magic and version.
		{"length bigger than the data", func(b []byte) []byte { binary.BigEndian.PutUint32(b[10:], 0xFFFFFFFF); return b }},
		{"unknown hash", func(b []byte) []byte { return bytes.Replace(b, []byte("sha512"), []byte("sha999"), 1) }},
		{"other signature type", func(b []byte) []byte {
			i := bytes.LastIndex(b, []byte("ssh-ed25519"))
			b[i+len("ssh-ed25519")-1] = '8'
			return b
		}},
		{"one bit of the signature", func(b []byte) []byte { b[len(b)-1] ^= 1; return b }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blob := tt.damage(bytes.Clone(block.Bytes))
			sig := pem.EncodeToMemory(&pem.Block{Type: "SSH SIGNATURE", Bytes: blob})
			if err := verify(list, sig, trusted); err == nil {
				t.Error("damaged signature passed")
			}
		})
	}
	// The undamaged one passes, so the failures above are the damage.
	if err := verify(list, pem.EncodeToMemory(block), trusted); err != nil {
		t.Fatalf("good signature: %v", err)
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
