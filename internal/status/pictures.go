package status

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // picture types people can upload
	_ "image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// maxPictureSide is the largest width and height taken, in pixels. They're
// shown at 64 at most, and a small file can unpack into gigabytes.
const maxPictureSide = 512

// Pictures is the folder the monitors' pictures are in. Every picture gets a
// new random name and is never changed, so browsers can keep it forever.
type Pictures string

// save stores a cleaned picture and returns its file name.
func (p Pictures) save(img []byte) (string, error) {
	if err := os.MkdirAll(string(p), 0o755); err != nil {
		return "", fmt.Errorf("save picture: %w", err)
	}
	name := rand.Text() + ".png"
	if err := os.WriteFile(p.path(name), img, 0o644); err != nil {
		return "", fmt.Errorf("save picture: %w", err)
	}
	return name, nil
}

func (p Pictures) remove(name string) error { return os.Remove(p.path(name)) }

func (p Pictures) path(name string) string { return filepath.Join(string(p), name) }

func (p Pictures) serve(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	// Nothing else in the folder is served, and no path can lead out of it.
	if !scheduler.ValidPicture(name) {
		http.NotFound(w, r)
		return
	}
	img, err := os.ReadFile(p.path(name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(img)
}

// cleanPicture checks an uploaded picture and writes it again as a plain PNG.
// Only the pixels survive: the status page can be public, and phone photos
// carry things like the GPS position they were taken at.
func cleanPicture(raw []byte) ([]byte, error) {
	// The size comes first, from the header alone, before unpacking anything.
	size, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("CrayonKat can't open this picture. Choose a PNG, JPEG or GIF file")
	}
	if size.Width > maxPictureSide || size.Height > maxPictureSide {
		return nil, fmt.Errorf("this picture is too big. It can have at most %d × %d pixels", maxPictureSide, maxPictureSide)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("this picture is damaged. Choose another one")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, fmt.Errorf("convert picture: %w", err)
	}
	return out.Bytes(), nil
}

// initial is the letter shown for a monitor without a picture.
func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return ""
	}
	return strings.ToUpper(string(r))
}
