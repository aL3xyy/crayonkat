package visitor

import (
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The test starts itself as the visitor.
func TestMain(m *testing.M) {
	if addr := os.Getenv("VISIT"); addr != "" {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			os.Exit(1)
		}
		_, _ = io.Copy(io.Discard, os.Stdin) // Until the test is done.
		_ = c.Close()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func ends(c net.Conn) (client, server netip.AddrPort) {
	return plain(c.RemoteAddr().(*net.TCPAddr)), plain(c.LocalAddr().(*net.TCPAddr))
}

func TestAnotherProgram(t *testing.T) {
	ln := listen(t)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "VISIT="+ln.Addr().String())
	quit, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	in, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	client, server := ends(in)

	pid, err := thisPC{}.process(client, server)
	if err != nil || pid != uint32(cmd.Process.Pid) {
		t.Errorf("process = %d, %v, want %d", pid, err, cmd.Process.Pid)
	}
	if got := (thisPC{}).account(pid); got != mine {
		t.Errorf("account = %v, want mine", got)
	}
	me, err := myDesktop()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok, err := (thisPC{}).desktopOf(pid); got != me || !ok || err != nil {
		t.Errorf("desktop = %d, %v, %v, want %d", got, ok, err, me)
	}

	quit.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := (thisPC{}).desktopOf(pid); ok || err != nil {
		t.Errorf("after it quit: still has a desktop, %v", err)
	}
}

// Some browsers use an IPv6 socket for everything, also for 127.0.0.1.
func TestIPv6SocketToIPv4(t *testing.T) {
	ln := listen(t)
	s, err := windows.Socket(windows.AF_INET6, windows.SOCK_STREAM, windows.IPPROTO_TCP)
	if err != nil {
		t.Skip("no IPv6 here:", err)
	}
	defer windows.Closesocket(s)
	if err := windows.SetsockoptInt(s, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 0); err != nil {
		t.Fatal(err)
	}
	to := &windows.SockaddrInet6{Port: ln.Addr().(*net.TCPAddr).Port, Addr: netip.MustParseAddr("::ffff:127.0.0.1").As16()}
	if err := windows.Connect(s, to); err != nil {
		t.Fatal(err)
	}
	in, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if pid, err := (thisPC{}).process(ends(in)); err != nil || pid != windows.GetCurrentProcessId() {
		t.Errorf("process = %d, %v, want this test", pid, err)
	}
}

func TestServices(t *testing.T) {
	if got := (thisPC{}).account(4); got != kernel {
		t.Errorf("Windows' own account = %v", got)
	}
	if is, err := (thisPC{}).isService(windows.GetCurrentProcessId()); is || err != nil {
		t.Errorf("the test is a service: %v, %v", is, err)
	}
	// One that runs on every Windows.
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseServiceHandle(m)
	s, err := windows.OpenService(m, windows.StringToUTF16Ptr("RpcSs"), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS_PROCESS
	var n uint32
	if err := windows.QueryServiceStatusEx(s, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &n); err != nil {
		t.Fatal(err)
	}
	if is, err := (thisPC{}).isService(st.ProcessId); !is || err != nil {
		t.Errorf("RpcSs is no service: %v, %v", is, err)
	}
	if is, err := (thisPC{}).isWindows(st.ProcessId); !is || err != nil {
		t.Errorf("RpcSs is no part of Windows: %v, %v", is, err)
	}
	if is, err := (thisPC{}).isWindows(windows.GetCurrentProcessId()); is || err != nil {
		t.Errorf("the test is a part of Windows: %v, %v", is, err)
	}
	if d, ok, err := (thisPC{}).desktopOf(st.ProcessId); d != background || !ok || err != nil {
		t.Errorf("RpcSs runs on %d, %v, %v", d, ok, err)
	}
}
