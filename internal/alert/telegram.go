package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// telegramAPI is a variable so tests can use a server of their own.
var telegramAPI = "https://api.telegram.org"

// Telegram sends messages as a bot.
type Telegram struct {
	token, chat string
	client      *http.Client
}

// tokenShape is what every bot token looks like: the bot's id and a secret.
var tokenShape = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]+$`)

// NewTelegram checks that the settings look right. It doesn't contact
// Telegram, see Check.
func NewTelegram(token, chat string) (*Telegram, error) {
	// The errors never show the token: they end up in logs.
	if !tokenShape.MatchString(token) {
		return nil, errors.New("the Telegram token is missing or incomplete, it looks like 123456:ABC-def")
	}
	if chat == "" {
		return nil, errors.New("the Telegram chat id is missing")
	}
	return &Telegram{token: token, chat: chat, client: &http.Client{
		Timeout: 10 * time.Second,
		// Following one could hand the address, and so the token, to
		// another server.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Check asks Telegram if the token works and the bot knows the chat, without
// sending a message.
func (t *Telegram) Check(ctx context.Context) error {
	return t.call(ctx, "getChat", map[string]any{"chat_id": t.chat})
}

// Send sends a plain text message.
func (t *Telegram) Send(ctx context.Context, text string) error {
	return t.call(ctx, "sendMessage", map[string]any{
		"chat_id": t.chat,
		"text":    text,
		// A site named like its address would get a preview of the site.
		"link_preview_options": map[string]any{"is_disabled": true},
	})
}

// WaitError means that the receiver wants a break before the next message.
type WaitError struct {
	For time.Duration
	Err error
}

func (e *WaitError) Error() string { return e.Err.Error() }

func (e *WaitError) Unwrap() error { return e.Err }

func (t *Telegram) call(ctx context.Context, method string, args map[string]any) error {
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPI+"/bot"+t.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return t.clean(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return t.clean(err)
	}
	defer resp.Body.Close()

	var answer struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"` // Seconds.
		} `json:"parameters"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer)
	if err != nil {
		return t.clean(fmt.Errorf("telegram answered %s without a readable reason", resp.Status))
	}
	if answer.OK {
		return nil
	}
	err = t.clean(fmt.Errorf("telegram answered %d: %s", resp.StatusCode, answer.Description))
	if s := answer.Parameters.RetryAfter; s > 0 {
		return &WaitError{For: time.Duration(s) * time.Second, Err: err}
	}
	return err
}

// clean takes the token out of an error. It's part of the address, and Go's
// errors show the whole address.
func (t *Telegram) clean(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return errors.New(strings.ReplaceAll(err.Error(), t.token, "<token>"))
}
