package tun

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	wun "golang.zx2c4.com/wireguard/tun"

	"github.com/aL3xyy/crayonkat/internal/netmerge/logx"
	"github.com/aL3xyy/crayonkat/internal/netmerge/nics"
)

// Both callers already run elevated and have checked wintun.dll (platform.CheckDriver), so a failure
// here is Windows failing to set up the adapter (#99, #108).
const openHint = "Windows could not create the virtual adapter, a restart of the PC often helps"

// routes4 as `route` wants them: destination and mask.
var routes4win = [][2]string{{"0.0.0.0", "128.0.0.0"}, {"128.0.0.0", "128.0.0.0"}}

func init() {
	staleHook = restoreStrongHost
	prepareHook = ensureNetSetup
	wun.WintunTunnelType = "CrayonKat"
	// A fixed GUID keeps one Windows network profile instead of a new "Unidentified network" per run.
	if g, err := windows.GUIDFromString("{b1e2d6c4-5a3f-4d0e-9c71-6f2a8e4b7d15}"); err == nil {
		wun.WintunStaticRequestedGUID = &g
	}
}

// configure gives the new adapter its addresses, MTU and routes, and returns its index.
func configure(name string, mtu int, ip4 netip.Prefix) (int, error) {
	ifc, err := waitIface(name, 5*time.Second)
	if err != nil {
		return 0, err
	}
	idx := strconv.Itoa(ifc.Index)
	addr, mask := ip4.Addr().String(), net.IP(net.CIDRMask(ip4.Bits(), 32)).String()
	// By index: netsh can know the adapter a moment before it knows its name.
	setAddr := func() error {
		return run("netsh", "interface", "ipv4", "set", "address", "name="+idx, "source=static",
			"address="+addr, "mask="+mask, "store=active")
	}
	err = setAddr()
	// Windows now and then refuses or drops an address set the moment the adapter appears, and
	// without it nothing routed into the adapter can be sent (all traffic dies), so make sure it stuck.
	for try := 1; !hasAddr(ifc, addr); try++ {
		if try > 20 {
			if err == nil {
				err = fmt.Errorf("adapter %q did not keep its address %s", name, addr)
			}
			return ifc.Index, err
		}
		if try%4 == 0 {
			err = setAddr()
		}
		time.Sleep(250 * time.Millisecond)
	}
	// Before the capture routes: our pinned sockets must keep working the moment they exist.
	startStrongHost(ifc.Index)
	// Windows gives Wintun adapters an MTU of 65535. Match the stack's MTU, so Windows sizes TCP
	// segments to it and fragments bigger UDP datagrams instead of sending packets the stack drops.
	mtuArg := "mtu=" + strconv.Itoa(mtu)
	if e := run("netsh", "interface", "ipv4", "set", "subinterface", "interface="+idx, mtuArg, "store=active"); e != nil {
		logx.Printf("warning: could not set IPv4 MTU: %v\n", e)
	}
	for _, dst := range routes4win {
		if err = run("route", "add", dst[0], "mask", dst[1], "0.0.0.0", "metric", "1", "if", idx); err != nil {
			return ifc.Index, err
		}
	}
	// IPv6 is best-effort: if it can't be set up, IPv4 still works and IPv6 stays on its normal path.
	if e := run("netsh", "interface", "ipv6", "add", "address", "interface="+idx, "address="+tunIP6+"/64", "store=active"); e != nil {
		logx.Printf("warning: IPv6 not captured: %v\n", e)
	} else {
		if e := run("netsh", "interface", "ipv6", "set", "subinterface", "interface="+idx, mtuArg, "store=active"); e != nil {
			logx.Printf("warning: could not set IPv6 MTU: %v\n", e)
		}
		for _, p := range routes6 {
			if e := run("netsh", "interface", "ipv6", "add", "route", "prefix="+p, "interface="+idx, "metric=1", "store=active"); e != nil {
				logx.Printf("warning: IPv6 route %s: %v\n", p, e)
			}
		}
	}
	return ifc.Index, nil
}

func delRoutes(idx int) {
	defer stopStrongHost()
	for _, dst := range routes4win {
		run("route", "delete", dst[0], "mask", dst[1], "0.0.0.0", "if", strconv.Itoa(idx))
	}
	for _, p := range routes6 {
		run("netsh", "interface", "ipv6", "delete", "route", "prefix="+p, "interface="+strconv.Itoa(idx), "store=active")
	}
}

// run starts one of Windows' own programs, with nothing from the user's settings. Any program can
// change those without admin rights, and this one has them.
func run(name string, args ...string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, name+".exe"), args...)
	cmd.Dir = system
	cmd.Env = []string{"SystemRoot=" + root, "windir=" + root, "SystemDrive=" + filepath.VolumeName(root), "PATH=" + system}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return cmdError(name, args, err, out)
	}
	return nil
}

