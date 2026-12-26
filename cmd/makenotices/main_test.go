package main

import (
	"os"
	"strings"
	"testing"
)

// A new or updated dependency changes what has to be in the file.
func TestNoticesUpToDate(t *testing.T) {
	// Go doesn't see what go list reads, and would show an old result again
	// after a dependency changed. It does see the files that a test opens.
	for _, f := range []string{"../../go.mod", "../../go.sum"} {
		if _, err := os.ReadFile(f); err != nil {
			t.Fatal(err)
		}
	}
	want, err := notices("../..")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../THIRD_PARTY_NOTICES.txt")
	if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != string(want) {
		t.Errorf("THIRD_PARTY_NOTICES.txt is out of date (%v). Run: go generate .", err)
	}
	// One of each kind: a module, a file inside of one, and copied files.
	for _, s := range []string{"gvisor.dev/gvisor", "github.com/jchv/go-webview2/webviewloader/sdk", "Copyright (c) 2026 Rohit Mahto", "wintun.net/builds", "JetBrains Mono Project Authors", "HatScripts", "Lucide Icons and Contributors", "Dashboard Icons", "Copyright 2009 The Go Authors"} {
		if !strings.Contains(string(want), s) {
			t.Errorf("nothing about %q", s)
		}
	}
}
