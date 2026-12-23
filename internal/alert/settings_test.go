package alert

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
)

func control(t *testing.T, path string) (*Control, error) {
	t.Helper()
	a := Start(t.Context(), func(history.OutageID, history.AlertKind) {}, func(history.CertEvent) {})
	t.Cleanup(func() { a.Stop(t.Context()) })
	return NewControl(a, path)
}

func noEnv(t *testing.T) {
	for _, k := range []string{envToken, envChat, envWebhook, envSlack, envAddress, envTopic, envNtfyToken} {
		t.Setenv(k, "")
	}
}

func TestControlUpdate(t *testing.T) {
	noEnv(t)
	path := filepath.Join(t.TempDir(), "alerts.json")
	c, err := control(t, path)
	if err != nil || c.Settings().Channel != "" {
		t.Fatalf("without a file = %+v, %v, want alerts off", c, err)
	}
	s := Settings{Channel: OnDiscord, Discord: DiscordSettings{hook}, Telegram: TelegramSettings{token, "42"}, Messages: Messages{Down: "{name}!"}}
	if err := c.Update(func(got *Settings) { *got = s }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v, want it private", info.Mode(), err)
	}

	// A bad one changes nothing, not even the file.
	for field, change := range map[string]func(*Settings){
		"webhook": func(s *Settings) { s.Discord.Webhook = "nope" },
		"down":    func(s *Settings) { s.Messages.Down = "no name" },
	} {
		var ie *InvalidError
		if err := c.Update(change); !errors.As(err, &ie) || ie.Field != field {
			t.Errorf("Update = %v, want an InvalidError about the %s", err, field)
		}
		if c.Settings() != s {
			t.Errorf("settings = %+v, want the old ones", c.Settings())
		}
	}

	// After a restart they're still there.
	if c, err = control(t, path); err != nil || c.Settings() != s || c.FromEnv {
		t.Errorf("after a restart = %+v, %v, want %+v", c.Settings(), err, s)
	}
}

