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
var channelNames = map[string]string{alert.OnDiscord: "Discord", alert.OnTelegram: "Telegram"}

type alertsPage struct {
	Nav     nav
	On      string // name of the channel in use, or empty
	FromEnv bool
	Failing string // why the last alert couldn't be sent

	// The form. What's saved is never sent to the browser, only whether
	// there is something.
	Channel              string
	Webhook, Token, Chat string
	HasWebhook, HasToken bool

	answer
}

// answer is how saving or testing went. Field says which field Message is
// about, if it's about one.
type answer struct {
	OK      bool   `json:"ok"`
	Field   string `json:"field,omitempty"` // "webhook", "token" or "chat"
	Message string `json:"message"`
}

func (a *admin) alertsPage(w http.ResponseWriter, _ *http.Request) {
	a.renderAlerts(w, a.alerts.Settings(), alert.Settings{}, answer{}, http.StatusOK)
}

// renderAlerts shows form, with the secrets in typed filled in: those aren't
// saved yet, so they'd have to be typed again.
func (a *admin) renderAlerts(w http.ResponseWriter, form, typed alert.Settings, ans answer, code int) {
	saved := a.alerts.Settings()
	p := alertsPage{
		Nav: nav{Active: "alerts", Admin: true}, On: channelNames[saved.Channel], FromEnv: a.alerts.FromEnv,
		Channel: form.Channel, Webhook: typed.Discord.Webhook, Token: typed.Telegram.Token, Chat: form.Telegram.Chat,
		HasWebhook: saved.Discord.Webhook != "", HasToken: saved.Telegram.Token != "",
		answer: ans,
	}
	if saved == (alert.Settings{}) && form.Channel == "" && code == http.StatusOK {
		p.Channel = alert.OnDiscord // The first visit starts with the easiest one.
	}
	if err := a.alerts.Failing(); err != nil {
		p.Failing = err.Error()
	}
	render(w, "alerts", p, code)
}

// alertsForm returns what was typed, and the settings that makes: an empty
// secret means the saved one, because the page never shows it.
func (a *admin) alertsForm(r *http.Request) (typed, full alert.Settings) {
	field := func(name string) string { return strings.TrimSpace(r.FormValue(name)) }
	typed = alert.Settings{
		Channel:  field("channel"),
		Discord:  alert.DiscordSettings{Webhook: field("webhook")},
		Telegram: alert.TelegramSettings{Token: field("token"), Chat: field("chat")},
	}
	full = a.alerts.Settings()
	if full.Channel = typed.Channel; a.alerts.FromEnv {
		return typed, a.alerts.Settings() // Only testing is possible.
	}
	// The other channel's fields are hidden, so they're left alone.
	switch typed.Channel {
	case alert.OnDiscord:
		full.Discord.Webhook = cmp.Or(typed.Discord.Webhook, full.Discord.Webhook)
	case alert.OnTelegram:
		full.Telegram.Token = cmp.Or(typed.Telegram.Token, full.Telegram.Token)
		full.Telegram.Chat = typed.Telegram.Chat
	}
	return typed, full
}

func (a *admin) saveAlerts(w http.ResponseWriter, r *http.Request) {
	typed, full := a.alertsForm(r)
	if err := a.alerts.Save(full); err != nil {
		a.alertsFailed(w, r, typed, full, err)
		return
	}
	if !wantsJSON(r) {
		http.Redirect(w, r, "/admin/alerts", http.StatusSeeOther)
		return
	}
	msg := "Saved. Alerts are off."
	if full.Channel != "" {
		msg = "Saved. Alerts go to " + channelNames[full.Channel] + " from now on."
	}
	writeJSON(w, answer{OK: true, Message: msg}, http.StatusOK)
}

func (a *admin) testAlerts(w http.ResponseWriter, r *http.Request) {
	typed, full := a.alertsForm(r)
	ctx, cancel := context.WithTimeout(r.Context(), alertTimeout)
	defer cancel()
	if err := alert.Test(ctx, full); err != nil {
		a.alertsFailed(w, r, typed, full, err)
		return
	}
	ans := answer{OK: true, Message: "Sent. Look for it on " + channelNames[full.Channel] + "."}
	if wantsJSON(r) {
		writeJSON(w, ans, http.StatusOK)
		return
	}
	a.renderAlerts(w, full, typed, ans, http.StatusOK)
}

// alertsFailed shows why saving or testing didn't work.
func (a *admin) alertsFailed(w http.ResponseWriter, r *http.Request, typed, full alert.Settings, err error) {
	ans := answer{Message: sentence(err)}
	var ie *alert.InvalidError
	if errors.As(err, &ie) {
		ans.Field = ie.Field
	}
	if wantsJSON(r) {
		writeJSON(w, ans, http.StatusUnprocessableEntity)
		return
	}
	a.renderAlerts(w, full, typed, ans, http.StatusUnprocessableEntity)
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
