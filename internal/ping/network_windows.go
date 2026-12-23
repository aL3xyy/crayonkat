package ping

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Network List Manager is where Windows keeps the names of networks. For WiFi
// that's the name of the WiFi, with a number behind it if two have the same one.
// The WiFi functions of Windows have it too, but want the location permission.
var (
	listManager   = windows.GUID{Data1: 0xDCB00C01, Data2: 0x570F, Data3: 0x4A9B, Data4: [8]byte{0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}}
	iListManager  = windows.GUID{Data1: 0xDCB00000, Data2: 0x570F, Data3: 0x4A9B, Data4: [8]byte{0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}}
	coCreate      = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	sysFreeString = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysFreeString")
)

// object is one of COM's. Its functions are called by their place in a table.
type object struct{ functions *[16]uintptr }

const (
	release        = 2
	getConnections = 9 // Of the manager.
	next           = 8 // Of the list of connections.
	getNetwork     = 7 // Of a connection.
	getAdapterID   = 12
	getName        = 7 // Of a network.
)

// call runs one of them. The pointers in args are only numbers to Go, and without
// the next line it could move what they point to while Windows writes there.
//
//go:uintptrescapes
func (o *object) call(function int, args ...uintptr) bool {
	code, _, _ := syscall.SyscallN(o.functions[function], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return code == 0
}

// networkName is what Windows calls the network that an adapter is in, "" if it
// can't tell.
func networkName(adapter windows.GUID) string {
	runtime.LockOSThread() // COM is set up for each thread.
	defer runtime.UnlockOSThread()
	// 1 means that it was set up already, and that counts too.
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return ""
	}
	defer windows.CoUninitialize()
	const inProcess, local = 1, 4
	var manager, list *object
	if code, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&listManager)), 0, inProcess|local, uintptr(unsafe.Pointer(&iListManager)), uintptr(unsafe.Pointer(&manager))); code != 0 || manager == nil {
		return ""
	}
	defer manager.call(release)
	if !manager.call(getConnections, uintptr(unsafe.Pointer(&list))) || list == nil {
		return ""
	}
	defer list.call(release)
	for {
		var connection *object
		var got uint32
		if !list.call(next, 1, uintptr(unsafe.Pointer(&connection)), uintptr(unsafe.Pointer(&got))) || connection == nil {
			return ""
		}
		name, ok := nameFor(connection, adapter)
		connection.call(release)
		if ok {
			return name
		}
	}
}

func nameFor(connection *object, adapter windows.GUID) (string, bool) {
	var id windows.GUID
	if !connection.call(getAdapterID, uintptr(unsafe.Pointer(&id))) || id != adapter {
		return "", false
	}
	var network *object
	if !connection.call(getNetwork, uintptr(unsafe.Pointer(&network))) || network == nil {
		return "", true
	}
	defer network.call(release)
	var text *uint16
	if !network.call(getName, uintptr(unsafe.Pointer(&text))) || text == nil {
		return "", true
	}
	defer sysFreeString.Call(uintptr(unsafe.Pointer(text)))
	return windows.UTF16PtrToString(text), true
}