func TestControlStart(t *testing.T) {
	saved := `{"channel":"discord","discord":{"webhook":"` + hook + `"}}`
	tests := []struct {
		name, file  string
		env         map[string]string
		wantChannel string
		wantErr     string
	}{
		{"nothing", "", nil, "", ""},
		{"file", saved, nil, OnDiscord, ""},
		{"discord from the environment", "", map[string]string{envWebhook: hook}, OnDiscord, ""},
		{"slack from the environment", "", map[string]string{envSlack: slackHook}, OnSlack, ""},
		{"a webhook from the environment", "", map[string]string{envAddress: "https://example.com/x"}, OnWebhook, ""},
		{"ntfy from the environment", "", map[string]string{envTopic: "shop"}, OnNtfy, ""},
		{"a token without a topic", "", map[string]string{envNtfyToken: "tk_abc"}, "", "topic"},
		{"the environment wins", saved, map[string]string{envToken: token, envChat: "42"}, OnTelegram, ""},
		{"half of telegram", "", map[string]string{envToken: token}, "", "chat id"},
		{"both", "", map[string]string{envWebhook: hook, envToken: token, envChat: "42"}, "", "only one"},
		{"two webhooks", "", map[string]string{envWebhook: hook, envSlack: slackHook}, "", "only one"},
		{"paused", `{"paused":true,` + saved[1:], nil, OnDiscord, ""},
		{"a damaged file doesn't matter to the environment", `{"channel":`, map[string]string{envWebhook: hook}, OnDiscord, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			noEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			path := filepath.Join(t.TempDir(), "alerts.json")
			if tt.file != "" {
				if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			c, err := control(t, path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want one about %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Settings().Channel; got != tt.wantChannel {
				t.Errorf("channel = %q, want %q", got, tt.wantChannel)
			}
			if c.FromEnv != (tt.env != nil) {
				t.Errorf("FromEnv = %v", c.FromEnv)
			}
			if c.FromEnv && c.Update(func(*Settings) {}) == nil {
				t.Error("Update worked, but the environment would win again after a restart")
			}
		})
	}
}

// The checks and the history matter more than the alerts, so CrayonKat starts
// anyway, says that alerts are off, and keeps the file.
func TestControlDamaged(t *testing.T) {
	for name, content := range map[string]string{
		"cut off":            `{"channel":`,
		"empty":              "",
		"a text nobody uses": `{"channel":"discord","discord":{"webhook":"` + hook + `"},"messages":{"down":"oops"}}`,
		"unknown channel":    `{"channel":"pigeon"}`,
	} {
		t.Run(name, func(t *testing.T) {
			noEnv(t)
			path := filepath.Join(t.TempDir(), "alerts.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := control(t, path)
			if err != nil {
				t.Fatal(err)
			}
			if !c.Damaged() || c.Settings() != (Settings{Damaged: true}) {
				t.Errorf("damaged = %v with %+v, want alerts off", c.Damaged(), c.Settings())
			}
			for _, file := range []string{path, path + ".damaged"} {
				if got, err := os.ReadFile(file); err != nil || string(got) != content {
					t.Errorf("%s = %q, %v, want it as it was", filepath.Base(file), got, err)
				}
			}
			// Own texts alone don't bring the alerts back, a channel does.
			if err := c.Update(func(s *Settings) { s.Messages.Down = "{name}!" }); err != nil || !c.Damaged() {
				t.Errorf("after saving a text: %v, damaged = %v", err, c.Damaged())
			}
			if c, err := control(t, path); err != nil || !c.Damaged() {
				t.Errorf("after a restart, still without a channel: %v, want it to say so", err)
			}
			if err := c.Update(func(s *Settings) { s.Channel, s.Discord.Webhook = OnDiscord, hook }); err != nil || c.Damaged() {
				t.Errorf("after setting it up again: %v, damaged = %v", err, c.Damaged())
			}
			// Repaired by hand, with the line about the damage still in it.
			if err := os.WriteFile(path, []byte(`{"damaged":true,"channel":"discord","discord":{"webhook":"`+hook+`"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if c, err := control(t, path); err != nil || c.Damaged() || c.Settings().Channel != OnDiscord {
				t.Errorf("after a restart: %v, %+v", err, c)
			}
		})
	}
}

func TestForget(t *testing.T) {
	full := Settings{
		Channel: OnDiscord, Paused: true, Messages: Messages{Down: "{name}!"},
		Discord: DiscordSettings{hook}, Slack: SlackSettings{slackHook}, Telegram: TelegramSettings{token, "42"}, Webhook: WebhookSettings{"https://example.com/x"},
		Ntfy: NtfySettings{"shop", "tk_abc"},
	}
	tests := []struct {
		name, channel string
		want          Settings
	}{
		// Not paused anymore, or the next channel would start out silent.
		{"the one in use", OnDiscord, Settings{Slack: full.Slack, Telegram: full.Telegram, Webhook: full.Webhook, Ntfy: full.Ntfy, Messages: full.Messages}},
		{"the other one", OnTelegram, Settings{Channel: OnDiscord, Paused: true, Discord: full.Discord, Slack: full.Slack, Webhook: full.Webhook, Ntfy: full.Ntfy, Messages: full.Messages}},
		{"slack", OnSlack, Settings{Channel: OnDiscord, Paused: true, Discord: full.Discord, Telegram: full.Telegram, Webhook: full.Webhook, Ntfy: full.Ntfy, Messages: full.Messages}},
		{"webhook", OnWebhook, func() Settings { s := full; s.Webhook = WebhookSettings{}; return s }()},
		{"ntfy", OnNtfy, func() Settings { s := full; s.Ntfy = NtfySettings{}; return s }()},
		{"unknown", "pigeon", full},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := full
			s.Forget(tt.channel)
			if s != tt.want {
				t.Errorf("settings = %+v, want %+v", s, tt.want)
			}
			if s.Saved(tt.channel) {
				t.Error("still saved")
			}
		})
	}
}

// Two changes at the same moment both count, or a save could bring back a
// secret that was just removed.
func TestUpdatesDontOverwriteEachOther(t *testing.T) {
	noEnv(t)
	c, err := control(t, filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Update(func(s *Settings) { s.Discord.Webhook = hook }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, change := range []func(*Settings){
		func(s *Settings) { s.Forget(OnDiscord) },
		func(s *Settings) { s.Messages.Down = "{name}!" },
		func(s *Settings) { s.Messages.Up = "{name}?" },
	} {
		wg.Go(func() {
			if err := c.Update(change); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if want := (Settings{Messages: Messages{"{name}!", "{name}?"}}); c.Settings() != want {
		t.Errorf("settings = %+v, want %+v", c.Settings(), want)
	}
}

// Paused holds through a restart and a save, and the own text is used after.
func TestPause(t *testing.T) {
	noEnv(t)
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, body := fakeDiscord(t, 204, "")
	path := filepath.Join(t.TempDir(), "alerts.json")
	file := `{"channel":"discord","paused":true,"discord":{"webhook":"` + hook + `"}}`
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	a := Start(t.Context(), func(history.OutageID, history.AlertKind) {}, func(history.CertEvent) {})
	c, err := NewControl(a, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Update(func(s *Settings) { s.Messages.Down = "{name}!" }); err != nil {
		t.Fatal(err)
	}
	sends := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.send != nil
	}
	if sends() {
		t.Error("alerts go out while paused")
	}
	if err := c.Test(t.Context(), func(*Settings) {}); err != nil || !strings.Contains((*body)["content"].(string), "This is a test") {
		t.Errorf("Test = %v with %v, want it to work while paused", err, *body)
	}
	if err := c.Update(func(s *Settings) { s.Paused = false }); err != nil || !sends() {
		t.Fatalf("Update = %v, want alerts to go out again", err)
	}
	a.Notify(history.OutageEvent{Name: "shop", Start: time.Now()})
	a.Stop(t.Context()) // Sends what's waiting.
	if got := (*body)["content"]; got != "🔴 shop!" {
		t.Errorf("sent %q, want the own text", got)
	}
}
