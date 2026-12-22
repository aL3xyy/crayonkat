package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// runningMutex is the name the setup and the uninstaller look for (AppMutex
// in installer/crayonkat.iss). While it exists they ask to close CrayonKat
// first, so they never replace or delete files it has open.
const runningMutex = "CrayonKat"

// markRunning creates that name. Windows removes it when the program ends,
// also after a crash, so there's nothing to clean up. It's only a sign for
// the setup: the port stays the lock between two CrayonKats.
func markRunning() {
	name, err := windows.UTF16PtrFromString(runningMutex)
	if err != nil {
		return
	}
	// A copy that's still stopping during an update may have it too. Then
	// Windows hands out the same one, which is fine.
	if _, err := windows.CreateMutex(nil, false, name); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		slog.Warn("the setup won't see that CrayonKat runs", "err", err)
	}
}

// fixAppsEntry puts this version into Settings > Apps, if this is the copy
// the setup installed. Nothing here may stop CrayonKat: it's a number in a
// list, so a failure is only logged.
func fixAppsEntry(version string) {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Uninstall\{`+appGUID+`}_is1`,
		registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return // Never installed with the setup.
	}
	if err != nil {
		slog.Warn("read the Settings > Apps entry", "err", err)
		return
	}
	defer k.Close()
	location, _, err := k.GetStringValue("InstallLocation")
	if err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	want, ok := appsEntryVersion(location, filepath.Dir(exe), version)
	if !ok {
		return
	}
	if got, _, _ := k.GetStringValue("DisplayVersion"); got == want {
		return
	}
	if err := k.SetStringValue("DisplayVersion", want); err != nil {
		slog.Warn("write the version into Settings > Apps", "err", err)
	}
}
