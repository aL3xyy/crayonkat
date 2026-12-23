package status

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/history"
)

const (
	testHook  = "https://discord.com/api/webhooks/123/hook-secret"
	testSlack = "https://hooks.slack.com/services/T000/B000/slackSecret"
	testToken = "123456:token-secret"
)

var openChannel = regexp.MustCompile(`name="channel" value="\w+" checked`)

// alertServer has an Alerts page. webhook is what the environment variable
// says, usually nothing.
func alertServer(t *testing.T, webhook string) (http.Handler, *alert.Control) {
	t.Helper()
	c := newTestControl(t, webhook)
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: c}), c
}

// newTestControl runs a real alerter that saves to a temp folder.
func newTestControl(t *testing.T, webhook string) *alert.Control {
	t.Helper()
	t.Setenv("CRAYONKAT_TELEGRAM_TOKEN", "")
	t.Setenv("CRAYONKAT_TELEGRAM_CHAT_ID", "")
	t.Setenv("CRAYONKAT_DISCORD_WEBHOOK", webhook)
	t.Setenv("CRAYONKAT_SLACK_WEBHOOK", "")
	t.Setenv("CRAYONKAT_WEBHOOK_URL", "")
	t.Setenv("CRAYONKAT_NTFY_TOPIC", "")
	t.Setenv("CRAYONKAT_NTFY_TOKEN", "")
	a := alert.Start(t.Context(), func(history.OutageID, history.AlertKind) {}, func(history.CertEvent) {})
	t.Cleanup(func() { a.Stop(t.Context()) })
	c, err := alert.NewControl(a, filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAlertsSave(t *testing.T) {
	h, c := alertServer(t, "")
	save := func(form url.Values) *httptest.ResponseRecorder { return do(h, "POST", "/admin/alerts", form) }

	if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, "</i>Off<") || openChannel.MatchString(body) {
		t.Error("the first visit should say Off, with every channel closed")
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

	// The texts are a form of their own, so saving them can't switch the channel.
	save(url.Values{"down": {" {name}! "}, "up": {""}})
	want.Messages.Down = "{name}!"
	if c.Settings() != want {
		t.Errorf("after the texts = %+v, want %+v", c.Settings(), want)
	}
	if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, `value="{name}!"`) {
		t.Error("the page doesn't show the own text")
	}
}

func TestAlertsSlack(t *testing.T) {
	h, c := alertServer(t, "")
	save := func(form url.Values) {
		t.Helper()
		if rec := do(h, "POST", "/admin/alerts", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
		}
	}
	save(url.Values{"channel": {"slack"}, "slack": {testSlack}, "webhook": {"half typed"}})
	save(url.Values{"channel": {"slack"}, "slack": {""}}) // Keeps the saved one.
	want := alert.Settings{Channel: "slack", Slack: alert.SlackSettings{Webhook: testSlack}}
	if c.Settings() != want {
		t.Errorf("settings = %+v, want %+v", c.Settings(), want)
	}
	body := do(h, "GET", "/admin/alerts", nil).Body.String()
	if !strings.Contains(body, "</i>On, Slack<") {
		t.Error("the page doesn't say that alerts go to Slack")
	}
	if openChannel.MatchString(body) {
		t.Error("the one in use should be closed too")
	}
	if strings.Contains(body, "slackSecret") {
		t.Error("the page shows the saved link")
	}
	if do(h, "POST", "/admin/alerts/remove", url.Values{"channel": {"slack"}}); c.Settings() != (alert.Settings{}) {
		t.Errorf("removed = %+v, want nothing left", c.Settings())
	}
}

// The address of a webhook is a secret like the others.
func TestAlertsWebhook(t *testing.T) {
	h, c := alertServer(t, "")
	want := alert.Settings{Channel: "webhook", Webhook: alert.WebhookSettings{Address: "http://192.168.1.5/hook-secret"}}
	for _, address := range []string{want.Webhook.Address, ""} { // An empty one keeps the saved one.
		if rec := do(h, "POST", "/admin/alerts", url.Values{"channel": {"webhook"}, "address": {address}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
		}
		if c.Settings() != want {
			t.Errorf("settings = %+v, want %+v", c.Settings(), want)
		}
	}
	if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, "</i>On, Webhook<") || strings.Contains(body, "hook-secret") {
		t.Error("the page should say Webhook, without the address")
	}
}

func TestAlertsNtfy(t *testing.T) {
	h, c := alertServer(t, "")
	for _, step := range []struct {
		topic, token string
		want         alert.NtfySettings
	}{
		{"https://ntfy.example/topic-secret", "tk_token-secret", alert.NtfySettings{Topic: "https://ntfy.example/topic-secret", Token: "tk_token-secret"}},
		{"", "", alert.NtfySettings{Topic: "https://ntfy.example/topic-secret", Token: "tk_token-secret"}}, // Both kept.
		{"", "tk_2-secret", alert.NtfySettings{Topic: "https://ntfy.example/topic-secret", Token: "tk_2-secret"}},
		// The token must not go to another server.
		{"other-secret", "", alert.NtfySettings{Topic: "other-secret"}},
	} {
		if rec := do(h, "POST", "/admin/alerts", url.Values{"channel": {"ntfy"}, "topic": {step.topic}, "ntfy-token": {step.token}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
		}
		if got := c.Settings().Ntfy; got != step.want {
			t.Errorf("settings = %+v, want %+v", got, step.want)
		}
		if body := do(h, "GET", "/admin/alerts", nil).Body.String(); !strings.Contains(body, "</i>On, ntfy<") || regexp.MustCompile(`(topic|token|2|other)-secret`).MatchString(body) {
			t.Error("the page should say ntfy, without the topic and the token")
		}
	}
}

func TestAlertsPauseAndRemove(t *testing.T) {
	h, c := alertServer(t, "")
	page := func() string { return do(h, "GET", "/admin/alerts", nil).Body.String() }
	post := func(path string, form url.Values) {
		t.Helper()
		if rec := do(h, "POST", path, form); rec.Code != http.StatusSeeOther {
			t.Fatalf("%s = %d\n%s", path, rec.Code, rec.Body)
		}
	}
	post("/admin/alerts", url.Values{"channel": {"telegram"}, "token": {testToken}, "chat": {"42"}})
	post("/admin/alerts", url.Values{"channel": {"discord"}, "webhook": {testHook}})

	post("/admin/alerts/pause", url.Values{"paused": {"true"}})
	if s := c.Settings(); !s.Paused || !s.Saved(alert.OnDiscord) {
		t.Errorf("paused = %+v, want the link kept", s)
	}
	if !strings.Contains(page(), "</i>Paused<") {
		t.Error("the page doesn't say that alerts are paused")
	}
	// A new link while paused doesn't turn them on by surprise.
	post("/admin/alerts", url.Values{"channel": {"discord"}, "webhook": {testHook + "2"}})
	if !c.Settings().Paused {
		t.Error("saving turned the alerts on")
	}
	post("/admin/alerts/pause", url.Values{"paused": {"false"}})
	if c.Settings().Paused || !strings.Contains(page(), "</i>On, Discord<") {
		t.Error("alerts didn't go on again")
	}

	post("/admin/alerts/remove", url.Values{"channel": {"discord"}})
	if s := c.Settings(); s.Saved(alert.OnDiscord) || s.Channel != "" || !s.Saved(alert.OnTelegram) {
		t.Errorf("removed = %+v, want only Telegram saved and nothing in use", s)
	}
	if body := page(); !strings.Contains(body, "</i>Off<") || strings.Contains(body, `id="switch" role="switch" aria-checked="true"`) {
		t.Error("the page doesn't say that alerts are off")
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
		{"bad slack link", "/admin/alerts", url.Values{"channel": {"slack"}, "slack": {testHook}}, "slack", testHook},
		{"bad address", "/admin/alerts", url.Values{"channel": {"webhook"}, "address": {"ftp://example.com"}}, "address", "ftp://example.com"},
		{"bad topic", "/admin/alerts", url.Values{"channel": {"ntfy"}, "topic": {"my shop"}}, "topic", "my shop"},
		{"bad ntfy token", "/admin/alerts", url.Values{"channel": {"ntfy"}, "topic": {"shop"}, "ntfy-token": {"a b"}}, "ntfy-token", "a b"},
		{"no token", "/admin/alerts/test", url.Values{"channel": {"telegram"}, "chat": {"42"}}, "token", "42"},
		{"no chat", "/admin/alerts", url.Values{"channel": {"telegram"}, "token": {testToken}}, "chat", testToken},
		{"unknown channel", "/admin/alerts", url.Values{"channel": {"pigeon"}}, "", "pigeon"},
		{"text without a name", "/admin/alerts", url.Values{"down": {"oh no"}, "up": {"{name} is fine"}}, "down", "{name} is fine"},
		{"test with a typo", "/admin/alerts/test", url.Values{"down": {""}, "up": {"{name} {tiem}"}}, "up", "{name} {tiem}"},
		{"test with no channel", "/admin/alerts/test", url.Values{"down": {""}, "up": {""}}, "", "Set up a channel first"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, c := alertServer(t, "")
			rec := do(h, "POST", tt.path, tt.form)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tt.keeps) {
				t.Errorf("status = %d, want 422 and %q in the page", rec.Code, tt.keeps)
			}
			// Or nobody would see what's wrong.
			if ch := tt.form.Get("channel"); channelNames[ch] != "" && !strings.Contains(rec.Body.String(), `name="channel" value="`+ch+`" checked>`) {
				t.Errorf("%s isn't open", ch)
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
	if !strings.Contains(body, "environment variables") || strings.Contains(body, `id="switch"`) || strings.Contains(body, `name="webhook"`) || strings.Contains(body, "hook-secret") {
		t.Error("the page should say where it's set, without fields and without the secret")
	}
	for path, form := range map[string]url.Values{
		"/admin/alerts":        {"down": {"{name}!"}},
		"/admin/alerts/pause":  {"paused": {"true"}},
		"/admin/alerts/remove": {"channel": {"discord"}},
	} {
		if rec := do(h, "POST", path, form); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want it refused", path, rec.Code)
		}
	}
}

// With a damaged file alerts are off, and nobody would notice without a word
// about it, on the first page too.
func TestAlertsDamaged(t *testing.T) {
	newTestControl(t, "") // Clears the environment.
	path := filepath.Join(t.TempDir(), "crayonkat-alerts.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := alert.Start(t.Context(), func(history.OutageID, history.AlertKind) {}, func(history.CertEvent) {})
	t.Cleanup(func() { a.Stop(t.Context()) })
	c, err := alert.NewControl(a, path)
	if err != nil {
		t.Fatal(err)
	}
	m, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: c})
	shown := func(page string) bool {
		body := do(h, "GET", page, nil).Body.String()
		return strings.Contains(body, "Alerts are off because CrayonKat couldn't read your alert settings")
	}
	if !shown("/admin") || !shown("/admin/alerts") {
		t.Errorf("shown on Monitors: %v, on Alerts: %v", shown("/admin"), shown("/admin/alerts"))
	}
	if rec := do(h, "POST", "/admin/alerts", url.Values{"channel": {"discord"}, "webhook": {testHook}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d", rec.Code)
	}
	if shown("/admin") || shown("/admin/alerts") {
		t.Error("still there after setting it up again")
	}
}
