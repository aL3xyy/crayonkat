package main

import (
	"os"
	"strings"
	"testing"
)

func TestAppsEntryVersion(t *testing.T) {
	const installed = `C:\Users\kat\AppData\Local\Programs\CrayonKat\`
	tests := []struct {
		name     string
		location string // what the setup wrote as InstallLocation
		exeDir   string // where the running program is
		version  string
		want     string
		write    bool
	}{
		{"installed copy after an update", installed, `C:\Users\kat\AppData\Local\Programs\CrayonKat`, "v0.4.1", "0.4.1", true},
		{"case doesn't matter on Windows", installed, `c:\users\kat\appdata\local\programs\crayonkat`, "v0.4.1", "0.4.1", true},
		// The plain download in Downloads must not change the installed copy's entry.
		{"a copy somewhere else", installed, `C:\Users\kat\Downloads`, "v0.4.1", "", false},
		{"no setup ever ran", "", `C:\Users\kat\Downloads`, "v0.4.1", "", false},
		// A build between tags isn't a version anyone installed.
		{"dev build", installed, `C:\Users\kat\AppData\Local\Programs\CrayonKat`, "v0.4.2-0.20261222110000-abcdef123456", "", false},
		{"dirty build", installed, `C:\Users\kat\AppData\Local\Programs\CrayonKat`, "v0.4.1+dirty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, write := appsEntryVersion(tt.location, tt.exeDir, tt.version)
			if got != tt.want || write != tt.write {
				t.Errorf("got %q, %v, want %q, %v", got, write, tt.want, tt.write)
			}
		})
	}
}

// The setup and the program find the same Settings > Apps entry by this id.
// If one is changed without the other, updates quietly stop fixing the version.
func TestSetupHasTheSameAppID(t *testing.T) {
	iss, err := os.ReadFile("../../installer/crayonkat.iss")
	if err != nil {
		t.Fatal(err)
	}
	want := `#define AppGUID "` + appGUID + `"`
	if !strings.Contains(string(iss), want) {
		t.Errorf("installer/crayonkat.iss has no line %s", want)
	}
}
