package visitor

import (
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// Listen takes the visitors of ln from now on, also while nobody serves them
// yet, and finds out who they are. Otherwise they'd wait in Windows' queue
// while CrayonKat starts, and be looked up too late (see lookUp).
func Listen(ln net.Listener) net.Listener { return listenAsk(ln, isOther) }

// maxWaiting is how many visitors can wait for the page. More than that is no
// person with a browser.
const maxWaiting = 1000

func listenAsk(ln net.Listener, ask asker) net.Listener {
	l := &listener{Listener: ln, waiting: make(chan known, maxWaiting), closed: make(chan struct{})}
	go l.run(ask)
	return l
}

type listener struct {
	net.Listener
	waiting chan known
	closed  chan struct{}
	close   sync.Once
	err     error // Why run stopped. Read it after waiting is closed.
}

// known is a connection with the answer to who opened it.
type known struct {
	net.Conn
	isOther func() bool
}

func (l *listener) run(ask asker) {
	defer close(l.waiting)
	for {
		c, err := l.Listener.Accept()
		if errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrDeadlineExceeded) {
			l.err = err
			return
		}
		if err != nil {
			// Like too many open files. http.Server tries again as well.
			time.Sleep(50 * time.Millisecond)
			continue
		}
		select {
		case l.waiting <- known{c, lookUp(c, ask)}:
		default:
			_ = c.Close()
		}
	}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case c, ok := <-l.waiting:
		if !ok {
			return nil, l.err
		}
		return c, nil
	}
}

// Close also hangs up on who's still waiting.
func (l *listener) Close() error {
	err := l.Listener.Close()
	l.close.Do(func() {
		close(l.closed)
		go func() {
			for c := range l.waiting {
				_ = c.Close()
			}
		}()
	})
	return err
}
