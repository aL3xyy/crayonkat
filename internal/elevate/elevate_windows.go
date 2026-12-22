package elevate

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Run starts exe after Windows asked. It returns when that's answered.
func Run(exe, args string) error {
	folder, err := windows.GetSystemDirectory() // Not ours: Windows looks for DLLs there too.
	if err != nil {
		return err
	}
	var p [4]*uint16
	for i, s := range []string{"runas", exe, args, folder} {
		if p[i], err = windows.UTF16PtrFromString(s); err != nil {
			return err
		}
	}
	err = windows.ShellExecute(0, p[0], p[1], p[2], p[3], windows.SW_HIDE)
	if errors.Is(err, windows.ERROR_CANCELLED) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return ErrDeclined
	}
	return err
}
