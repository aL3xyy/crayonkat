package alert

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// telegramAPI is a variable so tests can use a server of their own.
var telegramAPI = "https://api.telegram.org"

// Telegram sends messages as a bot.
type Telegram struct{ token, chat string }

// tokenShape is what every bot token looks like: the bot's id and a secret.
var tokenShape = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]+$`)

// NewTelegram checks that the settings look right. It doesn't contact
// Telegram, see Check.
func NewTelegram(token, chat string) (*Telegram, error) {
	// The errors never show the token: they end up in logs.
	if !tokenShape.MatchString(token) {
		return nil, &InvalidError{"token", errors.New("the Telegram token is missing or incomplete. It should look like 123456:ABC-def")}
	}
	if chat == "" {
		return nil, &InvalidError{"chat", errors.New("the Telegram chat id is missing")}
	}
	return &Telegram{token: token, chat: chat}, nil
}

// Check asks Telegram if the token works and the bot knows the chat, without
// sending a message.
func (t *Telegram) Check(ctx context.Context) error {
	return t.call(ctx, "getChat", map[string]any{"chat_id": t.chat}, nil)
}

// Send sends a plain text message.
func (t *Telegram) Send(ctx context.Context, a Alert) error {
	return t.call(ctx, "sendMessage", map[string]any{
		"chat_id": t.chat,
		"text":    a.Text,
		// A site named like its address would get a preview of the site.
		"link_preview_options": map[string]any{"is_disabled": true},
	}, nil)
}

// FindChat returns the name of the bot behind token and the last chat that
// wrote to it. The chat is the zero value when nobody has yet.
func FindChat(ctx context.Context, token string) (bot string, chat Chat, err error) {
	t, err := NewTelegram(token, "none yet")
	if err != nil {
		return "", Chat{}, err
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := t.call(ctx, "getMe", nil, &me); err != nil {
		return "", Chat{}, err
	}
	type message struct {
		Chat struct {
			ID        int64  `json:"id"`
			Title     string `json:"title"` // Groups and channels.
			FirstName string `json:"first_name"`
		} `json:"chat"`
	}
	var updates []struct {
		Message     *message `json:"message"`
		ChannelPost *message `json:"channel_post"`
	}
	if err := t.call(ctx, "getUpdates", nil, &updates); err != nil {
		return "", Chat{}, err
	}
	for _, u := range slices.Backward(updates) {
		if m := cmp.Or(u.Message, u.ChannelPost); m != nil {
			return me.Username, Chat{strconv.FormatInt(m.Chat.ID, 10), cmp.Or(m.Chat.Title, m.Chat.FirstName)}, nil
		}
	}
	return me.Username, Chat{}, nil
}

// Chat is a Telegram chat.
type Chat struct{ ID, Name string }

// call puts what the method returns into result, unless that's nil.
func (t *Telegram) call(ctx context.Context, method string, args map[string]any, result any) error {
	resp, err := request(ctx, http.MethodPost, telegramAPI+"/bot"+t.token+"/"+method, args)
	if err != nil {
		return clean(err, t.token)
	}
	defer resp.Body.Close()

	var answer struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"` // Seconds.
		} `json:"parameters"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer)
	if err != nil {
		return fmt.Errorf("telegram answered %s without a readable reason", resp.Status)
	}
	if answer.OK {
		if result == nil {
			return nil
		}
		return json.Unmarshal(answer.Result, result)
	}
	var hint string
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound:
		hint = " (check the token)"
	case strings.Contains(answer.Description, "chat not found"):
		hint = " (check the chat id, and press Start in the chat with your bot)"
	}
	err = clean(fmt.Errorf("telegram answered %d: %s%s", resp.StatusCode, answer.Description, hint), t.token)
	if s := answer.Parameters.RetryAfter; s > 0 {
		return &WaitError{For: time.Duration(s) * time.Second, Err: err}
	}
	return err
}
