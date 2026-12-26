package visitor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// isOther asks Windows. As a service CrayonKat never has the account of the
// person at the PC, and the check would lock out everyone.
func isOther(client, server netip.AddrPort) (bool, error) {
	me, err := myDesktop()
	if err != nil || me == background {
		return false, err
	}
	return theirs(thisPC{}, me, client, server)
}

var myDesktop = sync.OnceValues(func() (uint32, error) {
	var id uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &id); err != nil {
		return 0, fmt.Errorf("find my desktop: %w", err)
	}
	return id, nil
})

type thisPC struct{}

// process looks up the connection in Windows' list. Both ends are on this PC,
// so it's in there twice. The browser's side has the client's address first.
func (thisPC) process(client, server netip.AddrPort) (uint32, error) {
	const connections = 4 // TCP_TABLE_OWNER_PID_CONNECTIONS
	family, row := uintptr(windows.AF_INET), readRow4
	size := rowSize4
	if client.Addr().Is6() {
		family, row, size = windows.AF_INET6, readRow6, rowSize6
	}
	buf := make([]byte, 32<<10)
	// It can grow in between. More than half as much again each time, so nobody
	// can open connections fast enough to keep it from fitting.
	for range 5 {
		n := uint32(len(buf))
		code, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, family, connections, 0)
		switch err := windows.Errno(code); err {
		case 0:
			rows := buf[4:]
			for range binary.LittleEndian.Uint32(buf) {
				if len(rows) < size {
					return 0, errors.New("list the connections: it's cut off")
				}
				if from, to, pid := row(rows); from == client && to == server {
					return pid, nil
				}
				rows = rows[size:]
			}
			return 0, nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			buf = make([]byte, n+n/2+8<<10)
		default:
			return 0, fmt.Errorf("list the connections: %w", err)
		}
	}
	return 0, errors.New("list the connections: it keeps growing")
}

const (
	rowSize4 = 24 // MIB_TCPROW_OWNER_PID
	rowSize6 = 56 // MIB_TCP6ROW_OWNER_PID
)

// Ports are in network order, in the first two of their four bytes.

func readRow4(b []byte) (local, remote netip.AddrPort, pid uint32) {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:])), binary.BigEndian.Uint16(b[8:])),
		netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[12:])), binary.BigEndian.Uint16(b[16:])),
		binary.LittleEndian.Uint32(b[20:])
}

func readRow6(b []byte) (local, remote netip.AddrPort, pid uint32) {
	return netip.AddrPortFrom(netip.AddrFrom16([16]byte(b)), binary.BigEndian.Uint16(b[20:])),
		netip.AddrPortFrom(netip.AddrFrom16([16]byte(b[24:])), binary.BigEndian.Uint16(b[44:])),
		binary.LittleEndian.Uint32(b[52:])
}

func (thisPC) account(pid uint32) account {
	if pid == 4 {
		return kernel
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return hidden
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return hidden
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return hidden
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	switch sid := user.User.Sid; {
	case err != nil:
		return hidden
	case sid.Equals(me.User.Sid):
		return mine
	case sid.IsWellKnown(windows.WinLocalSystemSid), sid.IsWellKnown(windows.WinLocalServiceSid), sid.IsWellKnown(windows.WinNetworkServiceSid):
		return builtIn
	}
	return other
}

// desktopOf reads the list of all processes. ProcessIdToSessionId would be
// simpler, but it doesn't tell for the processes of other accounts.
func (thisPC) desktopOf(pid uint32) (uint32, bool, error) {
	buf := make([]uint64, 128<<10) // 1 MB. The list has to start at a multiple of 8.
	for range 5 {
		var n uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)*8), &n)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			buf = make([]uint64, n/8+n/16+8<<10)
			continue
		}
		if err != nil {
			return 0, false, fmt.Errorf("list the processes: %w", err)
		}
		for at := unsafe.Pointer(&buf[0]); ; {
			p := (*windows.SYSTEM_PROCESS_INFORMATION)(at)
			if uint32(p.UniqueProcessID) == pid {
				return p.SessionID, true, nil
			}
			if p.NextEntryOffset == 0 {
				return 0, false, nil
			}
			at = unsafe.Add(at, p.NextEntryOffset)
		}
	}
	return 0, false, errors.New("list the processes: it keeps growing")
}

// isWindows asks for the path by number, because the programs of other accounts
// can't be opened.
func (thisPC) isWindows(pid uint32) (bool, error) {
	folder, err := windowsFolder()
	if err != nil {
		return false, err
	}
	path := make([]uint16, windows.MAX_LONG_PATH)
	ask := struct { // SYSTEM_PROCESS_ID_INFORMATION
		pid  uintptr
		path windows.NTUnicodeString
	}{uintptr(pid), windows.NTUnicodeString{MaximumLength: uint16(len(path)*2 - 2), Buffer: &path[0]}}
	err = windows.NtQuerySystemInformation(windows.SystemProcessIdInformation, unsafe.Pointer(&ask), uint32(unsafe.Sizeof(ask)), nil)
	if errors.Is(err, windows.STATUS_INVALID_CID) {
		return true, nil // It quit just now, so it's nobody to trust.
	}
	if err != nil {
		return false, fmt.Errorf("find the program: %w", err)
	}
	program := ask.path.String()
	return len(program) > len(folder) && strings.EqualFold(program[:len(folder)], folder), nil
}

// windowsFolder is C:\Windows\ the way Windows itself writes it, like
// \Device\HarddiskVolume3\Windows\.
var windowsFolder = sync.OnceValues(func() (string, error) {
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return "", fmt.Errorf("find the Windows folder: %w", err)
	}
	drive, err := windows.UTF16PtrFromString(dir[:2])
	if err != nil {
		return "", err
	}
	var disk [windows.MAX_PATH]uint16
	if _, err := windows.QueryDosDevice(drive, &disk[0], uint32(len(disk))); err != nil {
		return "", fmt.Errorf("find the disk of the Windows folder: %w", err)
	}
	return windows.UTF16ToString(disk[:]) + dir[2:] + "\\", nil
})

func (thisPC) isService(pid uint32) (bool, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return false, fmt.Errorf("open the list of services: %w", err)
	}
	defer windows.CloseServiceHandle(m)
	buf := make([]uint64, 32<<10) // 256 KB, the most Windows gives at once.
	var next uint32
	for {
		var missing, count uint32
		err := windows.EnumServicesStatusEx(m, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_ACTIVE,
			(*byte)(unsafe.Pointer(&buf[0])), uint32(len(buf)*8), &missing, &count, &next, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			return false, fmt.Errorf("list the services: %w", err)
		}
		for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), count) {
			if s.ServiceStatusProcess.ProcessId == pid {
				return true, nil
			}
		}
		if err == nil || count == 0 {
			return false, nil
		}
	}
}
