package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProxy(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Connection") != "" {
			t.Error("told the site about the proxy")
		}
		if r.ContentLength > 0 || len(r.TransferEncoding) > 0 {
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s %q", r.Method, b)
			return
		}
		fmt.Fprint(w, "hello from "+r.URL.Path)
	}))
	defer site.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") }))
	defer secure.Close()
	// Only the proxy knows this name, like only the tunnel's DNS would.
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !strings.HasPrefix(addr, "site.example:") {
			return nil, fmt.Errorf("no way to %s", addr)
		}
		to := site.Listener.Addr().String()
		if strings.HasSuffix(addr, ":443") {
			to = secure.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, to)
	}
	p, err := newProxy("127.0.0.1:0", dial, proxyMost)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, kind := range []string{"http", "socks5"} {
		tr := secure.Client().Transport.(*http.Transport).Clone()
		tr.TLSClientConfig.InsecureSkipVerify = true // The name isn't in the test's certificate.
		tr.Proxy = http.ProxyURL(&url.URL{Scheme: kind, Host: p.addr()})
		c := http.Client{Transport: tr}
		for from, want := range map[string]string{"http://site.example/a": "hello from /a", "https://site.example/": "secret"} {
			res, err := c.Get(from)
			if err != nil {
				t.Errorf("%s over %s: %v", from, kind, err)
				continue
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(b) != want {
				t.Errorf("%s over %s: %q", from, kind, b)
			}
		}
		if res, err := c.Post("http://site.example/up", "text/plain", strings.NewReader("a file")); err != nil {
			t.Errorf("upload over %s: %v", kind, err)
		} else {
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(b) != `POST "a file"` {
				t.Errorf("upload over %s: %s", kind, b)
			}
		}
		if res, err := c.Get("https://nowhere.example/"); err == nil {
			res.Body.Close()
			t.Errorf("%s: got to a site there's no way to", kind)
		}
		tr.CloseIdleConnections()
	}
	// A website that sends the browser here gets nothing.
	res, err := http.Get("http://" + p.addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("opened like a website: %d", res.StatusCode)
	}
}

// A program that opens connections and forgets them mustn't lock everyone else
// out. The one that's been quiet the longest goes, and the busy ones stay.
func TestProxyFull(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	siteEnds := make(chan struct{}, 10)
	go func() { // Sends back what it gets.
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				c.Close()
				siteEnds <- struct{}{}
			}()
		}
	}()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, ln.Addr().String())
	}
	p, err := newProxy("127.0.0.1:0", dial, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// open connects like a browser, or with plain http, where the site never
	// ends its answer.
	open := func(plain bool) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp4", p.addr())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		ask, answer := "CONNECT site.example:22 HTTP/1.1\r\nHost: site.example\r\n\r\n", "HTTP/1.1 200 Connection established\r\n\r\n"
		if plain {
			ask, answer = "GET http://site.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n", "GET / HTTP/1.1\r\n"
		}
		if _, err := io.WriteString(c, ask); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(answer))
		if _, err := io.ReadFull(c, got); err != nil || string(got) != answer {
			t.Fatalf("answer = %q, %v", got, err)
		}
		return c
	}
	works := func(c net.Conn) error {
		if _, err := io.WriteString(c, "hi"); err != nil {
			return err
		}
		_, err := io.ReadFull(c, make([]byte, 2))
		return err
	}
	for _, plain := range []bool{false, true} {
		first := open(false)
		time.Sleep(20 * time.Millisecond)
		quiet := open(plain)
		time.Sleep(20 * time.Millisecond)
		if err := works(first); err != nil { // The older one, but the last to say something.
			t.Fatal(err)
		}
		third := open(false)
		if err := works(third); err != nil {
			t.Errorf("a new one when it's full: %v", err)
		}
		if err := works(first); err != nil {
			t.Errorf("the busy one: %v", err)
		}
		if _, err := io.Copy(io.Discard, quiet); err != nil && errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error("the quiet one is still open")
		}
		// And the way to the site too, or they'd pile up there.
		select {
		case <-siteEnds:
		case <-time.After(5 * time.Second):
			t.Error("the site still waits for the quiet one")
		}
		first.Close()
		third.Close()
		<-siteEnds
		<-siteEnds
	}
}
