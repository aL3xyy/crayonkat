//go:build !windows

package main

// doubleClicked is only for Windows, where most people start programs from
// the desktop.
func doubleClicked() bool { return false }
