package status

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/history"
)

const (
	testHook  = "https://discord.com/api/webhooks/123/hook-secret"
	testToken = "123456:token-secret"
)

// alertServer has an Alerts page. webhook is what the environment variable
// says, usually nothing.
func alertServer(t *testing.T, webhook string) (http.Handler, *alert.Control) {
	t.Helper()
	t.Setenv("CRAYONKAT_TELEGRAM_TOKEN", "")
	t.Setenv("CRAYONKAT_TELEGRAM_CHAT_ID", "")
	t.Setenv("CRAYONKAT_DISCORD_WEBHOOK", webhook)
	a := alert.Start(t.Context(), func(history.OutageID, history.AlertKind) {})
	t.Cleanup(func() { a.Stop(t.Context()) })
	c, err := alert.NewControl(a, filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: c}), c
}

func TestAlertsSave(t *testing.T) {
	h, c := alertServer(t, "")
	save := func(form url.Values) *httptest.ResponseRecorder { return do(h, "POST", "/admin/alerts", form) }

	if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, "</i>Off<") || !strings.Contains(body, `value="discord" checked`) {
		t.Error("the first visit should say Off and offer Discord")
	}
	if rec := save(url.Values{"channel": {"discord"}, "webhook": {" " + testHook + "\n"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
	}
	// The other channel keeps its details, and an empty secret keeps the saved one.
	if rec := save(url.Values{"channel": {"telegram"}, "token": {testToken}, "chat": {"42"}, "webhook": {"half typed"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
	}
	save(url.Values{"channel": {"telegram"}, "chat": {"43"}})
	want := alert.Settings{Channel: "telegram", Discord: alert.DiscordSettings{Webhook: testHook}, Telegram: alert.TelegramSettings{Token: testToken, Chat: "43"}}
	if c.Settings() != want {
		t.Errorf("settings = %+v, want %+v", c.Settings(), want)
	}

	body := do(h, "GET", "/admin/alerts", nil).Body.String()
	if !strings.Contains(body, "</i>On, Telegram<") || !strings.Contains(body, `value="43"`) {
		t.Error("the page doesn't say that alerts go to Telegram")
	}
	if strings.Contains(body, "secret\"") || strings.Contains(body, testToken) || strings.Contains(body, testHook) {
		t.Error("the page shows a saved secret")
	}

	save(url.Values{"channel": {""}})
	want.Channel = ""
	if c.Settings() != want {
		t.Errorf("after turning off = %+v, want %+v", c.Settings(), want)
	}
	if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, `value="" checked`) {
		t.Error("turned off, but the page has another choice picked")
	}
}

// A wrong setting is shown next to its field, and what was typed stays.
func TestAlertsRefused(t *testing.T) {
	tests := []struct {
		name, path string
		form       url.Values
		field      string
		keeps      string
	}{
		{"bad webhook", "/admin/alerts", url.Values{"channel": {"discord"}, "webhook": {"https://evil.example/x"}}, "webhook", "https://evil.example/x"},
		{"no token", "/admin/alerts/test", url.Values{"channel": {"telegram"}, "chat": {"42"}}, "token", "42"},
		{"no chat", "/admin/alerts", url.Values{"channel": {"telegram"}, "token": {testToken}}, "chat", testToken},
		{"unknown channel", "/admin/alerts", url.Values{"channel": {"pigeon"}}, "", "pigeon"},
		{"test while off", "/admin/alerts/test", url.Values{"channel": {""}}, "", "Alerts are off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, c := alertServer(t, "")
			rec := do(h, "POST", tt.path, tt.form)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tt.keeps) {
				t.Errorf("status = %d, want 422 and %q in the page", rec.Code, tt.keeps)
			}
			r := httptest.NewRequest("POST", tt.path, strings.NewReader(tt.form.Encode()))
			r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:50000"
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Accept", "application/json")
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var ans answer
			if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
				t.Fatal(err)
			}
			if ans.OK || ans.Field != tt.field || ans.Message == "" {
				t.Errorf("answer = %+v, want an error about %q", ans, tt.field)
			}
			if c.Settings() != (alert.Settings{}) {
				t.Errorf("settings = %+v, want nothing saved", c.Settings())
			}
		})
	}
}

func TestAlertsFromEnvironment(t *testing.T) {
	h, _ := alertServer(t, testHook)
	body := do(h, "GET", "/admin/alerts", nil).Body.String()
	if !strings.Contains(body, "environment variables") || strings.Contains(body, `name="webhook"`) || strings.Contains(body, "hook-secret") {
		t.Error("the page should say where it's set, without fields and without the secret")
	}
	if rec := do(h, "POST", "/admin/alerts", url.Values{"channel": {""}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("save = %d, want it refused", rec.Code)
	}
}
