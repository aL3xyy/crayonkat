//go:build !windows

package main

import (
	"context"
	"errors"

	"github.com/aL3xyy/crayonkat/internal/status"
)

// The window is only for Windows. Elsewhere CrayonKat is started from a
// terminal or by a service manager, and the browser shows its pages.

func startedHow() start { return start{terminal: true, leaveTerminal: func() {}} }

func hasWindow() bool { return false }

func openWindow(context.Context, string, string, func(), *background, func(), *status.Quick) error {
	return errors.New("the window only works on Windows")
}

func showRunning(string) error { return nil }

func showError(error) {}

// The setup, and Settings > Apps, are Windows only.

func markRunning() {}

func fixAppsEntry(string) {}
