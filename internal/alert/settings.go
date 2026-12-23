package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

// The channels alerts can go to.
const (
	OnDiscord  = "discord"
	OnSlack    = "slack"
	OnTelegram = "telegram"
	OnWebhook  = "webhook"
	OnNtfy     = "ntfy"
)

// Settings say where alerts go and what they say. Details of a channel that
// isn't in use are kept until Forget.
type Settings struct {
	Channel  string           `json:"channel"` // The one in use, or empty for none.
	Paused   bool             `json:"paused,omitzero"`
	Discord  DiscordSettings  `json:"discord,omitzero"`
	Slack    SlackSettings    `json:"slack,omitzero"`
	Telegram TelegramSettings `json:"telegram,omitzero"`
	Webhook  WebhookSettings  `json:"webhook,omitzero"`
	Ntfy     NtfySettings     `json:"ntfy,omitzero"`
	Messages Messages         `json:"messages,omitzero"`
	// Damaged means that an earlier file was, and no channel was set up since. In
	// the file too, or a restart would hide that alerts are off.
	Damaged bool `json:"damaged,omitzero"`
}

// Saved says if there are details for a channel.
func (s Settings) Saved(channel string) bool {
	switch channel {
	case OnDiscord:
		return s.Discord != DiscordSettings{}
	case OnSlack:
		return s.Slack != SlackSettings{}
	case OnTelegram:
		return s.Telegram != TelegramSettings{}
	case OnWebhook:
		return s.Webhook != WebhookSettings{}
	case OnNtfy:
		return s.Ntfy != NtfySettings{}
	}
	return false
}

// Forget deletes the details of a channel. If it was in use, alerts are off
// until another one is picked: they shouldn't start to show up somewhere else
// on their own.
func (s *Settings) Forget(channel string) {
	switch channel {
	case OnDiscord:
		s.Discord = DiscordSettings{}
	case OnSlack:
		s.Slack = SlackSettings{}
	case OnTelegram:
		s.Telegram = TelegramSettings{}
	case OnWebhook:
		s.Webhook = WebhookSettings{}
	case OnNtfy:
		s.Ntfy = NtfySettings{}
	}
	if s.Channel != "" && !s.Saved(s.Channel) {
		s.Channel, s.Paused = "", false
	}
}

// DiscordSettings are what NewDiscord takes.
type DiscordSettings struct {
	Webhook string `json:"webhook"`
}

// SlackSettings are what NewSlack takes.
type SlackSettings struct {
	Webhook string `json:"webhook"`
}

// TelegramSettings are what NewTelegram takes.
type TelegramSettings struct {
	Token string `json:"token"`
	Chat  string `json:"chat"`
}

// WebhookSettings are what NewWebhook takes.
type WebhookSettings struct {
	Address string `json:"address"`
}

// NtfySettings are what NewNtfy takes.
type NtfySettings struct {
	Topic string `json:"topic"`
	Token string `json:"token,omitzero"`
}

// Alert is one message. Most channels only send the text.
type Alert struct {
	Text string
	Due  Due  // What the text is about.
	Test bool // Nothing happened, someone is trying it out.
}

// Channel is somewhere to send alerts.
type Channel interface {
	Send(ctx context.Context, a Alert) error
	Check(ctx context.Context) error
}

// channel returns the one in use, even while paused, or nil for none.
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
	case OnSlack:
		sl, err := NewSlack(s.Slack.Webhook)
		if err != nil {
			return nil, err
		}
		return sl, nil
	case OnTelegram:
		t, err := NewTelegram(s.Telegram.Token, s.Telegram.Chat)
		if err != nil {
			return nil, err
		}
		return t, nil
	case OnWebhook:
		w, err := NewWebhook(s.Webhook.Address)
		if err != nil {
			return nil, err
		}
		return w, nil
	case OnNtfy:
		n, err := NewNtfy(s.Ntfy.Topic, s.Ntfy.Token)
		if err != nil {
			return nil, err
		}
		return n, nil
	}
	return nil, fmt.Errorf("unknown alert channel %q", s.Channel)
}

// The environment variables, for machines without the dashboard. They aren't
// flags, because those are visible to everyone who can list the running
// programs.
const (
	envToken     = "CRAYONKAT_TELEGRAM_TOKEN"
	envChat      = "CRAYONKAT_TELEGRAM_CHAT_ID"
	envWebhook   = "CRAYONKAT_DISCORD_WEBHOOK"
	envSlack     = "CRAYONKAT_SLACK_WEBHOOK"
	envAddress   = "CRAYONKAT_WEBHOOK_URL"
	envTopic     = "CRAYONKAT_NTFY_TOPIC"
	envNtfyToken = "CRAYONKAT_NTFY_TOKEN"
)

