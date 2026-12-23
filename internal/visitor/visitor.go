// Package visitor tells if someone who opens the dashboard has another account
// on this PC. 127.0.0.1 belongs to everyone who's logged in, so the address of
// a visitor can't tell. Windows can: it knows the program behind a connection
// and the account that runs it. See docs/design/013-other-accounts.md.
package visitor

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"sync"
)

// account is who runs a program, as seen from CrayonKat.
type account int

const (
	hidden account = iota // This program may not know.
	mine
	other
	builtIn // System, LocalService and NetworkService.
	kernel  // The part of Windows that isn't a program.
)

// system is what Windows knows. The tests have their own.
type system interface {
	// process is the one that opened the connection, 0 when it's gone.
	process(client, server netip.AddrPort) (pid uint32, err error)
	account(pid uint32) account
	// desktopOf is where a process runs: each login has its own, and services
	// run on background. ok is false when the process is gone.
	desktopOf(pid uint32) (id uint32, ok bool, err error)
	// isWindows is true for a program from the Windows folder.
	isWindows(pid uint32) (bool, error)
	isService(pid uint32) (bool, error)
}

const background = 0

// theirs reports whether the program at the other end of a connection belongs
// to someone else. me is the desktop CrayonKat runs on. With an error the
// answer is no: nobody gets locked out of their own dashboard because Windows
// couldn't tell.
func theirs(sys system, me uint32, client, server netip.AddrPort) (bool, error) {
	pid, err := sys.process(client, server)
	if err != nil {
		return false, err
	}
	if pid == 0 {
		return true, nil // Or they could send something and quit right away.
	}
	who := sys.account(pid)
	switch who {
	case mine, kernel:
		return false, nil
	}
	// A browser as administrator hides its account. And CrayonKat itself can
	// run as an administrator while the browser is the person's own.
	desktop, ok, err := sys.desktopOf(pid)
	switch {
	case err != nil:
		return false, err
	case !ok:
		return true, nil
	case desktop == me:
		return false, nil
	case desktop != background:
		return true, nil
	}
	// Some antivirus programs pass all web traffic through a service, so those
	// get in. The ones that are part of Windows don't: BITS, for one, downloads
	// any page for any account.
	windows, err := sys.isWindows(pid)
	switch {
	case err != nil:
		return false, err
	case windows:
		return true, nil
	case who == builtIn:
		return false, nil
	}
	service, err := sys.isService(pid)
	if err != nil {
		return false, err
	}
	return !service, nil
}

type key struct{}

// Remember is for http.Server.ConnContext. It keeps c with its requests, so
// IsOther can tell who opened it.
func Remember(ctx context.Context, c net.Conn) context.Context {
	return remember(ctx, c, isOther)
}

func remember(ctx context.Context, c net.Conn, ask asker) context.Context {
	if k, ok := c.(known); ok {
		return context.WithValue(ctx, key{}, k.isOther)
	}
	return context.WithValue(ctx, key{}, lookUp(c, ask))
}

type asker func(client, server netip.AddrPort) (bool, error)

// lookUp asks who opened c, once. It starts now, and not at the first request:
// Windows gives the number of a program that quit to a new one, and by then
// that could be one of mine. It runs on the side, so the next visitor doesn't
// have to wait for it.
func lookUp(c net.Conn, ask asker) (isOther func() bool) {
	client, ok := c.RemoteAddr().(*net.TCPAddr)
	server, ok2 := c.LocalAddr().(*net.TCPAddr)
	if !ok || !ok2 || !client.IP.IsLoopback() {
		return func() bool { return false } // The dashboard is closed to them anyway.
	}
	isOther = sync.OnceValue(func() bool {
		is, err := ask(plain(client), plain(server))
		if err != nil {
			warn.Do(func() { slog.Warn("can't tell which account opens the dashboard, so all on this PC can", "err", err) })
		}
		return is
	})
	go isOther()
	return isOther
}

var warn sync.Once // It would be the same line for each connection.

// plain is a without the IPv6 form of an IPv4 address.
func plain(a *net.TCPAddr) netip.AddrPort {
	ap := a.AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap().WithZone(""), ap.Port())
}

// IsOther reports whether a request comes from another account on this PC. It
// only makes sense for a connection from this PC. No when nobody knows.
func IsOther(ctx context.Context) bool {
	is, ok := ctx.Value(key{}).(func() bool)
	return ok && is()
}

// As is ctx for a visitor that's known already. Tests use it.
func As(ctx context.Context, isOther bool) context.Context {
	return context.WithValue(ctx, key{}, func() bool { return isOther })
}
