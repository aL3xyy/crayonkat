// Package history keeps check results in a SQLite file, so they survive a
// restart.
package history

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// migrations holds one SQL file per version of the tables, in order. A file
// that was released never changes: databases out there already ran it. New
// changes go in a new file.
//
//go:embed migrations/*.sql
var migrations embed.FS

// lockTimeout is how long to wait while another process holds the file.
const lockTimeout = 5 * time.Second

// DB is an open history file.
type DB struct {
	sql  *sql.DB
	path string
}

// Open opens the history file at path, creates it if it's missing, and
// upgrades its tables to this version. A damaged file or one from a newer
// CrayonKat is an error, and the file is left as it was.
func Open(ctx context.Context, path string) (*DB, error) {
	db, err := open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("open history %s: %w", path, err)
	}
	return &DB{sql: db, path: path}, nil
}

// Damaged says if err is about a file that isn't a database, or not a whole one
// anymore.
func Damaged(err error) bool {
	return isCode(err, sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT)
}

// NoRoom says if err is about a disk that's full, or can't be read or written.
// SQLite can't always tell which: on a full disk, its helper file already fails
// with a plain I/O error.
func NoRoom(err error) bool {
	return isCode(err, sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR)
}

// CantOpen says if err is about a file that can't be opened, or made. SQLite
// needs some more next to the history.
func CantOpen(err error) bool { return isCode(err, sqlite3.SQLITE_CANTOPEN) }

func isCode(err error, kinds ...int) bool {
	var e interface {
		error
		Code() int
	}
	return errors.As(err, &e) && slices.Contains(kinds, e.Code()&0xff) // The low byte is the kind of error.
}

// ErrNewer is about a file that a newer version of CrayonKat has changed.
var ErrNewer = errors.New("it was made by a newer version of CrayonKat")

// Path is where the file is.
func (d *DB) Path() string { return d.path }

// Close closes the file.
func (d *DB) Close() error { return d.sql.Close() }

func open(ctx context.Context, path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// SQLite would create the file readable by everyone, and targets can hold
	// passwords. Its -wal and -shm files copy the mode of this one. Windows
	// ignores the mode and uses the folder's permissions.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	files, err := fs.Sub(migrations, "migrations")
	if err == nil {
		err = migrate(ctx, db, files)
	}
	if err == nil {
		// Last, so a file that's refused isn't touched.
		err = useWAL(ctx, db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// useWAL switches the file to WAL mode, which lets pages read while results
// are being saved. The file remembers it, so this only does something once.
//
// The switch needs the file to itself, and SQLite doesn't apply the busy
// timeout to it: with another process in the file it fails right away. So the
// waiting happens here.
func useWAL(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()
	for {
		_, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL")
		var sqlErr *sqlite.Error
		// The low byte is the kind of error, the rest is detail.
		if !errors.As(err, &sqlErr) || sqlErr.Code()&0xff != sqlite3.SQLITE_BUSY {
			return err
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return fmt.Errorf("wait for another process: %w", err)
		}
	}
}

// dsn builds the address the driver opens. The settings are part of it
// because SQLite keeps most of them per connection, and database/sql opens
// new connections whenever it likes.
func dsn(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/data becomes file:///C:/data.
	}
	settings := url.Values{
		"_pragma": {
			// Wait for a lock instead of failing at once.
			fmt.Sprintf("busy_timeout(%d)", lockTimeout.Milliseconds()),
			"synchronous(NORMAL)", // With WAL, a power cut can lose the last saves, never the file.
			"foreign_keys(1)",     // Off by default in SQLite.
		},
		// Transactions take the write lock when they begin, so what they read
		// first is still true when they write.
		"_txlock": {"immediate"},
	}
	// A URL, so a # or % in a folder name isn't read as something else.
	u := url.URL{Scheme: "file", Path: path, RawQuery: settings.Encode()}
	return u.String()
}

// migrate runs the files that db hasn't seen yet. SQLite keeps a number for
// this in the file itself, user_version, which is how many have run.
//
// It's all one transaction. A crash or an error halfway leaves the old tables
// and the old version, and a second process waits its turn and then finds
// nothing left to do.
func migrate(ctx context.Context, db *sql.DB, files fs.FS) error {
	names, err := fs.Glob(files, "*.sql") // Sorted by name.
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Does nothing after Commit.

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(names) {
		return fmt.Errorf("%w (file version %d, this one knows up to %d)", ErrNewer, version, len(names))
	}
	for _, name := range names[version:] {
		script, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(script)); err != nil {
			return fmt.Errorf("upgrade with %s: %w", name, err)
		}
	}
	// PRAGMA takes no ? parameters, and len(names) is a plain number.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(names))); err != nil {
		return err
	}
	return tx.Commit()
}
