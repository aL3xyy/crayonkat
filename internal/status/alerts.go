package status

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/alert"
)

// This file is the dashboard's Alerts page. Its buttons post the form. The
// script on the page asks for JSON and shows the answer in place; without
// JavaScript the whole page comes back.

// alertTimeout leaves time to answer before the server's own 10 seconds.
const alertTimeout = 8 * time.Second

// channelNames is how the pages call each channel.
var channelNames = map[string]string{alert.OnDiscord: "Discord", alert.OnSlack: "Slack", alert.OnTelegram: "Telegram", alert.OnNtfy: "ntfy", alert.OnWebhook: "Webhook"}

// goesTo is a channel inside of a sentence, after "to".
func goesTo(channel string) string {
	if channel == alert.OnWebhook {
		return "your webhook"
	}
	return channelNames[channel]
}

type alertsPage struct {
	Nav     nav
	FromEnv bool
	Damaged bool   // the settings file was, so alerts are off
	Failing string // why the last alert couldn't be sent

	On                                      string // name of the channel in use, or empty
	To                                      string // the same inside of a sentence
	Paused                                  bool
	Discord, Slack, Telegram, Ntfy, Webhook channelRow

	// Form is what the fields show: what's saved without the secrets, or what
	// was just typed.
	Form        alert.Settings
	Standard    alert.Messages
	Suggestions []alert.Messages

	InTexts bool // answer is about the texts, not about the channel
	answer
}

// channelRow is one channel in the list.
type channelRow struct {
	ID, Name string
	Open     bool // its fields are showing
	Saved    bool
	InUse    bool
	Paused   bool
}

// State is what the row says at its end. A channel nobody set up says nothing.
func (c channelRow) State() string {
	switch {
	case c.InUse && c.Paused:
		return "Paused"
	case c.InUse:
		return "In use"
	case c.Saved:
		return "Saved"
	}
	return ""
}

// About says what the channel does, under its name.
func (c channelRow) About() string {
	switch c.ID {
	case alert.OnDiscord:
		return "Get alerts in a Discord channel."
	case alert.OnSlack:
		return "Get alerts in a Slack channel."
	case alert.OnTelegram:
		return "Get alerts in a Telegram chat."
	case alert.OnNtfy:
		return "Get alerts as notifications on your phone."
	}
	return "Send alerts to another app or service."
}

var standardTexts = alert.Messages{Down: alert.StandardDown, Up: alert.StandardUp}

var suggestedTexts = []alert.Messages{
	standardTexts,
	{Down: "{name} down: {reason}", Up: "{name} up after {duration}"},
	{Down: "{name} stopped responding at {since}. Reason: {reason}", Up: "{name} is working again. It was down for {duration}."},
}

// answer is how saving or testing went. Field says which field Message is
// about, if it's about one.
type answer struct {
	OK      bool   `json:"ok"`
	Field   string `json:"field,omitempty"` // see alert.InvalidError
	Message string `json:"message"`
}

func (a *admin) alertsPage(w http.ResponseWriter, r *http.Request) {
	a.renderAlerts(w, r, answer{}, http.StatusOK)
}

// renderAlerts shows the page with what was typed still in the fields, also
// the secrets: they aren't saved yet, so they'd have to be typed again.
func (a *admin) renderAlerts(w http.ResponseWriter, r *http.Request, ans answer, code int) {
	saved := a.alerts.Settings()
	form := saved
	form.Discord.Webhook, form.Slack.Webhook, form.Telegram.Token, form.Webhook.Address = "", "", "", "" // Never sent to the browser.
	form.Ntfy = alert.NtfySettings{}
	typedAlerts(r)(&form)
	row := func(id string) channelRow {
		return channelRow{
			ID: id, Name: channelNames[id],
			// Closed until someone clicks, except for the one that was just sent.
			Open:  r.PostFormValue("channel") == id,
			Saved: saved.Saved(id), InUse: saved.Channel == id, Paused: saved.Paused,
		}
	}
	p := alertsPage{
		Nav: a.nav(r, "alerts"), FromEnv: a.alerts.FromEnv,
		On: channelNames[saved.Channel], To: goesTo(saved.Channel), Paused: saved.Paused,
		Discord: row(alert.OnDiscord), Slack: row(alert.OnSlack), Telegram: row(alert.OnTelegram), Ntfy: row(alert.OnNtfy), Webhook: row(alert.OnWebhook),
		Form: form, Standard: standardTexts, Suggestions: suggestedTexts,
		InTexts: r.PostForm.Has("down"), answer: ans,
	}
	p.Damaged = a.alerts.Damaged()
	if err := a.alerts.Failing(); err != nil {
		p.Failing = err.Error()
	}
	render(w, "alerts", p, code)
}

