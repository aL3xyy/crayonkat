package alert

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/history"
)

func ntfyTo(t *testing.T, topic, token string) *Ntfy {
	t.Helper()
	n, err := NewNtfy(topic, token)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// ntfyServer is a server of someone's own, with a topic on it.
func ntfyServer(t *testing.T, code int, header, value string) (topic string, r *http.Request, body *string) {
	t.Helper()
	address, r, body := receiver(t, code, header, value)
	_, host, _ := strings.Cut(strings.TrimSuffix(address, "/path-secret?key=query-secret"), "@")
	return "http://" + host + "/topic-secret", r, body
}

func TestNtfySend(t *testing.T) {
	now := time.Now()
	down := history.OutageEvent{Name: "Shop", Start: now}
	back := history.OutageEvent{Name: "Blog", Start: now, End: now.Add(time.Minute)}
	tests := []struct {
		name string
		due  Due
		want float64
	}{
		{"down is louder", Due{Outages: []history.OutageEvent{back, down}}, 4},
		{"back up", Due{Outages: []history.OutageEvent{back}}, 3},
		{"certificate", Due{Certs: []history.CertEvent{{Name: "Shop"}}}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			topic, r, body := ntfyServer(t, http.StatusOK, "", "")
			if err := ntfyTo(t, topic, "tk_abc").Send(t.Context(), Alert{Text: "🔴 *Shop* is down", Due: tt.due}); err != nil {
				t.Fatal(err)
			}
			// JSON goes to the server itself, the topic is in it.
			if user, token, _ := r.BasicAuth(); r.Method != "POST" || r.URL.Path != "/" || user != "" || token != "tk_abc" {
				t.Errorf("request = %s %s with %q %q", r.Method, r.URL.Path, user, token)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(*body), &got); err != nil {
				t.Fatal(err)
			}
			for k, want := range map[string]any{"topic": "topic-secret", "title": "CrayonKat", "message": "🔴 *Shop* is down", "priority": tt.want} {
				if got[k] != want {
					t.Errorf("%s = %v, want %v", k, got[k], want)
				}
			}
		})
	}
	t.Run("without a token", func(t *testing.T) {
		topic, r, _ := ntfyServer(t, http.StatusOK, "", "")
		if err := ntfyTo(t, topic, "").Send(t.Context(), Alert{Text: "hi"}); err != nil || r.Header.Get("Authorization") != "" {
			t.Errorf("Send = %v with %q, want no login", err, r.Header.Get("Authorization"))
		}
	})
}

// ntfy.sh takes 4,096 bytes and refuses 4,097, every time it's tried.
func TestNtfyMessageFits(t *testing.T) {
	topic, _, body := ntfyServer(t, http.StatusOK, "", "")
	for _, text := range []string{strings.Repeat("猫", 1990), strings.Repeat("a", 4096), strings.Repeat("🐈", 3000)} {
		if err := ntfyTo(t, topic, "").Send(t.Context(), Alert{Text: text}); err != nil {
			t.Fatal(err)
		}
		var got struct{ Message string }
		_ = json.Unmarshal([]byte(*body), &got)
		if n := len(got.Message); n > 4096 || n < 4090 || !utf8.ValidString(got.Message) || strings.ContainsRune(got.Message, utf8.RuneError) {
			t.Errorf("message has %d bytes, want close to 4096 and no broken letters", n)
		}
	}
}

func TestNtfyErrors(t *testing.T) {
	for _, tt := range []struct {
		name          string
		code          int
		header, value string
		want          string
		wantWait      time.Duration
	}{
		{"wrong token", 401, "", "", "token", 0},
		{"not allowed", 403, "", "", "token", 0},
		{"too many", 429, "Retry-After", "60", "too many messages", time.Minute},
		{"other", 500, "", "", "500 Internal Server Error", 0},
		{"moved", 302, "Location", "https://elsewhere.example/", "another address", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			topic, _, _ := ntfyServer(t, tt.code, tt.header, tt.value)
			err := ntfyTo(t, topic, "tk_token-secret").Send(t.Context(), Alert{Text: "hi"})
			check(t, err, tt.want, tt.wantWait)
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error shows a secret: %v", err)
			}
		})
	}
	n := ntfyTo(t, "http://host-secret.invalid/topic-secret", "tk_token-secret")
	for _, err := range []error{n.Send(t.Context(), Alert{Text: "hi"}), n.Check(t.Context())} {
		check(t, err, "host name", 0)
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("error shows a secret: %v", err)
		}
	}
}

// Only asks if the server is there. An old one may not know that question.
func TestNtfyCheck(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusNotFound} {
		topic, r, body := ntfyServer(t, code, "", "")
		if err := ntfyTo(t, topic, "").Check(t.Context()); err != nil || r.Method != "GET" || r.URL.Path != "/v1/health" || *body != "" {
			t.Errorf("Check = %v with %s %s", err, r.Method, r.URL.Path)
		}
	}
}

func TestNewNtfy(t *testing.T) {
	for topic, want := range map[string]string{
		"crayonkat-a1_B":                  "https://ntfy.sh/",
		"https://ntfy.sh/shop":            "https://ntfy.sh/",
		"https://ntfy.sh/shop/":           "https://ntfy.sh/",
		"http://192.168.1.5:8080/shop":    "http://192.168.1.5:8080/",
		"ntfy.sh/shop":                    "",
		"":                                "",
		"my shop":                         "",
		"https://ntfy.sh":                 "",
		"https://ntfy.sh/a/b":             "",
		"https://ntfy.sh/shop?auth=x":     "",
		"ftp://ntfy.sh/shop":              "",
		strings.Repeat("a", 65):           "",
		"https://ntfy.example:99999/shop": "",
	} {
		n, err := NewNtfy(topic, "")
		if (err == nil) != (want != "") || err == nil && n.server.String() != want {
			t.Errorf("NewNtfy(%q) = %+v, %v, want the server %q", topic, n, err, want)
		}
	}
	if _, err := NewNtfy("shop", "two words"); err == nil {
		t.Error("took a token with a space")
	}
}
