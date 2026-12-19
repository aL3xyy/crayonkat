package alert

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/history"
)

func control(t *testing.T, path string) (*Control, error) {
	t.Helper()
	a := Start(t.Context(), func(history.OutageID, history.AlertKind) {})
	t.Cleanup(func() { a.Stop(t.Context()) })
	return NewControl(a, path)
}

func noEnv(t *testing.T) {
	for _, k := range []string{envToken, envChat, envWebhook} {
		t.Setenv(k, "")
	}
}

func TestControlSave(t *testing.T) {
	noEnv(t)
	path := filepath.Join(t.TempDir(), "alerts.json")
	c, err := control(t, path)
	if err != nil || c.Settings().Channel != "" {
		t.Fatalf("without a file = %+v, %v, want alerts off", c, err)
	}
	s := Settings{Channel: OnDiscord, Discord: DiscordSettings{hook}, Telegram: TelegramSettings{token, "42"}}
	if err := c.Save(s); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v, want it private", info.Mode(), err)
	}

	// A bad one changes nothing, not even the file.
	bad := s
	bad.Discord.Webhook = "nope"
	var ie *InvalidError
	if err := c.Save(bad); !errors.As(err, &ie) || ie.Field != "webhook" {
		t.Errorf("Save = %v, want an InvalidError about the webhook", err)
	}
	if c.Settings() != s {
		t.Errorf("settings = %+v, want the old ones", c.Settings())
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
		{"the environment wins", saved, map[string]string{envToken: token, envChat: "42"}, OnTelegram, ""},
		{"half of telegram", "", map[string]string{envToken: token}, "", "chat id"},
		{"both", "", map[string]string{envWebhook: hook, envToken: token, envChat: "42"}, "", "either"},
		{"broken file", `{"channel":`, nil, "", "alerts.json"},
		{"unknown channel", `{"channel":"pigeon"}`, nil, "", "pigeon"},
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
			if c.FromEnv && c.Save(Settings{}) == nil {
				t.Error("Save worked, but the environment would win again after a restart")
			}
		})
	}
}