// typedAlerts returns the change that the posted form asks for. The page has
// one form for the channel and one for the texts, and each only touches its
// own settings. An empty secret means the saved one, because the page never
// shows it.
func typedAlerts(r *http.Request) func(*alert.Settings) {
	// Not from the address, or a link could fill in someone else's webhook.
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	channel, texts := field("channel"), r.PostForm.Has("down")
	return func(s *alert.Settings) {
		if texts {
			s.Messages = alert.Messages{Down: field("down"), Up: field("up")}
		}
		if channel == "" {
			return
		}
		s.Channel = channel
		// The other channels' fields are hidden, so they're left alone.
		switch channel {
		case alert.OnDiscord:
			s.Discord.Webhook = cmp.Or(field("webhook"), s.Discord.Webhook)
		case alert.OnSlack:
			s.Slack.Webhook = cmp.Or(field("slack"), s.Slack.Webhook)
		case alert.OnTelegram:
			s.Telegram.Token = cmp.Or(field("token"), s.Telegram.Token)
			s.Telegram.Chat = field("chat")
		case alert.OnNtfy:
			// A new topic can be on another server, which mustn't get the
			// saved token.
			if topic := field("topic"); topic != "" {
				s.Ntfy = alert.NtfySettings{Topic: topic, Token: field("ntfy-token")}
			}
			s.Ntfy.Token = cmp.Or(field("ntfy-token"), s.Ntfy.Token)
		case alert.OnWebhook:
			s.Webhook.Address = cmp.Or(field("address"), s.Webhook.Address)
		}
	}
}

func (a *admin) saveAlerts(w http.ResponseWriter, r *http.Request) {
	a.updateAlerts(w, r, typedAlerts(r))
}

func (a *admin) pauseAlerts(w http.ResponseWriter, r *http.Request) {
	paused := r.PostFormValue("paused") == "true"
	a.updateAlerts(w, r, func(s *alert.Settings) { s.Paused = paused && s.Channel != "" })
}

func (a *admin) removeAlerts(w http.ResponseWriter, r *http.Request) {
	a.updateAlerts(w, r, func(s *alert.Settings) { s.Forget(r.PostFormValue("channel")) })
}

func (a *admin) updateAlerts(w http.ResponseWriter, r *http.Request, change func(*alert.Settings)) {
	if err := a.alerts.Update(change); err != nil {
		a.alertsFailed(w, r, err)
		return
	}
	if !wantsJSON(r) {
		http.Redirect(w, r, "/admin/alerts", http.StatusSeeOther)
		return
	}
	s := a.alerts.Settings()
	msg := "Saved. Alerts go to " + goesTo(s.Channel) + "."
	switch {
	case s.Channel == "":
		msg = "Saved. Alerts are off until you set up a channel."
	case s.Paused:
		msg = "Saved. Alerts are still paused."
	}
	writeJSON(w, answer{OK: true, Message: msg}, http.StatusOK)
}

func (a *admin) testAlerts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), alertTimeout)
	defer cancel()
	if err := a.alerts.Test(ctx, typedAlerts(r)); err != nil {
		a.alertsFailed(w, r, err)
		return
	}
	channel := cmp.Or(r.PostFormValue("channel"), a.alerts.Settings().Channel)
	ans := answer{OK: true, Message: "Sent. Check " + channelNames[channel] + " for the message."}
	if channel == alert.OnWebhook {
		ans.Message = "Sent. Your webhook accepted it."
	}
	if wantsJSON(r) {
		writeJSON(w, ans, http.StatusOK)
		return
	}
	a.renderAlerts(w, r, ans, http.StatusOK)
}

// alertsFailed shows why a change or a test didn't work.
func (a *admin) alertsFailed(w http.ResponseWriter, r *http.Request, err error) {
	ans := answer{Message: sentence(err)}
	var ie *alert.InvalidError
	if errors.As(err, &ie) {
		ans.Field = ie.Field
	}
	if wantsJSON(r) {
		writeJSON(w, ans, http.StatusUnprocessableEntity)
		return
	}
	a.renderAlerts(w, r, ans, http.StatusUnprocessableEntity)
}

// findChat looks up the Telegram chat that last wrote to the bot, so nobody
// has to find its id. The page asks again until there is one.
func (a *admin) findChat(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), alertTimeout)
	defer cancel()
	bot, chat, err := alert.FindChat(ctx, strings.TrimSpace(r.FormValue("token")))
	if err != nil {
		writeJSON(w, map[string]string{"error": sentence(err)}, http.StatusUnprocessableEntity)
		return
	}
	writeJSON(w, map[string]string{"bot": bot, "id": chat.ID, "name": chat.Name}, http.StatusOK)
}

// sentence is an error as a person would start it.
func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:]
}

func wantsJSON(r *http.Request) bool { return r.Header.Get("Accept") == "application/json" }

func writeJSON(w http.ResponseWriter, v any, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write answer", "err", err) // The browser went away.
	}
}
