package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// TestCheck covers the cases where the server does answer,
// so only the status code matters.
func TestCheck(t *testing.T) {
	tests := []struct {
		name       string
		code       int    // status the fake server sends back
		wantStatus Status // what Check should report
		wantReason Reason // empty only when up
	}{
		{name: "200 is up", code: http.StatusOK, wantStatus: StatusUp},
		{name: "404 is down", code: http.StatusNotFound, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "500 is down", code: http.StatusInternalServerError, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Small local server that just replies with whatever code the row asks for.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
			}))
			defer srv.Close()

			got := Check(t.Context(), srv.Client(), srv.URL, Expect{})

			if got.Status != tt.wantStatus {
				t.Errorf("status = %s, want %s", got.Status, tt.wantStatus)
			}
			if got.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
}

// TestFromResponse checks what a status code and response time mean for the site,
// no server needed.
func TestFromResponse(t *testing.T) {
	tests := []struct {
		name       string
		code       int
		latency    time.Duration
		leftSite   bool
		want       int
		wantStatus Status
		wantReason Reason
	}{
		{name: "200 is up", code: 200, wantStatus: StatusUp},
		{name: "399 is still up", code: 399, wantStatus: StatusUp},
		{name: "400 is down", code: 400, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "429 is unknown", code: 429, wantStatus: StatusUnknown, wantReason: ReasonRateLimited},
		{name: "500 is down", code: 500, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "just under 10s is up", code: 200, latency: 10*time.Second - time.Millisecond, wantStatus: StatusUp},
		{name: "10s is degraded", code: 200, latency: 10 * time.Second, wantStatus: StatusDegraded, wantReason: ReasonSlow},
		{name: "redirect to another site is down", code: 200, leftSite: true, wantStatus: StatusDown, wantReason: ReasonUnexpectedRedirect},
		{name: "redirect away beats a 500", code: 500, leftSite: true, wantStatus: StatusDown, wantReason: ReasonUnexpectedRedirect},
		{name: "slow 500 is still down", code: 500, latency: 12 * time.Second, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "expected 401 is up", code: 401, want: 401, wantStatus: StatusUp},
		{name: "expected 401, slow", code: 401, want: 401, latency: 12 * time.Second, wantStatus: StatusDegraded, wantReason: ReasonSlow},
		{name: "200 where 401 is expected", code: 200, want: 401, wantStatus: StatusDown, wantReason: ReasonWrongStatus},
		{name: "500 where 401 is expected is still an error", code: 500, want: 401, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "429 says nothing about the expected 200", code: 429, want: 200, wantStatus: StatusUnknown, wantReason: ReasonRateLimited},
		{name: "expected 429", code: 429, want: 429, wantStatus: StatusUp},
		{name: "another site with the expected code", code: 200, want: 200, leftSite: true, wantStatus: StatusDown, wantReason: ReasonUnexpectedRedirect},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotStatus, gotReason := fromResponse(tt.code, tt.latency, tt.leftSite, tt.want)
			if gotStatus != tt.wantStatus || gotReason != tt.wantReason {
				t.Errorf("fromResponse(%d, %v, %v, %d) = %s, %q, want %s, %q",
					tt.code, tt.latency, tt.leftSite, tt.want, gotStatus, gotReason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

// TestSameSite checks which hosts count as the same site for the redirect rule.
func TestSameSite(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{a: "example.com", b: "example.com", want: true},
		{a: "example.com", b: "www.example.com", want: true},
		{a: "Example.COM", b: "example.com", want: true}, // hostnames ignore case
		{a: "www.bbc.co.uk", b: "news.bbc.co.uk", want: true},
		{a: "example.com", b: "example.org", want: false},
		{a: "alice.github.io", b: "bob.github.io", want: false}, // different owners under github.io
		{a: "127.0.0.1", b: "127.0.0.1", want: true},
		{a: "10.0.0.1", b: "127.0.0.1", want: false}, // IPs have to match exactly
		{a: "localhost", b: "127.0.0.1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.a+" vs "+tt.b, func(t *testing.T) {
			if got := sameSite(tt.a, tt.b); got != tt.want {
				t.Errorf("sameSite(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

// TestCheckRedirect follows real redirects. Both servers run on this machine,
// so "another site" is faked by sending the redirect to localhost instead of 127.0.0.1.
func TestCheckRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(target.Close)

	tests := []struct {
		name       string
		to         string // where the first server redirects to
		wantStatus Status
		wantReason Reason
	}{
		{name: "same host is up", to: target.URL, wantStatus: StatusUp},
		{name: "other host is down", to: strings.Replace(target.URL, "127.0.0.1", "localhost", 1), wantStatus: StatusDown, wantReason: ReasonUnexpectedRedirect},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.RedirectHandler(tt.to, http.StatusFound))
			defer srv.Close()

			got := Check(t.Context(), srv.Client(), srv.URL, Expect{})
			if got.Status != tt.wantStatus || got.Reason != tt.wantReason {
				t.Errorf("got %s %q, want %s %q", got.Status, got.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

// TestCheckFailures covers the cases where nothing comes back at all,
// and checks that Check reports why.
func TestCheckFailures(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T) (*http.Client, string) // builds the broken case, returns a client and URL to hit
		wantReason Reason
	}{
		{
			name: "slow server times out",
			setup: func(t *testing.T) (*http.Client, string) {
				// The server just hangs until the client gives up.
				// A 50ms timeout keeps the test quick.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
				}))
				t.Cleanup(srv.Close)
				return &http.Client{Timeout: 50 * time.Millisecond}, srv.URL
			},
			wantReason: ReasonTimeout,
		},
		{
			name: "closed port is refused",
			setup: func(t *testing.T) (*http.Client, string) {
				// Start a server only to grab a free port, then close it
				// so nothing's listening there anymore.
				srv := httptest.NewServer(http.NotFoundHandler())
				srv.Close()
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonRefused,
		},
		{
			name: "unknown domain fails dns",
			setup: func(t *testing.T) (*http.Client, string) {
				// .invalid is reserved, so it's guaranteed never to resolve.
				return &http.Client{}, "http://does-not-exist.invalid"
			},
			wantReason: ReasonDNS,
		},
		{
			name: "untrusted cert fails tls",
			setup: func(t *testing.T) (*http.Client, string) {
				// The test server signs its own cert, so a plain client won't trust it.
				srv := httptest.NewTLSServer(http.NotFoundHandler())
				t.Cleanup(srv.Close)
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonTLS,
		},
		{
			name: "server hangs up mid-request is other",
			setup: func(t *testing.T) (*http.Client, string) {
				// Grab the raw connection and close it without sending anything back.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					conn.Close()
				}))
				t.Cleanup(srv.Close)
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonOther,
		},
		{
			name: "aborted connection is reset",
			setup: func(t *testing.T) (*http.Client, string) {
				// Linger 0 makes Close send RST instead of FIN, like a crashed server or a firewall killing the connection.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					if err := conn.(*net.TCPConn).SetLinger(0); err != nil {
						t.Errorf("set linger: %v", err)
					}
					conn.Close()
				}))
				t.Cleanup(srv.Close)
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonReset,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, url := tt.setup(t)

			got := Check(t.Context(), client, url, Expect{})

			if got.Status != StatusDown {
				t.Errorf("status = %s, want %s", got.Status, StatusDown)
			}
			if got.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
}

// TestCheckUserAgent checks that requests say they come from CrayonKat. Some
// firewalls block Go's default User-Agent, which would look like the site is down.
func TestCheckUserAgent(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.UserAgent()
	}))
	t.Cleanup(srv.Close)

	Check(t.Context(), srv.Client(), srv.URL, Expect{})

	if got != userAgent {
		t.Errorf("User-Agent = %q, want %q", got, userAgent)
	}
}

func TestCertStatus(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	soon := now.Add(3 * 24 * time.Hour)
	later := now.Add(60 * 24 * time.Hour)
	tests := []struct {
		name       string
		status     Status
		reason     Reason
		expiry     time.Time
		wantStatus Status
		wantReason Reason
	}{
		{"plain http has no cert", StatusUp, "", time.Time{}, StatusUp, ""},
		{"cert far off", StatusUp, "", later, StatusUp, ""},
		{"cert expiring", StatusUp, "", soon, StatusDegraded, ReasonCertExpiring},
		// A worse result already says more than the certificate does.
		{"slow wins", StatusDegraded, ReasonSlow, soon, StatusDegraded, ReasonSlow},
		{"down wins", StatusDown, ReasonHTTPStatus, soon, StatusDown, ReasonHTTPStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := certStatus(tt.status, tt.reason, tt.expiry, now)
			if s != tt.wantStatus || r != tt.wantReason {
				t.Errorf("certStatus() = %s, %q; want %s, %q", s, r, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

func TestCheckRecordsCertExpiry(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	got := Check(t.Context(), srv.Client(), srv.URL, Expect{})

	if want := srv.Certificate().NotAfter; !got.CertExpiry.Equal(want) {
		t.Errorf("CertExpiry = %v, want %v", got.CertExpiry, want)
	}
}

// The certificate at the end of a redirect to another site isn't this site's,
// and nobody should be warned about it under this name.
func TestCheckLeavesOutAnotherSitesCert(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()

	got := Check(t.Context(), other.Client(), strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), Expect{})

	if got.Reason != ReasonUnexpectedRedirect || !got.CertExpiry.IsZero() {
		t.Errorf("got %q with expiry %v, want %q without one", got.Reason, got.CertExpiry, ReasonUnexpectedRedirect)
	}
}

func TestCheckText(t *testing.T) {
	far := strings.Repeat("x", maxSearch-4)
	tests := []struct {
		name       string
		code       int
		body, text string
		wantStatus Status
		wantReason Reason
	}{
		{"there", 200, "<h1>Add to cart</h1>", "Add to cart", StatusUp, ""},
		{"database error with a 200", 200, "database error", "Add to cart", StatusDown, ReasonTextMissing},
		{"upper and lower case matter", 200, "add to cart", "Add to cart", StatusDown, ReasonTextMissing},
		{"empty page", 200, "", "cart", StatusDown, ReasonTextMissing},
		{"split between two pieces", 200, strings.Repeat("x", searchStep+2) + "cart", "cart", StatusUp, ""},
		{"just inside the limit", 200, far + "cart", "cart", StatusUp, ""},
		{"past the limit", 200, far + "xcart", "cart", StatusDown, ReasonTextMissing},
		{"the error says more", 500, "oops", "cart", StatusDown, ReasonHTTPStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			got := Check(t.Context(), srv.Client(), srv.URL, Expect{Text: tt.text})
			if got.Status != tt.wantStatus || got.Reason != tt.wantReason {
				t.Errorf("got %s %q, want %s %q", got.Status, got.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

// Every read returns one byte, so the text is split in every possible way.
func TestContainsInSmallPieces(t *testing.T) {
	for _, text := range []string{"a", "aab", "käse"} {
		found, err := contains(iotest.OneByteReader(strings.NewReader("xaaab käse")), text)
		if !found || err != nil {
			t.Errorf("contains(%q) = %v, %v, want it found", text, found, err)
		}
	}
}

// The headers arrive and then the page hangs. It's down, unless the text was
// already there.
func TestCheckTextThatHangs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "Welcome")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	for text, want := range map[string]Reason{"Welcome": "", "cart": ReasonTimeout} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		got := Check(ctx, srv.Client(), srv.URL, Expect{Text: text})
		cancel()
		if got.Reason != want || (got.Err != nil) != (want != "") {
			t.Errorf("looking for %q = %s %q, %v, want %q", text, got.Status, got.Reason, got.Err, want)
		}
		// How long the failed check took, not when the headers came: the
		// internet check asks what else answered during that time.
		if want != "" && got.Latency < 250*time.Millisecond {
			t.Errorf("latency = %s, want the whole 300ms", got.Latency)
		}
	}
}
