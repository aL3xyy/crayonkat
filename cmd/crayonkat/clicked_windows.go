package main

import (
	"syscall"
	"unsafe"
)

// doubleClicked says if this was started from the desktop and not from a
// terminal. Windows then opens a console just for it, and nobody else is
// using that one.
func doubleClicked() bool {
	var ids [2]uint32
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList").
		Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}
