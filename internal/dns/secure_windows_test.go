package dns

import (
	"testing"
	"unsafe"
)

// What goes to Windows has to come back the same.
func TestHTTPSProperties(t *testing.T) {
	const want = "1.1.1.1,1.0.0.1=https://cloudflare-dns.com/dns-query,9.9.9.9~https://dns.quad9.net/dns-query,8.8.8.8=auto"
	list, err := parseServers(want)
	if err != nil {
		t.Fatal(err)
	}
	props, err := httpsProperties(list)
	if err != nil || len(props) != 3 {
		t.Fatalf("%v %v", props, err)
	}
	got := unsafely(addrsOf(list))
	readHTTPS(got, props)
	if join(got) != want {
		t.Errorf("got  %s\nwant %s", join(got), want)
	}
	// Windows can name a server that isn't there anymore.
	props[0].index = 9
	readHTTPS(got, props)
}

// The sizes Windows has on 64 bit.
func TestSettingsLayout(t *testing.T) {
	if s, p, h := unsafe.Sizeof(settings{}), unsafe.Sizeof(property{}), unsafe.Sizeof(httpsSettings{}); s != 112 || p != 24 || h != 16 {
		t.Errorf("settings %d, property %d, https %d", s, p, h)
	}
}
