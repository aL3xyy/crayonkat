package alert

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const token = "123456:ABC-def_9"

// fakeTelegram answers every call with the given status and body, and keeps
// the last request.
func fakeTelegram(t *testing.T, code int, answer string) (path *string, body *map[string]any) {
	t.Helper()
	path, body = new(string), new(map[string]any)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*path = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(body); err != nil && err != io.EOF {
			t.Error(err)
		}
		w.Header().Set("Location", "http://"+r.Host+"/elsewhere")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	useAPI(t, srv.URL)
	return path, body
}

func useAPI(t *testing.T, url string) {
	old := telegramAPI
	telegramAPI = url
	t.Cleanup(func() { telegramAPI = old })
}

func bot(t *testing.T) *Telegram {
	t.Helper()
	tg, err := NewTelegram(token, "42")
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func TestTelegramSend(t *testing.T) {
	path, body := fakeTelegram(t, 200, `{"ok":true}`)
	if err := bot(t).Send(t.Context(), Alert{Text: "shop is <down> & out"}); err != nil {
		t.Fatal(err)
	}
	if want := "/bot" + token + "/sendMessage"; *path != want {
		t.Errorf("path = %q, want %q", *path, want)
	}
	// Plain text: with a parse mode, a name like "a<b" would be refused.
	if (*body)["chat_id"] != "42" || (*body)["text"] != "shop is <down> & out" || (*body)["parse_mode"] != nil {
		t.Errorf("body = %v", *body)
	}
	if err := bot(t).Check(t.Context()); err != nil || !strings.HasSuffix(*path, "/getChat") {
		t.Errorf("Check = %v on %s, want getChat to work", err, *path)
	}
}

// Every way to fail says why, and none of them shows the token.
func TestTelegramErrors(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		answer   string
		want     string
		wantWait time.Duration
	}{
		{"wrong token", 401, `{"ok":false,"description":"Unauthorized"}`, "401: Unauthorized", 0},
		{"wrong chat", 400, `{"ok":false,"description":"Bad Request: chat not found"}`, "chat not found", 0},
		{"too fast", 429, `{"ok":false,"description":"Too Many Requests","parameters":{"retry_after":17}}`, "Too Many", 17 * time.Second},
		{"not telegram", 502, `<html>bad gateway`, "502", 0},
		{"a redirect isn't followed", 302, ``, "302", 0},
		{"repeats the token", 400, `{"ok":false,"description":"no bot ` + token + `"}`, "no bot <secret>", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeTelegram(t, tt.code, tt.answer)
			check(t, bot(t).Send(t.Context(), Alert{Text: "hi"}), tt.want, tt.wantWait)
		})
	}
	t.Run("nobody there", func(t *testing.T) {
		useAPI(t, "http://127.0.0.1:1")
		check(t, bot(t).Send(t.Context(), Alert{Text: "hi"}), "refused", 0)
	})
	t.Run("no answer", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		defer srv.Close()
		useAPI(t, srv.URL)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		check(t, bot(t).Send(ctx, Alert{Text: "hi"}), "no answer in time", 0)
	})
}

func check(t *testing.T, err error, want string, wait time.Duration) {
	t.Helper()
	if err == nil {
		t.Fatal("Send worked, want an error")
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to mention %q", err, want)
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("error shows the token: %q", err)
	}
	var we *WaitError
	if got := errors.As(err, &we); got != (wait > 0) || got && we.For != wait {
		t.Errorf("error = %#v, want a wait of %s", err, wait)
	}
}

func TestNewTelegramRefuses(t *testing.T) {
	for _, tt := range []struct{ token, chat, want string }{
		{"", "42", "token"},
		{"only-the-secret", "42", "token"},
		{token + "\n", "42", "token"},
		{token + "/../x", "42", "token"},
		{token, "", "chat id"},
	} {
		_, err := NewTelegram(tt.token, tt.chat)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("NewTelegram(%q, %q) = %v, want an error about the %s", tt.token, tt.chat, err, tt.want)
		} else if tt.token != "" && strings.Contains(err.Error(), tt.token) {
			t.Errorf("error shows the token: %v", err)
		}
	}
}

func TestFindChat(t *testing.T) {
	tests := []struct {
		name, updates string
		want          Chat
	}{
		{"nobody wrote yet", `[]`, Chat{}},
		{"the last one counts", `[{"message":{"chat":{"id":1,"first_name":"Old"}}},{"message":{"chat":{"id":42,"first_name":"Sam"}}}]`, Chat{"42", "Sam"}},
		{"a group", `[{"message":{"chat":{"id":-1001234567890,"title":"Ops"}}}]`, Chat{"-1001234567890", "Ops"}},
		{"a channel", `[{"channel_post":{"chat":{"id":-5,"title":"News"}}}]`, Chat{"-5", "News"}},
		{"something else came after it", `[{"message":{"chat":{"id":42,"first_name":"Sam"}}},{"poll":{}}]`, Chat{"42", "Sam"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/getMe") {
					_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"kat_bot"}}`)
					return
				}
				_, _ = io.WriteString(w, `{"ok":true,"result":`+tt.updates+`}`)
			}))
			defer srv.Close()
			useAPI(t, srv.URL)
			bot, chat, err := FindChat(t.Context(), token)
			if err != nil || bot != "kat_bot" || chat != tt.want {
				t.Errorf("FindChat = %q, %v, %v; want kat_bot and %v", bot, chat, err, tt.want)
			}
		})
	}
}
