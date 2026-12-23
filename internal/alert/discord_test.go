package alert

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

const (
	hookSecret = "s3cret_Hook-x"
	hook       = "https://discord.com/api/webhooks/123/" + hookSecret
)

func fakeDiscord(t *testing.T, code int, answer string) (request *http.Request, body *map[string]any) {
	t.Helper()
	request, body = new(http.Request), new(map[string]any)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request.Method, request.URL = r.Method, r.URL
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, body); err != nil {
				t.Error(err)
			}
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	old := discordAPI
	discordAPI = srv.URL
	t.Cleanup(func() { discordAPI = old })
	return request, body
}

func channelOf(t *testing.T) *Discord {
	t.Helper()
	d, err := NewDiscord(hook)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDiscordSend(t *testing.T) {
	r, body := fakeDiscord(t, http.StatusNoContent, "")
	if err := channelOf(t).Send(t.Context(), Alert{Text: "🔴 @everyone *my_shop* is down"}); err != nil {
		t.Fatal(err)
	}
	if want := "/api/webhooks/123/" + hookSecret; r.Method != "POST" || r.URL.Path != want {
		t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.Path, want)
	}
	if want := `🔴 @everyone \*my\_shop\* is down`; (*body)["content"] != want {
		t.Errorf("content = %q, want %q", (*body)["content"], want)
	}
	// Nobody is pinged, whatever a site is called.
	mentions, _ := (*body)["allowed_mentions"].(map[string]any)
	if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
		t.Errorf("allowed_mentions = %v, want an empty parse list", mentions)
	}

	clear(*body)
	if err := channelOf(t).Check(t.Context()); err != nil || r.Method != "GET" || len(*body) != 0 {
		t.Errorf("Check = %v with %s and body %v, want an empty GET", err, r.Method, *body)
	}
}

// Names and texts show up the way they were typed, not as headings or links.
func TestDiscordEscape(t *testing.T) {
	for text, want := range map[string]string{
		"# shop\n> blog\n- api\n-# cv": "\\# shop\n\\> blog\n\\- api\n\\-# cv",
		"[shop](https://a-b.example)":  `\[shop](https://a-b.example)`,
		"<@42> a-b #1 > 2":             `\<@42> a-b #1 > 2`,
		"`x` ||y|| ~z~ \\":             "\\`x\\` \\|\\|y\\|\\| \\~z\\~ \\\\",
	} {
		if got := escape(text); got != want {
			t.Errorf("escape(%q) = %q, want %q", text, got, want)
		}
	}
}

// Discord would refuse a message that's too long, every time it's tried.
func TestDiscordMessageFits(t *testing.T) {
	_, body := fakeDiscord(t, http.StatusNoContent, "")
	for _, text := range []string{strings.Repeat("🐈", 3000), strings.Repeat("_", 1999), strings.Repeat("a", maxDiscord)} {
		if err := channelOf(t).Send(t.Context(), Alert{Text: text}); err != nil {
			t.Fatal(err)
		}
		n := len(utf16.Encode([]rune((*body)["content"].(string))))
		if n > maxDiscord || n < maxDiscord-2 {
			t.Errorf("message is %d long, want close to %d and not over", n, maxDiscord)
		}
	}
}

func TestDiscordErrors(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		answer   string
		want     string
		wantWait time.Duration
	}{
		{"deleted", 404, `{"message":"Unknown Webhook","code":10015}`, "404: Unknown Webhook (the webhook link is wrong", 0},
		{"too fast", 429, `{"message":"You are being rate limited.","retry_after":1.5}`, "rate limited", 1500 * time.Millisecond},
		{"not discord", 502, `<html>bad gateway`, "502", 0},
		{"a redirect isn't followed", 302, ``, "302", 0},
		{"repeats the secret", 400, `{"message":"bad ` + hookSecret + `"}`, "bad <secret>", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeDiscord(t, tt.code, tt.answer)
			err := channelOf(t).Send(t.Context(), Alert{Text: "hi"})
			check(t, err, tt.want, tt.wantWait)
			if strings.Contains(err.Error(), hookSecret) {
				t.Errorf("error shows the secret: %v", err)
			}
		})
	}
	t.Run("nobody there", func(t *testing.T) {
		old := discordAPI
		discordAPI = "http://127.0.0.1:1"
		defer func() { discordAPI = old }()
		err := channelOf(t).Send(t.Context(), Alert{Text: "hi"})
		check(t, err, "refused", 0)
		if strings.Contains(err.Error(), hookSecret) {
			t.Errorf("error shows the secret: %v", err)
		}
	})
}

func TestNewDiscord(t *testing.T) {
	for link, ok := range map[string]bool{
		hook: true,
		"https://discordapp.com/api/webhooks/1/a":     true,
		"https://canary.discord.com/api/webhooks/1/a": true,
		"https://discord.com/api/v10/webhooks/1/a":    true,
		"":                                      false,
		"http://discord.com/api/webhooks/1/a":   false,
		"https://evil.example/api/webhooks/1/a": false,
		"https://discord.com.evil.example/api/webhooks/1/a":         false,
		"https://evil.example/https://discord.com/api/webhooks/1/a": false,
		"https://discord.com/api/webhooks/1/a/../../../x":           false,
		"https://discord.com/api/webhooks/1":                        false,
		"https://discord.com/channels/1/2":                          false,
	} {
		if _, err := NewDiscord(link); (err == nil) != ok {
			t.Errorf("NewDiscord(%q) = %v, want it to work: %v", link, err, ok)
		}
	}
}
