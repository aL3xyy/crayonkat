package ping

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows sends pings for any program, without admin rights. Go has no
// wrapper for these calls.
var (
	iphlpapi        = windows.NewLazySystemDLL("iphlpapi.dll")
	icmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	icmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSendEcho2   = iphlpapi.NewProc("IcmpSendEcho2")
	icmpSendEcho2Ex = iphlpapi.NewProc("IcmpSendEcho2Ex")

	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	queryPerformanceCounter   = kernel32.NewProc("QueryPerformanceCounter")
	queryPerformanceFrequency = kernel32.NewProc("QueryPerformanceFrequency")
)

// What Windows says when nothing came back, from ipexport.h.
const (
	ipStatusBase = 11000 // Every ICMP status is above it.
	ipStatusLast = 11050
	ipFailure    = 11050 // "General failure": the ping couldn't be sent.
	ipTTLExpired = 11013 // A router on the way took off the last one.
)

// echoReply is ICMP_ECHO_REPLY. Data and OptionsData are pointers into the
// buffer it's in. They're plain numbers here, because nothing reads them.
type echoReply struct {
	Address       uint32
	Status        uint32
	RoundTripTime uint32 // Whole milliseconds.
	DataSize      uint16
	Reserved      uint16
	Data          uintptr
	TTL           uint8
	TOS           uint8
	Flags         uint8
	OptionsSize   uint8
	OptionsData   uintptr
}

// ipOptions is IP_OPTION_INFORMATION.
type ipOptions struct {
	TTL, TOS, Flags, OptionsSize uint8
	OptionsData                  uintptr
}

// Pinger sends pings, one at a time. For several at once, use one each.
type Pinger struct {
	handle    windows.Handle
	frequency int64 // Counter steps per second.
}

// New gets what's needed to send pings. Close it after the last one.
func New() (*Pinger, error) {
	for _, proc := range []*windows.LazyProc{icmpCreateFile, icmpCloseHandle, icmpSendEcho2, icmpSendEcho2Ex, queryPerformanceCounter, queryPerformanceFrequency} {
		// Without this, a missing call would panic when it's used.
		if err := proc.Find(); err != nil {
			return nil, fmt.Errorf("set up ping: %w", err)
		}
	}
	p := &Pinger{}
	if ok, _, err := queryPerformanceFrequency.Call(uintptr(unsafe.Pointer(&p.frequency))); ok == 0 || p.frequency <= 0 {
		return nil, fmt.Errorf("set up ping: read the clock: %w", err)
	}
	handle, _, err := icmpCreateFile.Call()
	if windows.Handle(handle) == windows.InvalidHandle {
		return nil, fmt.Errorf("set up ping: %w", err)
	}
	p.handle = windows.Handle(handle)
	return p, nil
}

// Close gives the handle back. Not while a Ping is still waiting.
func (p *Pinger) Close() { _, _, _ = icmpCloseHandle.Call(uintptr(p.handle)) }

// Ping sends one ping to an IPv4 address and waits for the answer. An answer
// after timeout is ErrNoAnswer. Windows counts the time in steps of half a
// second, so use a multiple of that: with 800 ms it gives up after 500, with
// a full second after 0.8 to 1.0.
func (p *Pinger) Ping(addr netip.Addr, timeout time.Duration) (Reply, error) {
	r, err := p.send(addr, 0, timeout)
	if err == nil && r.From != addr.Unmap() {
		return Reply{}, fmt.Errorf("ping %v: %w", addr, ErrNoAnswer) // A router said no.
	}
	return r, err
}

// PingRouter sends a ping that only gets as far as the router number ttl on the
// way to addr, 1 is the one at home. That router answers, or addr itself if
// it's nearer. Many routers don't, and then it's ErrNoAnswer.
func (p *Pinger) PingRouter(addr netip.Addr, ttl uint8, timeout time.Duration) (Reply, error) {
	return p.send(addr, ttl, timeout)
}

