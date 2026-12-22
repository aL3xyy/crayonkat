// Package wintun has the driver for network adapters that programs make, for
// Net Fusion and the tunnel.
package wintun

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// driver is WireGuard's network adapter for programs, version 0.14.1 from
// wintun.net, as it came. Windows checks its signature.
//
//go:embed wintun.dll
var driver []byte

// driverSum is the one of the file above, so a changed one doesn't get in.
const driverSum = "e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce"

// Load writes the driver where only admins can change it, loads it from there
// and returns that folder. Next to CrayonKat.exe, any program could swap it for
// its own and would get admin rights with the next start.
func Load() (folder string, err error) {
	if sum := fmt.Sprintf("%x", sha256.Sum256(driver)); sum != driverSum {
		return "", errors.New("the driver in this program was changed")
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	folder = filepath.Join(programs, "CrayonKat Net Fusion") // Its name since v0.4.0.
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(folder, "wintun.dll")
	if have, err := os.ReadFile(path); err != nil || !bytes.Equal(have, driver) {
		if err := os.WriteFile(path, driver, 0o644); err != nil {
			return "", err
		}
	}
	// The library asks for "wintun.dll" later and gets the one that's loaded.
	_, err = windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	return folder, err
}