// fromEnv returns the settings from the environment. Channel is empty when
// there are none.
func fromEnv() (Settings, error) {
	s := Settings{
		Discord:  DiscordSettings{os.Getenv(envWebhook)},
		Slack:    SlackSettings{os.Getenv(envSlack)},
		Telegram: TelegramSettings{os.Getenv(envToken), os.Getenv(envChat)},
		Webhook:  WebhookSettings{os.Getenv(envAddress)},
		Ntfy:     NtfySettings{os.Getenv(envTopic), os.Getenv(envNtfyToken)},
	}
	for _, ch := range []string{OnDiscord, OnSlack, OnTelegram, OnWebhook, OnNtfy} {
		if !s.Saved(ch) {
			continue
		}
		if s.Channel != "" {
			return s, fmt.Errorf("alerts can go to only one channel, but the environment variables are set for %s and %s", s.Channel, ch)
		}
		s.Channel = ch
	}
	return s, nil
}

// Control changes the settings while the program runs, and remembers them.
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
// path. No file means alerts are off, and so does a damaged one: the checks go
// on without them. A copy of it is kept, because the next save replaces it.
func NewControl(alerter *Alerter, path string) (*Control, error) {
	c := &Control{alerter: alerter, path: path}
	var err error
	if c.settings, err = fromEnv(); err != nil {
		return nil, err
	}
	c.FromEnv = c.settings.Channel != ""
	if !c.FromEnv {
		if err := c.load(); err != nil {
			return nil, err
		}
	}
	send, err := c.settings.send()
	if err != nil {
		return nil, err
	}
	alerter.Use(send)
	return c, nil
}

// load reads the settings file. It only fails if the file can't be read or a
// damaged one can't be copied.
func (c *Control) load() error {
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var s Settings
	if err = json.Unmarshal(b, &s); err == nil {
		_, err = s.send() // Someone may have edited it.
	}
	if err == nil {
		s.Damaged = s.Damaged && s.Channel == ""
		c.settings = s
		return nil
	}
	c.settings.Damaged = true
	slog.Error("alert settings damaged", "file", c.path, "copy", c.path+".damaged", "err", err)
	if err := files.Replace(c.path+".damaged", b); err != nil {
		return fmt.Errorf("keep a copy of the damaged %s: %w", c.path, err)
	}
	return nil
}

// send checks the settings and returns how alerts go out with them, or nil
// when none should.
func (s Settings) send() (SendFunc, error) {
	ch, err := s.channel()
	if err != nil {
		return nil, err
	}
	if err := s.Messages.check(); err != nil {
		return nil, err
	}
	if ch == nil || s.Paused {
		return nil, nil
	}
	return func(ctx context.Context, due Due) error {
		return ch.Send(ctx, Alert{Text: s.Messages.about(due, time.Now()), Due: due})
	}, nil
}

// Settings returns the current settings.
func (c *Control) Settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// Damaged says that the settings file couldn't be used, so alerts are off until
// someone sets them up again.
func (c *Control) Damaged() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings.Damaged
}

// Failing returns why the last alert couldn't be sent, or nil.
func (c *Control) Failing() error { return c.alerter.Failing() }

// Update changes the settings, stores them and uses them right away. If the
// result can't be used or stored, nothing changes. change gets the newest
// settings and nothing else can change them meanwhile, so it should only touch
// what it's about.
func (c *Control) Update(change func(*Settings)) error {
	if c.FromEnv {
		return errors.New("alerts are set up with environment variables, so change them there")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.settings
	change(&s)
	s.Damaged = s.Damaged && s.Channel == ""
	send, err := s.send()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err == nil {
		// The file has secrets in it. Replace makes a new one private.
		err = files.Replace(c.path, append(b, '\n'))
	}
	if err != nil {
		return fmt.Errorf("save alert settings: %w", err)
	}
	c.settings = s
	c.alerter.Use(send)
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

// Test sends an example of the alerts, with changes that don't have to be
// saved yet. It works while alerts are paused too.
func (c *Control) Test(ctx context.Context, change func(*Settings)) error {
	s := c.Settings()
	if !c.FromEnv {
		change(&s)
	}
	ch, err := s.channel()
	if err != nil {
		return err
	}
	if err := s.Messages.check(); err != nil {
		return err
	}
	if ch == nil {
		return errors.New("set up a channel first, so there's somewhere to send the test")
	}
	now := time.Now()
	site := history.OutageEvent{Name: "Example site", Start: now.Add(-12 * time.Minute), Reason: probe.ReasonTimeout}
	back := site
	back.End, back.DownSent = now, true
	due := Due{Outages: []history.OutageEvent{site, back}}
	text := "This is a test from CrayonKat. Nothing is wrong. Alerts look like this:\n\n" + s.Messages.about(due, now)
	return ch.Send(ctx, Alert{Text: text, Due: due, Test: true})
}
