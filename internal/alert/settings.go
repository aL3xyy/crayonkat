package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// The channels alerts can go to.
const (
	OnDiscord  = "discord"
	OnTelegram = "telegram"
)

// Settings say where alerts go. Details of the channel that isn't used are
// kept, so switching back doesn't mean typing them again.
type Settings struct {
	Channel  string           `json:"channel"` // OnDiscord, OnTelegram, or empty for off.
	Discord  DiscordSettings  `json:"discord,omitzero"`
	Telegram TelegramSettings `json:"telegram,omitzero"`
}

// DiscordSettings are what NewDiscord takes.
type DiscordSettings struct {
	Webhook string `json:"webhook"`
}

// TelegramSettings are what NewTelegram takes.
type TelegramSettings struct {
	Token string `json:"token"`
	Chat  string `json:"chat"`
}

// Channel is somewhere to send alerts.
type Channel interface {
	Send(ctx context.Context, text string) error
	Check(ctx context.Context) error
}

// channel returns where alerts go, or nil when they're off.
func (s Settings) channel() (Channel, error) {
	// Not returned directly: a nil *Discord in a Channel isn't a nil Channel.
	switch s.Channel {
	case "":
		return nil, nil
	case OnDiscord:
		d, err := NewDiscord(s.Discord.Webhook)
		if err != nil {
			return nil, err
		}
		return d, nil
	case OnTelegram:
		t, err := NewTelegram(s.Telegram.Token, s.Telegram.Chat)
		if err != nil {
			return nil, err
		}
		return t, nil
	}
	return nil, fmt.Errorf("unknown alert channel %q", s.Channel)
}

// The environment variables, for machines without the dashboard. They aren't
// flags, because those are visible to everyone who can list the running
// programs.
const (
	envToken   = "CRAYONKAT_TELEGRAM_TOKEN"
	envChat    = "CRAYONKAT_TELEGRAM_CHAT_ID"
	envWebhook = "CRAYONKAT_DISCORD_WEBHOOK"
)

// fromEnv returns the settings from the environment. Channel is empty when
// there are none.
func fromEnv() (Settings, error) {
	s := Settings{
		Discord:  DiscordSettings{os.Getenv(envWebhook)},
		Telegram: TelegramSettings{os.Getenv(envToken), os.Getenv(envChat)},
	}
	discord, telegram := s.Discord != DiscordSettings{}, s.Telegram != TelegramSettings{}
	switch {
	case discord && telegram:
		return s, fmt.Errorf("set either %s or the two for Telegram, not all", envWebhook)
	case discord:
		s.Channel = OnDiscord
	case telegram:
		s.Channel = OnTelegram
	}
	return s, nil
}

// Control turns alerts on and off while the program runs, and remembers the
// settings.
type Control struct {
	alerter *Alerter
	path    string
	// FromEnv means that the settings are environment variables, so they
	// can't be changed here.
	FromEnv bool

	mu       sync.Mutex
	settings Settings
}

// NewControl sets alerter up from the environment, or else from the file at
// path. No file means alerts are off.
func NewControl(alerter *Alerter, path string) (*Control, error) {
	c := &Control{alerter: alerter, path: path}
	var err error
	if c.settings, err = fromEnv(); err != nil {
		return nil, err
	}
	c.FromEnv = c.settings.Channel != ""
	if !c.FromEnv {
		if c.settings, err = loadSettings(path); err != nil {
			return nil, err
		}
	}
	ch, err := c.settings.channel()
	if err != nil {
		return nil, err
	}
	c.use(ch)
	return c, nil
}

func loadSettings(path string) (Settings, error) {
	var s Settings
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return s, fmt.Errorf("load %s: %w", path, err)
	}
	return s, nil
}

func (c *Control) use(ch Channel) {
	if ch == nil {
		c.alerter.Use(nil)
		return
	}
	c.alerter.Use(ch.Send)
}

// Settings returns the current settings.
func (c *Control) Settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// Failing returns why the last alert couldn't be sent, or nil.
func (c *Control) Failing() error { return c.alerter.Failing() }

// Save checks, stores and uses new settings. If it fails, nothing changes.
func (c *Control) Save(s Settings) error {
	if c.FromEnv {
		return errors.New("the alert settings are environment variables, change them there")
	}
	ch, err := s.channel()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("save alert settings: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The file has secrets in it. Replace makes a new one private.
	if err := files.Replace(c.path, append(b, '\n')); err != nil {
		return fmt.Errorf("save alert settings: %w", err)
	}
	c.settings = s
	c.use(ch)
	return nil
}

// Check asks the channel in use if alerts can get there, without sending one.
// It's fine when they're off.
func (c *Control) Check(ctx context.Context) error {
	ch, err := c.Settings().channel()
	if err != nil || ch == nil {
		return err
	}
	return ch.Check(ctx)
}

// Test sends a message with settings that don't have to be saved yet.
func Test(ctx context.Context, s Settings) error {
	ch, err := s.channel()
	if err != nil {
		return err
	}
	if ch == nil {
		return errors.New("alerts are off")
	}
	return ch.Send(ctx, "👋 Test from CrayonKat. Alerts about your sites will show up here.")
}
