package status

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

func square(side int) image.Image {
	img := image.NewPaletted(image.Rect(0, 0, side, side), color.Palette{color.Black, color.White})
	img.Set(1, 1, color.White)
	return img
}

func pngOf(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, square(side)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCleanPicture(t *testing.T) {
	var jpg, gifFile bytes.Buffer
	if err := jpeg.Encode(&jpg, square(20), nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifFile, square(20), nil); err != nil {
		t.Fatal(err)
	}
	// A JPEG comment right after the start marker, where cameras put EXIF too.
	const secret = "GPS 12.97N"
	tagged := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	tagged = append(tagged, jpg.Bytes()[2:]...)

	tests := []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{"png", pngOf(t, 20), ""},
		{"jpeg", jpg.Bytes(), ""},
		{"gif", gifFile.Bytes(), ""},
		{"hidden data", tagged, ""},
		{"largest", pngOf(t, maxPictureSide), ""},
		{"too big", pngOf(t, maxPictureSide+1), "at most 512"},
		{"cut off", pngOf(t, 20)[:60], "damaged"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "can't open this picture"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cleanPicture(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want one with %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := png.Decode(bytes.NewReader(got)); err != nil {
				t.Errorf("result isn't a PNG: %v", err)
			}
			if bytes.Contains(got, []byte(secret)) {
				t.Error("the hidden data is still in there")
			}
		})
	}
}

func TestInitial(t *testing.T) {
	for name, want := range map[string]string{"blog": "B", " shop": "S", "éclair": "É", "🐈 cat": "🐈", "": ""} {
		if got := initial(name); got != want {
			t.Errorf("initial(%q) = %q, want %q", name, got, want)
		}
	}
}

// pictureServer is adminServer with a picture folder.
func pictureServer(t *testing.T, start ...scheduler.Monitor) (http.Handler, *Monitors, Pictures) {
	t.Helper()
	m, path, _ := newTestMonitors(t, start...)
	store := NewStore(start)
	m.apply = func(list []scheduler.Monitor, r scheduler.Rename) error { store.SetMonitors(list, r); return nil }
	pics := Pictures(filepath.Join(filepath.Dir(path), "pics"))
	return Handler(store, Options{Monitors: m, Pictures: pics}), m, pics
}

