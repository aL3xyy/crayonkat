package main

import (
	"os"
	"runtime/debug"
	"strings"
	"sync"
)

// logLimit is how big the log file gets before a new one starts. One older
// file is kept, so the log never takes more than twice this.
const logLimit = 5 << 20

// logFile is where the log goes when there's no terminal to read it in.
type logFile struct {
	path  string
	limit int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

func openLog(path string, limit int64) (*logFile, error) {
	l := &logFile{path: path, limit: limit}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *logFile) open() error {
	// Only for the owner: the names and reasons in it are private.
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, info.Size()
	// Go prints a crash to stderr, which nobody sees without a terminal.
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	return nil
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(p)) > l.limit {
		if err := l.startNew(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// startNew puts the full file aside, over the one from last time.
func (l *logFile) startNew() error {
	l.close() // Windows can't rename an open file.
	renamed := os.Rename(l.path, strings.TrimSuffix(l.path, ".log")+".old.log")
	if err := l.open(); err != nil {
		return err
	}
	if renamed != nil {
		// Another program has it open. Keep writing, and try again when as
		// much has been added, not at every line.
		l.size = 0
	}
	return nil
}

func (l *logFile) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.close()
}

func (l *logFile) close() {
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{}) // It has the file open too.
	_ = l.f.Close()
}
