package main

import (
	"strings"

	"github.com/aL3xyy/crayonkat/internal/update"
)

// appGUID is the id the Windows setup (installer/crayonkat.iss) gives
// CrayonKat. Its entry in Settings > Apps is under
// HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\{appGUID}_is1.
const appGUID = "23CDDD31-FC5A-4BC3-8B5E-89CFD451315E"

// appsEntryVersion says which version Settings > Apps should show. The setup
// writes it once, and a one-click update later swaps the program without the
// setup, so the entry would keep the old number. Only a release running from
// the folder the setup installed to may change it: a plain download in
// Downloads is another copy, and its version says nothing about the
// installed one.
func appsEntryVersion(installLocation, exeDir, version string) (string, bool) {
	if installLocation == "" || !update.IsRelease(version) {
		return "", false
	}
	// The setup writes the folder with a \ at the end, os.Executable without.
	trim := func(p string) string { return strings.TrimRight(p, `\/`) }
	if !strings.EqualFold(trim(installLocation), trim(exeDir)) {
		return "", false
	}
	return strings.TrimPrefix(version, "v"), true
}
