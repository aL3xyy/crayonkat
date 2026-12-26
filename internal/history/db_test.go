package history

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestOpenKeepsDataAcrossRestarts(t *testing.T) {
	// Characters that mean something in a URL, so the path has to be escaped
	// on its way to SQLite.
	path := filepath.Join(t.TempDir(), "my data #1 %41.db")

	db := openDB(t, path)
	if _, err := db.sql.Exec(`INSERT INTO monitors (name, target) VALUES ('shop', 'https://example.com')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// A path that's read wrong makes a second file with a shorter name, and
	// the data quietly goes there.
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != filepath.Base(path) {
		t.Errorf("files = %v, want only %q", files, filepath.Base(path))
	}

	var name string
	if err := openDB(t, path).sql.QueryRow(`SELECT name FROM monitors`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "shop" {
		t.Errorf("name = %q, want %q", name, "shop")
	}
}

func TestOpenMakesPrivateFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	path := filepath.Join(t.TempDir(), "history.db")
	db := openDB(t, path)
	// The -wal file holds the newest rows, so it has to be private too. It
	// only exists once something was written.
	if _, err := db.sql.Exec(`INSERT INTO monitors (name, target) VALUES ('shop', 'https://example.com')`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %o, want 600", filepath.Base(p), got)
		}
	}
}

// SQLite forgets most settings when a connection closes, so each connection
// in the pool has to get them, not only the first.
func TestEveryConnectionIsSetUp(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	for range 2 {
		conn, err := db.sql.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close() // Held until the end, so the next one is a new connection.
		for pragma, want := range map[string]string{
			"journal_mode": "wal",
			"synchronous":  "1", // NORMAL
			"foreign_keys": "1",
			"busy_timeout": "5000",
		} {
			var got string
			if err := conn.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s = %s, want %s", pragma, got, want)
			}
		}
	}
}

func TestOpenRefuses(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, path string)
		wantErr string
	}{
		{"a database from a newer version", func(t *testing.T, path string) {
			// Made without any of Open's settings: a plain file isn't in WAL
			// mode, so this also shows that Open doesn't switch it before
			// refusing it.
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`CREATE TABLE future (x INTEGER); PRAGMA user_version = 999`); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
		}, "newer version of CrayonKat"},
		{"a file that isn't a database", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "not a database"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			tt.setup(t, path)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			db, err := Open(t.Context(), path)
			if err == nil {
				db.Close()
				t.Fatal("Open worked, want an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), path) {
				t.Errorf("error = %q, want it to mention %q and the path", err, tt.wantErr)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Error("the refused file was changed")
			}
		})
	}
}

// A restart can overlap with the old process, so two can open a new file at
// the same moment. Only one of them may create the tables.
func TestOpenAtTheSameTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	errs := make(chan error)
	const n = 40 // With 8, a real bug only showed up now and then.
	for range n {
		go func() {
			db, err := Open(t.Context(), path)
			if err == nil {
				err = db.Close()
			}
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestChecksNeedAMonitor(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	const insert = `INSERT INTO checks (monitor_id, at, status, reason, status_code, latency_us) VALUES (1, 1, 'UP', '', 200, 1)`
	if _, err := db.sql.Exec(insert); err == nil {
		t.Error("saved a check for a monitor that doesn't exist")
	}
	if _, err := db.sql.Exec(`INSERT INTO monitors (id, name, target) VALUES (1, 'shop', 'https://example.com')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(insert); err != nil {
		t.Errorf("save a check: %v", err)
	}
}

func TestOpenMissingFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope", "history.db")
	db, err := Open(t.Context(), path)
	if err == nil {
		db.Close()
		t.Fatal("Open worked, want an error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error = %q, want it to mention the path", err)
	}
}

func TestMigrate(t *testing.T) {
	first := fstest.MapFS{"001_a.sql": {Data: []byte(`CREATE TABLE a (x INTEGER); INSERT INTO a VALUES (7);`)}}
	both := fstest.MapFS{
		"001_a.sql": first["001_a.sql"],
		"002_b.sql": {Data: []byte(`ALTER TABLE a ADD COLUMN y INTEGER NOT NULL DEFAULT 1;`)},
	}
	broken := fstest.MapFS{
		"001_a.sql": first["001_a.sql"],
		"002_b.sql": {Data: []byte(`INSERT INTO a VALUES (8); INSERT INTO missing VALUES (1);`)},
	}

	t.Run("an older database is upgraded and keeps its rows", func(t *testing.T) {
		db := rawDB(t)
		mustMigrate(t, db, first)
		mustMigrate(t, db, both)
		mustMigrate(t, db, both) // Nothing left to do the second time.
		if got := queryInt(t, db, `SELECT x + y FROM a`); got != 8 {
			t.Errorf("x + y = %d, want 8", got)
		}
		if got := queryInt(t, db, `PRAGMA user_version`); got != 2 {
			t.Errorf("version = %d, want 2", got)
		}
	})

	t.Run("a failed upgrade changes nothing", func(t *testing.T) {
		db := rawDB(t)
		mustMigrate(t, db, first)
		if err := migrate(t.Context(), db, broken); err == nil {
			t.Fatal("migrate worked, want an error")
		}
		if got := queryInt(t, db, `SELECT count(*) FROM a`); got != 1 {
			t.Errorf("rows = %d, want 1", got)
		}
		if got := queryInt(t, db, `PRAGMA user_version`); got != 1 {
			t.Errorf("version = %d, want 1", got)
		}
	})
}

// openDB opens a history database that's closed when the test ends.
func openDB(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// rawDB is an empty SQLite database without CrayonKat's tables.
func rawDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "raw.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustMigrate(t *testing.T, db *sql.DB, files fs.FS) {
	t.Helper()
	if err := migrate(t.Context(), db, files); err != nil {
		t.Fatal(err)
	}
}

func queryInt(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type codeError int

func (codeError) Error() string { return "from SQLite" }
func (e codeError) Code() int   { return int(e) }

func TestKindsOfErrors(t *testing.T) {
	for _, tt := range []struct {
		name                      string
		code                      int
		damaged, noRoom, cantOpen bool
	}{
		{"SQLITE_FULL", 13, false, true, false},
		{"SQLITE_IOERR", 10, false, true, false},
		// What a disk that's really full gives.
		{"SQLITE_IOERR_WRITE", 10 | 3<<8, false, true, false},
		{"SQLITE_IOERR_SHMSIZE", 10 | 19<<8, false, true, false},
		{"SQLITE_CORRUPT", 11, true, false, false},
		{"SQLITE_NOTADB", 26, true, false, false},
		{"SQLITE_CANTOPEN", 14, false, false, true},
		{"SQLITE_BUSY", 5, false, false, false},
	} {
		err := fmt.Errorf("open: %w", codeError(tt.code))
		if Damaged(err) != tt.damaged || NoRoom(err) != tt.noRoom || CantOpen(err) != tt.cantOpen {
			t.Errorf("%s: damaged %v, no room %v, can't open %v", tt.name, Damaged(err), NoRoom(err), CantOpen(err))
		}
	}
}