// upload sends the form the way a browser does, with an empty file part when
// there's no picture.
func upload(t *testing.T, h http.Handler, path string, fields map[string]string, picture []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	all := map[string]string{"name": "blog", "kind": "website", "address": "blog.example", "interval": "30s"}
	for k, v := range fields {
		all[k] = v
	}
	for k, v := range all {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile("picture", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(picture); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", path, &body)
	r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:50000"
	r.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func pictureFiles(t *testing.T, p Pictures) []string {
	t.Helper()
	entries, err := os.ReadDir(string(p))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// One picture's whole life: added, kept, replaced, removed, and gone from the
// folder as soon as no monitor uses it.
func TestPictureLife(t *testing.T) {
	h, m, pics := pictureServer(t)
	must := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s = %d, want 303\n%s", what, rec.Code, rec.Body)
		}
	}
	picture := func(name string) string {
		t.Helper()
		mon, ok := m.Get(name)
		if !ok {
			t.Fatalf("no monitor %q", name)
		}
		return mon.Picture
	}

	must("add", upload(t, h, "/admin/monitors", nil, pngOf(t, 20)))
	first := picture("blog")
	if got := pictureFiles(t, pics); len(got) != 1 || got[0] != first {
		t.Fatalf("folder = %v, monitor has %q", got, first)
	}
	for _, page := range []string{"/", "/admin", "/m/blog", "/admin/monitors/blog/edit"} {
		if body := do(h, "GET", page, nil).Body.String(); !strings.Contains(body, `src="/pictures/`+first+`"`) {
			t.Errorf("GET %s doesn't show the picture", page)
		}
	}

	must("rename", upload(t, h, "/admin/monitors/blog", map[string]string{"name": "news"}, nil))
	if got := picture("news"); got != first {
		t.Errorf("picture after a rename = %q, want %q", got, first)
	}

	must("replace", upload(t, h, "/admin/monitors/news", map[string]string{"name": "news"}, pngOf(t, 30)))
	second := picture("news")
	if got := pictureFiles(t, pics); second == first || len(got) != 1 || got[0] != second {
		t.Errorf("folder after replacing = %v, want only %q", got, second)
	}

	must("remove picture", upload(t, h, "/admin/monitors/news", map[string]string{"name": "news", "remove-picture": "1"}, nil))
	if got := pictureFiles(t, pics); picture("news") != "" || len(got) != 0 {
		t.Errorf("after removing: monitor has %q, folder %v", picture("news"), got)
	}

	must("add again", upload(t, h, "/admin/monitors/news", map[string]string{"name": "news"}, pngOf(t, 20)))
	must("delete monitor", do(h, "POST", "/admin/monitors/news/delete", nil))
	if got := pictureFiles(t, pics); len(got) != 0 {
		t.Errorf("folder after deleting the monitor = %v, want it empty", got)
	}
}

// Someone copied an entry in the file by hand, so two monitors share one.
func TestPictureShared(t *testing.T) {
	a, b := mon("a"), mon("b")
	a.Picture = "ABCDEFGHIJKLMNOPQRSTUVWXYZ.png"
	b.Picture = a.Picture
	h, _, pics := pictureServer(t, a, b)
	if err := os.MkdirAll(string(pics), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pics.path(a.Picture), pngOf(t, 20), 0o644); err != nil {
		t.Fatal(err)
	}
	do(h, "POST", "/admin/monitors/a/delete", nil)
	if got := pictureFiles(t, pics); len(got) != 1 {
		t.Errorf("folder = %v, but b still uses the picture", got)
	}
}

func TestPictureRefused(t *testing.T) {
	// Another field was wrong: the picture stays picked, and nothing is left
	// in the folder.
	h, m, pics := pictureServer(t, mon("shop"))
	rec := upload(t, h, "/admin/monitors", map[string]string{"name": "shop"}, pngOf(t, 20))
	picked := regexp.MustCompile(`name="picked" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusUnprocessableEntity || picked == nil {
		t.Fatalf("status = %d, picture still in the form: %v", rec.Code, picked != nil)
	}
	if !strings.Contains(rec.Body.String(), `src="data:image/png;base64,`) {
		t.Error("the form doesn't show the picked picture")
	}
	if got := pictureFiles(t, pics); len(got) != 0 {
		t.Errorf("folder after a refused form = %v, want it empty", got)
	}
	value := strings.NewReplacer("&#43;", "+", "&#61;", "=").Replace(picked[1])
	if rec := upload(t, h, "/admin/monitors", map[string]string{"picked": value}, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("second try = %d, want 303\n%s", rec.Code, rec.Body)
	}
	if mon, _ := m.Get("blog"); mon.Picture == "" {
		t.Error("the picture got lost on the second try")
	}

	for name, tt := range map[string]struct {
		raw  []byte
		code int
		want string
	}{
		"can't open this picture": {[]byte("hello"), http.StatusUnprocessableEntity, "open this picture"},
		"huge file":               {make([]byte, maxForm+1), http.StatusRequestEntityTooLarge, "too big"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := upload(t, h, "/admin/monitors", map[string]string{"name": "new"}, tt.raw)
			if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("status = %d, want %d and %q", rec.Code, tt.code, tt.want)
			}
			if _, ok := m.Get("new"); ok {
				t.Error("the monitor was added anyway")
			}
		})
	}
}

func TestServePicture(t *testing.T) {
	dir := t.TempDir()
	pics := Pictures(filepath.Join(dir, "pics"))
	name, err := pics.save(pngOf(t, 20))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(dir, "secret.db"), pics.path("notes.txt")} {
		if err := os.WriteFile(f, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Anyone who can open the status page can ask for these.
	h := Handler(NewStore(nil), Options{Pictures: pics})
	tests := []struct {
		path string
		want int
	}{
		{"/pictures/" + name, http.StatusOK},
		{"/pictures/ABCDEFGHIJKLMNOPQRSTUVWXYZ.png", http.StatusNotFound},
		{"/pictures/notes.txt", http.StatusNotFound},
		{"/pictures/..%2Fsecret.db", http.StatusNotFound},
		{"/pictures/..%5Csecret.db", http.StatusNotFound},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
		if rec.Code != tt.want {
			t.Errorf("GET %s = %d, want %d", tt.path, rec.Code, tt.want)
		}
		if tt.want == http.StatusOK && (rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff") {
			t.Errorf("headers = %v", rec.Header())
		}
	}
}
