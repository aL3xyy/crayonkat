package tun

import "testing"

// Windows' programs must work without the user's own settings, and must not be found through them.
func TestRunIgnoresTheUsersSettings(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PATHEXT", ".TXT")
	t.Setenv("SystemRoot", t.TempDir())
	if err := run("netsh", "interface", "ipv4", "show", "interfaces"); err != nil {
		t.Error(err)
	}
	if err := run("route", "print", "-4"); err != nil {
		t.Error(err)
	}
}
