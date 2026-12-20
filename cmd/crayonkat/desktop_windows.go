package main

import (
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
)

// Load system files only from the Windows folder. Windows looks next to the
// program first, and that's often the Downloads folder, where any website can
// put a file with the right name.
func init() {
	_ = windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
}

// startedHow finds out who started CrayonKat. The downloads are built as a
// desktop program, which never gets a console of its own. So when it was
// started from a terminal, this connects it to that one, or nobody would see
// what -version prints.
func startedHow() start {
	s := start{leaveTerminal: func() {}}
	var ids [2]uint32
	n, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	if n > 0 {
		// Built with plain "go build". Alone in the console means that Windows
		// opened it just for a double-click.
		s.window = n == 1
		s.terminal = n > 1
		return s
	}
	s.window = true
	// What goes into a file or another program works without a console.
	out, errs := usable(os.Stdout), usable(os.Stderr)
	if out && errs {
		s.terminal = true
		return s
	}
	const parent = ^uintptr(0) // ATTACH_PARENT_PROCESS
	if ok, _, _ := kernel32.NewProc("AttachConsole").Call(parent); ok == 0 {
		return s
	}
	free := func() { _, _, _ = kernel32.NewProc("FreeConsole").Call() }
	console, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		free()
		return s
	}
	if !out {
		os.Stdout = console
	}
	if !errs {
		os.Stderr = console
	}
	s.terminal = true
	s.leaveTerminal = free
	return s
}

// usable says if something reads what's written to f.
func usable(f *os.File) bool {
	t, err := windows.GetFileType(windows.Handle(f.Fd()))
	return err == nil && t != windows.FILE_TYPE_UNKNOWN
}

// openBrowser opens url in the usual browser.
func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// showError is for an error that nobody would see in a terminal.
func showError(err error) {
	message("CrayonKat can't start.\n\n"+err.Error(), windows.MB_ICONERROR)
}

// message shows a small box and waits until it's closed.
func message(text string, icon uint32) {
	t, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _ = windows.MessageBox(0, t, windows.StringToUTF16Ptr(windowTitle), icon|windows.MB_SETFOREGROUND)
}
