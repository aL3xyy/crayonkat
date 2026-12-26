package files

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Windows doesn't replace a file that another program has open, like an
// antivirus that looks at it. That's over in a moment, so nobody should have to
// save again because of it.
func TestReplaceBlocked(t *testing.T) {
	for _, tt := range []struct {
		name  string
		until time.Duration // when the other program lets go, 0 for never
		want  string
	}{
		{"for a moment", 300 * time.Millisecond, "new"},
		{"all the time", 0, "old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.until == 0 && runtime.GOOS != "windows" {
				t.Skip("only Windows refuses this")
			}
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			other, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if tt.until > 0 {
				time.AfterFunc(tt.until, func() { other.Close() })
			}
			err = Replace(path, []byte("new"))
			other.Close()
			if (err == nil) != (tt.want == "new") {
				t.Errorf("Replace = %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != tt.want {
				t.Errorf("the file has %q, %v, want %q", got, err, tt.want)
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 1 {
				t.Errorf("%d files in the folder, %v, want only the settings", len(left), err)
			}
		})
	}
}
