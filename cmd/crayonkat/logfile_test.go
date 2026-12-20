package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crayonkat.log")
	old := filepath.Join(filepath.Dir(path), "crayonkat.old.log")
	want := func(file, text string) {
		t.Helper()
		got, err := os.ReadFile(file)
		if err != nil || string(got) != text {
			t.Errorf("%s = %q, %v, want %q", filepath.Base(file), got, err, text)
		}
	}
	write := func(l *logFile, lines ...string) {
		t.Helper()
		for _, s := range lines {
			if _, err := l.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
		}
	}

	l, err := openLog(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	write(l, "one\n", "two\n")
	l.Close()

	// A restart goes on in the same file and knows how full it is.
	l, err = openLog(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	write(l, "3\n")
	want(path, "one\ntwo\n3\n")
	write(l, "four\n")
	want(path, "four\n")
	want(old, "one\ntwo\n3\n")

	// The next full one replaces it. A line over the limit still goes in whole.
	write(l, "a very long line\n", "5\n")
	want(path, "5\n")
	want(old, "a very long line\n")

	l.Close()
}
