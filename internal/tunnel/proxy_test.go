package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestProxy(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Connection") != "" {
			t.Error("told the site about the proxy")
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
	p, err := newProxy("127.0.0.1:0", dial)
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
