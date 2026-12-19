package update

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	ErrSignature = errors.New("release list isn't signed by a CrayonKat key")
	ErrNotNewer  = errors.New("release isn't newer than this version")
)

// namespace is what the release script passes to ssh-keygen -Y sign -n. A
// signature made for anything else, like a git commit, doesn't count here.
const namespace = "crayonkat-release"

// Check returns the release list if it's signed by one of the release keys and
// its version is newer than current. The signature is checked before the list
// is read at all: until then it's just bytes from the internet.
func Check(list, sig []byte, current string) (List, error) {
	return check(list, sig, trustedKeys, current)
}

func check(list, sig []byte, trusted []string, current string) (List, error) {
	if err := verify(list, sig, trusted); err != nil {
		return List{}, fmt.Errorf("%w: %v", ErrSignature, err)
	}
	var l List
	if err := json.Unmarshal(list, &l); err != nil {
		return List{}, fmt.Errorf("read release list: %w", err)
	}
	// The version comes from the signed list, so an old release with a known
	// bug can't be offered again: its signature is still right.
	if !newer(l.Version, current) {
		return List{}, fmt.Errorf("%w: %s, running %s", ErrNotNewer, l.Version, current)
	}
	return l, nil
}

// verify checks an ssh-keygen signature (the SSHSIG format, see PROTOCOL.sshsig
// in OpenSSH). The signature names its key, and it only counts if that's one
// of the trusted ones.
func verify(msg, armored []byte, trusted []string) error {
	block, _ := pem.Decode(armored)
	if block == nil || block.Type != "SSH SIGNATURE" {
		return errors.New("not an ssh signature")
	}
	r := reader{b: block.Bytes}
	magic := r.bytes(6)
	version := r.uint32()
	pub := r.string()
	ns := r.string()
	reserved := r.string()
	hashAlg := r.string()
	sigBlob := r.string()
	if r.err != nil || len(r.b) != 0 || string(magic) != "SSHSIG" || version != 1 {
		return errors.New("malformed signature")
	}
	if string(ns) != namespace {
		return fmt.Errorf("signed for %q", ns)
	}

	key, err := trustedKey(pub, trusted)
	if err != nil {
		return err
	}

	s := reader{b: sigBlob}
	sigType := s.string()
	signature := s.string()
	if s.err != nil || len(s.b) != 0 || string(sigType) != "ssh-ed25519" || len(signature) != ed25519.SignatureSize {
		return errors.New("malformed signature")
	}

	var digest []byte
	switch string(hashAlg) {
	case "sha512":
		h := sha512.Sum512(msg)
		digest = h[:]
	case "sha256":
		h := sha256.Sum256(msg)
		digest = h[:]
	default:
		return fmt.Errorf("unknown hash %q", hashAlg)
	}

	// What ssh-keygen actually signed: not the file, but its hash wrapped
	// together with the namespace, so neither can be swapped on its own.
	var signed bytes.Buffer
	signed.WriteString("SSHSIG")
	writeString(&signed, ns)
	writeString(&signed, reserved)
	writeString(&signed, hashAlg)
	writeString(&signed, digest)
	if !ed25519.Verify(key, signed.Bytes(), signature) {
		return errors.New("signature doesn't match")
	}
	return nil
}

// trustedKey returns the Ed25519 key in pub if it's one of the trusted ones.
func trustedKey(pub []byte, trusted []string) (ed25519.PublicKey, error) {
	for _, line := range trusted {
		blob, err := parseKey(line)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(blob, pub) {
			continue
		}
		r := reader{b: blob}
		keyType := r.string()
		key := r.string()
		if r.err != nil || len(r.b) != 0 || string(keyType) != "ssh-ed25519" || len(key) != ed25519.PublicKeySize {
			return nil, errors.New("malformed key")
		}
		return ed25519.PublicKey(key), nil
	}
	return nil, errors.New("signed by an unknown key")
}

// parseKey returns the key in a line of a .pub file: "ssh-ed25519 AAAA... comment".
func parseKey(line string) ([]byte, error) {
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "ssh-ed25519" {
		return nil, errors.New("not an ssh-ed25519 key")
	}
	return base64.StdEncoding.DecodeString(f[1])
}

// newer says if a is a later release than b. Only plain releases like v1.2.3
// count: a build between tags or a test version is never offered as an update.
func newer(a, b string) bool {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	rest, ok := strings.CutPrefix(v, "v")
	if !ok {
		return out, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		// Atoi takes "+1" and "-1", a version has only digits.
		if err != nil || n < 0 || p == "" || p[0] == '+' || p[0] == '-' {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// reader reads the SSH wire format: a uint32 is 4 bytes big-endian, and a
// string is its length as a uint32 followed by that many bytes. After the
// first error every read returns nothing, so the caller checks err once.
type reader struct {
	b   []byte
	err error
}

func (r *reader) bytes(n int) []byte {
	if r.err != nil || len(r.b) < n {
		r.err = errors.New("too short")
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) uint32() uint32 {
	b := r.bytes(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

func (r *reader) string() []byte {
	n := r.uint32()
	if r.err != nil || uint64(n) > uint64(len(r.b)) {
		r.err = errors.New("too short")
		return nil
	}
	return r.bytes(int(n))
}

func writeString(w *bytes.Buffer, s []byte) {
	_ = binary.Write(w, binary.BigEndian, uint32(len(s)))
	w.Write(s)
}