func waitIface(name string, d time.Duration) (*net.Interface, error) {
	deadline := time.Now().Add(d)
	for {
		ifc, err := net.InterfaceByName(name)
		if err == nil {
			return ifc, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("adapter %q did not appear: %w", name, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func hasAddr(ifc *net.Interface, ip string) bool {
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.String() == ip {
			return true
		}
	}
	return false
}

// On an adapter with weak host send or forwarding turned on (Mobile Hotspot, Internet Connection
// Sharing, Hyper-V and some VPNs do that), Windows ignores a socket's bound address and
// IP_UNICAST_IF and routes by destination only, so once the capture routes exist our own pinned
// flows go back into the TUN: every adapter shows "no internet" and all traffic stops. While
// capture is on, both are turned off on the adapters we use, and put back on off, or on the next
// start after a crash (the file below remembers them).
var strongHost struct {
	mu      sync.Mutex
	checked map[int]bool
	restore []string // "family index weakhostsend=X forwarding=Y", to put back
	stop    chan struct{}
}

var strongHostFile = filepath.Join(os.TempDir(), "crayonkat-weakhost.txt")

// NoteFolder moves the note about changed settings to dir, which only admins should be able to
// write to. Call it before anything else here.
func NoteFolder(dir string) { strongHostFile = filepath.Join(dir, "crayonkat-weakhost.txt") }

func startStrongHost(tunIdx int) {
	stop := make(chan struct{})
	strongHost.mu.Lock()
	strongHost.checked, strongHost.restore, strongHost.stop = map[int]bool{tunIdx: true}, nil, stop
	strongHost.mu.Unlock()
	syncStrongHost(stop)
	go func() {
		t := time.NewTicker(5 * time.Second) // a tether plugged in later
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				syncStrongHost(stop)
			}
		}
	}()
}

func syncStrongHost(stop chan struct{}) {
	found, _ := nics.DiscoverNics(nil, nil)
	strongHost.mu.Lock()
	defer strongHost.mu.Unlock()
	if strongHost.stop != stop {
		return // capture was switched off meanwhile
	}
	changed := false
	for _, n := range found {
		if strongHost.checked[n.Index] {
			continue
		}
		strongHost.checked[n.Index] = true
		for fam, number := range map[string]uint16{"ipv4": windows.AF_INET, "ipv6": windows.AF_INET6} {
			// Asked directly. PowerShell would load what the user's own settings name, with admin rights.
			row := windows.MibIpInterfaceRow{Family: number, InterfaceIndex: uint32(n.Index)}
			if windows.GetIpInterfaceEntry(&row) != nil || row.WeakHostSend == 0 && row.ForwardingEnabled == 0 {
				continue // not on this adapter, or nothing to turn off
			}
			idx := strconv.Itoa(n.Index)
			if err := run("netsh", "interface", fam, "set", "interface", "interface="+idx,
				"weakhostsend=disabled", "forwarding=disabled", "store=active"); err != nil {
				logx.Printf("warning: %v\n", err)
				continue
			}
			changed = true
			strongHost.restore = append(strongHost.restore, restoreText(fam, idx, row.WeakHostSend != 0, row.ForwardingEnabled != 0))
			logx.Printf("note: turned off weak host send and forwarding on adapter %s (%s) while merging; "+
				"Windows ignores pinned connections there. Sharing its connection (Mobile Hotspot) pauses until net-merge is off.\n", idx, fam)
		}
	}
	if !changed {
		return
	}
	writeStrongHostFile([]byte(strings.Join(strongHost.restore, "\n")))
}

// restoreText is a line for putBack.
func restoreText(fam, idx string, weak, forward bool) string {
	word := map[bool]string{true: "enabled", false: "disabled"}
	return fmt.Sprintf("%s %s weakhostsend=%s forwarding=%s", fam, idx, word[weak], word[forward])
}

// writeStrongHostFile notes what to put back after a crash. The file sits in the Temp folder, where a
// program running as this user without admin rights can write, and this process runs elevated: writing
// through a name such a program planted there (a symbolic link to a file of its choosing) would make
// net-merge overwrite that file. So the content goes into a new file of our own, and is renamed into
// place: a rename replaces the name, it never writes through a link.
func writeStrongHostFile(b []byte) {
	f, err := os.CreateTemp(filepath.Dir(strongHostFile), "net-merge-weakhost-*.tmp")
	if err == nil {
		tmp := f.Name()
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = replaceFile(tmp, strongHostFile) // waits for a scanner that has the note open
		}
		if err != nil {
			os.Remove(tmp)
		}
	}
	if err != nil {
		logx.Printf("warning: could not note the weak host settings to put back: %v\n", err)
	}
}

func stopStrongHost() {
	strongHost.mu.Lock()
	defer strongHost.mu.Unlock()
	if strongHost.stop != nil {
		close(strongHost.stop)
		strongHost.stop = nil
	}
	putBack(strongHost.restore)
	strongHost.restore = nil
	os.Remove(strongHostFile)
}

// restoreStrongHost puts back what a crashed run turned off.
func restoreStrongHost() {
	b, err := os.ReadFile(strongHostFile)
	if err != nil {
		return
	}
	putBack(strings.Split(strings.TrimSpace(string(b)), "\n"))
	os.Remove(strongHostFile)
}

// restoreLine is the only shape of line putBack acts on. The file sits in the Temp folder, where programs without
// admin rights can write, and its words become arguments of netsh run as administrator.
var restoreLine = regexp.MustCompile(`^ipv[46] \d+ weakhostsend=(enabled|disabled) forwarding=(enabled|disabled)$`)

func putBack(lines []string) {
	for _, l := range lines {
		f := strings.Fields(l) // ipv4 14 weakhostsend=enabled forwarding=disabled
		if len(f) == 4 && restoreLine.MatchString(strings.Join(f, " ")) {
			run("netsh", "interface", f[0], "set", "interface", "interface="+f[1], f[2], f[3], "store=active")
		}
	}
}
