package game

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// programNames reads the list the Task Manager shows too. It only has names
// and numbers, and needs no access to the programs.
func programNames() ([]string, error) {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("list programs: %w", err)
	}
	defer func() { _ = windows.CloseHandle(list) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var names []string
	for err = windows.Process32First(list, &entry); err == nil; err = windows.Process32Next(list, &entry) {
		names = append(names, windows.UTF16ToString(entry.ExeFile[:]))
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("list programs: %w", err)
	}
	return names, nil
}
