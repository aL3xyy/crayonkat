package alert

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

// receiver is someone's server. It gives back the address to use, with a
// secret in every part that can have one.
func receiver(t *testing.T, code int, header, value string) (address string, r *http.Request, body *string) {
	t.Helper()
	r, body = new(http.Request), new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, got *http.Request) {
		r.Method, r.URL, r.Header = got.Method, got.URL, got.Header
		b, _ := io.ReadAll(got.Body)
		*body = string(b)
		if header != "" {
			w.Header().Set(header, value)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, "you sent "+got.URL.String())
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "http://", "http://me:pass-secret@", 1) + "/path-secret?key=query-secret", r, body
}

func webhookTo(t *testing.T, address string) *Webhook {
	t.Helper()
	w, err := NewWebhook(address)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWebhookSend(t *testing.T) {
	address, r, body := receiver(t, http.StatusAccepted, "", "")
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.FixedZone("", 3600))
	msg := Alert{Text: "🔴 <Shop> is down", Test: true, Due: Due{
		Outages: []history.OutageEvent{
			{Name: "<Shop>", Start: start, Reason: probe.ReasonTimeout},
			{Name: "Blog", Start: start, End: start.Add(time.Minute), Reason: probe.ReasonTimeout, DownSent: true},
		},
		Certs: []history.CertEvent{{Name: "Shop", Expiry: start.Add(time.Hour)}},
	}}
	if err := webhookTo(t, address).Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if user, pass, _ := r.BasicAuth(); r.Method != "POST" || r.URL.String() != "/path-secret?key=query-secret" || user != "me" || pass != "pass-secret" {
		t.Errorf("request = %s %s as %s", r.Method, r.URL, user)
	}
	if got := r.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	var got, want any
	if err := json.Unmarshal([]byte(*body), &got); err != nil {
		t.Fatal(err)
	}
	// Other people's programs read this, so a change here breaks them.
	_ = json.Unmarshal([]byte(`{"text":"🔴 <Shop> is down","test":true,"events":[
		{"type":"down","name":"<Shop>","reason":"`+string(probe.ReasonTimeout)+`","since":"2026-03-01T11:00:00Z"},
		{"type":"up","name":"Blog","reason":"`+string(probe.ReasonTimeout)+`","since":"2026-03-01T11:00:00Z","until":"2026-03-01T11:01:00Z"},
		{"type":"certificate","name":"Shop","expires":"2026-03-01T12:00:00Z"}]}`), &want)
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("body = %s\nwant   %s", g, w)
	}
}

func TestWebhookErrors(t *testing.T) {
	tests := []struct {
		name          string
		code          int
		header, value string
		want          string
		wantWait      time.Duration
	}{
		{"wrong address", 404, "", "", "404 Not Found", 0},
		{"too fast", 429, "Retry-After", "30", "429", 30 * time.Second},
		{"busy", 503, "Retry-After", "5", "503", 5 * time.Second},
		// Following it could hand the secret to another server.
		{"moved", 301, "Location", "https://elsewhere.example/path-secret", "another address", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address, _, _ := receiver(t, tt.code, tt.header, tt.value)
			err := webhookTo(t, address).Send(t.Context(), Alert{Text: "hi"})
			check(t, err, tt.want, tt.wantWait)
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error shows a secret: %v", err)
			}
		})
	}
	bad := func(answer string) string { // A server that doesn't keep to the rules.
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				_, _ = conn.Read(make([]byte, 4096))
				_, _ = io.WriteString(conn, answer)
				_ = conn.Close()
			}
		}()
		return "http://" + l.Addr().String() + "/path-secret"
	}
	own := httptest.NewTLSServer(http.NotFoundHandler())
	own.Config.ErrorLog = log.New(io.Discard, "", 0)
	t.Cleanup(own.Close)
	// Go puts the address or the answer into these errors.
	for name, tt := range map[string]struct{ address, want string }{
		"unknown host":         {"http://host-secret.invalid/path-secret", "host name"},
		"other letters":        {"http://b\u00fccher-secret.invalid/path-secret", "host name"},
		"nobody there":         {"http://127.0.0.1:1/path-secret", "connect"},
		"moved to nonsense":    {bad("HTTP/1.1 301 Moved\r\nLocation: http://a.example:port/path-secret\r\n\r\n"), "usable answer"},
		"not http":             {bad("SSH-path-secret\r\n"), "usable answer"},
		"unknown certificate":  {own.URL + "/path-secret", "certificate"},
		"https to a http port": {strings.Replace(bad("HTTP/1.1 400 path-secret\r\n\r\n"), "http:", "https:", 1), "https"},
	} {
		t.Run(name, func(t *testing.T) {
			err := webhookTo(t, tt.address).Send(t.Context(), Alert{Text: "hi"})
			check(t, err, tt.want, 0)
			for _, part := range []string{"secret", "xn--", "127.0.0.1"} {
				if strings.Contains(err.Error(), part) {
					t.Errorf("error shows %s: %v", part, err)
				}
			}
		})
	}
}

// Nobody knows what a request does at the other end, so none is sent.
func TestWebhookCheck(t *testing.T) {
	address, r, _ := receiver(t, http.StatusOK, "", "")
	if err := webhookTo(t, address).Check(t.Context()); err != nil || r.Method != "" {
		t.Errorf("Check = %v and sent %q, want nothing sent", err, r.Method)
	}
}

func TestNewWebhook(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://example.com/hook?key=a": true,
		"http://192.168.1.5:8123/hook":   true,
		"http://[fd00::5]:8123/hook":     true,
		"https://example.com":            true,
		"":                               false,
		"example.com/hook":               false,
		"ftp://example.com/x":            false,
		"file:///etc/passwd":             false,
		"https://":                       false,
		"https://:443/x":                 false,
		"https://example.com/a b":        true, // Go writes it as %20.
		"https://example.com:99999/x":    false,
		"https://exa mple.com/x":         false,
		"https://example.com/%zz-secret": false,
	} {
		_, err := NewWebhook(address)
		if (err == nil) != ok {
			t.Errorf("NewWebhook(%q) = %v, want it to work: %v", address, err, ok)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("error shows the address: %v", err)
		}
	}
}

// The header can also be a date.
func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"30":                            30 * time.Second,
		"Sun, 01 Mar 2026 12:30:00 GMT": 30 * time.Minute,
		"Sun, 01 Mar 2026 11:00:00 GMT": 0, // Over already.
		"9999999999999":                 time.Hour,
		"Mon, 01 Mar 2027 12:00:00 GMT": time.Hour,
		"-5":                            0,
		"soon":                          0,
		"":                              0,
	} {
		if got := waitFor(value, now); got != want {
			t.Errorf("waitFor(%q) = %s, want %s", value, got, want)
		}
	}
}