// send leaves the TTL to Windows if it's 0.
func (p *Pinger) send(addr netip.Addr, ttl uint8, timeout time.Duration) (Reply, error) {
	addr = addr.Unmap()
	if !addr.Is4() {
		return Reply{}, fmt.Errorf("ping %v: not an IPv4 address", addr)
	}
	var options *ipOptions
	if ttl > 0 {
		options = &ipOptions{TTL: ttl}
	}
	ip := addr.As4()
	payload := [32]byte{} // As much as the ping command sends.
	var answer struct {
		echoReply
		// Windows also needs room for the payload, an ICMP error (8 bytes) and
		// a status block of its own (16).
		_ [len(payload) + 8 + 16]byte
	}

	start := p.now()
	// No event and no callback, so this waits. Only this goroutine does: Go
	// keeps the others running on other threads.
	var (
		n    uintptr
		err  error
		dest = uintptr(binary.NativeEndian.Uint32(ip[:])) // As it goes over the wire.
	)
	if from := fromFor(addr); from.IsValid() {
		source := from.As4()
		n, _, err = icmpSendEcho2Ex.Call(uintptr(p.handle), 0, 0, 0,
			uintptr(binary.NativeEndian.Uint32(source[:])), dest,
			uintptr(unsafe.Pointer(&payload)), unsafe.Sizeof(payload),
			uintptr(unsafe.Pointer(options)),
			uintptr(unsafe.Pointer(&answer)), unsafe.Sizeof(answer),
			uintptr(timeout.Milliseconds()))
	} else {
		n, _, err = icmpSendEcho2.Call(uintptr(p.handle), 0, 0, 0, dest,
			uintptr(unsafe.Pointer(&payload)), unsafe.Sizeof(payload),
			uintptr(unsafe.Pointer(options)),
			uintptr(unsafe.Pointer(&answer)), unsafe.Sizeof(answer),
			uintptr(timeout.Milliseconds()))
	}
	took := p.since(start)

	if n == 0 {
		return Reply{}, fmt.Errorf("ping %v: %w", addr, failure(err))
	}
	if answer.Status != 0 && (ttl == 0 || answer.Status != ipTTLExpired) {
		return Reply{}, fmt.Errorf("ping %v: %w", addr, failure(windows.Errno(answer.Status)))
	}
	rtt := roundTrip(took, time.Duration(answer.RoundTripTime)*time.Millisecond)
	if rtt > timeout {
		return Reply{}, fmt.Errorf("ping %v: %w", addr, ErrNoAnswer)
	}
	binary.NativeEndian.PutUint32(ip[:], answer.Address)
	return Reply{From: netip.AddrFrom4(ip), RTT: rtt, TTL: answer.TTL}, nil
}

// failure sorts out why there's no answer. A mistake of ours, like a closed
// handle, stays what it is: counted as a lost ping it would look like a bad
// connection.
func failure(err error) error {
	var code windows.Errno
	if !errors.As(err, &code) {
		return err
	}
	switch {
	case code == ipFailure, code == windows.ERROR_NETWORK_UNREACHABLE, code == windows.ERROR_HOST_UNREACHABLE:
		return ErrNoNetwork
	case code > ipStatusBase && code <= ipStatusLast:
		return ErrNoAnswer
	}
	return code
}

// roundTrip puts two measurements together. Ours is exact, but includes the
// time until this program gets a processor again. With a game using all of
// them, that added up to 3 ms. Windows' isn't bothered by that, but only
// counts whole milliseconds. So ours counts, up to 1 ms over Windows'.
func roundTrip(ours, windows time.Duration) time.Duration {
	return min(ours, windows+time.Millisecond)
}

// now is the exact clock of Windows. time.Now moves in steps of up to 1.7 ms
// there, which is as long as a whole ping to the router.
func (p *Pinger) now() (count int64) {
	// It can't fail since Windows XP.
	_, _, _ = queryPerformanceCounter.Call(uintptr(unsafe.Pointer(&count)))
	return count
}

func (p *Pinger) since(start int64) time.Duration {
	return time.Duration(float64(p.now()-start) / float64(p.frequency) * float64(time.Second))
}
