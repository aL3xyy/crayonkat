package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// discordAPI is a variable so tests can use a server of their own.
var discordAPI = "https://discord.com"

// Discord sends messages to one channel, through a webhook.
type Discord struct{ path, secret string }

// webhookShape also takes the addresses of Discord's test versions. Only the
// path is used, so a message can't be sent to any other server.
var webhookShape = regexp.MustCompile(`^https://(?:ptb\.|canary\.)?discord(?:app)?\.com(/api/(?:v\d+/)?webhooks/\d+/([A-Za-z0-9_-]+))$`)

// maxDiscord is how long a message can be.
const maxDiscord = 2000

// NewDiscord checks that the webhook link looks right. It doesn't contact
// Discord, see Check.
func NewDiscord(webhook string) (*Discord, error) {
	m := webhookShape.FindStringSubmatch(webhook)
	if m == nil {
		// Without the link: whoever has it can write to the channel.
		return nil, &InvalidError{"webhook", errors.New("the Discord webhook link is missing or incomplete. It should look like https://discord.com/api/webhooks/123/abc")}
	}
	return &Discord{path: m[1], secret: m[2]}, nil
}

// Check asks Discord if the webhook exists, without sending a message.
func (d *Discord) Check(ctx context.Context) error {
	return d.call(ctx, http.MethodGet, nil)
}

// Discord would turn *shop* into slanted text, [shop](link) into a link, and a
// line that starts with # into a heading.
var (
	markdown  = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "[", `\[`, "<", `\<`)
	lineStart = regexp.MustCompile(`(?m)^([ \t]*)([#>-])`)
)

// escape makes text show up the way it's written.
func escape(text string) string {
	return lineStart.ReplaceAllString(markdown.Replace(text), `$1\$2`)
}

// Send sends a text message.
func (d *Discord) Send(ctx context.Context, a Alert) error {
	return d.call(ctx, http.MethodPost, map[string]any{
		"content": fit(escape(a.Text), maxDiscord),
		// Or a site named @everyone would ring every phone on the server.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"flags":            1 << 2, // No preview of sites named like their address.
	})
}

func (d *Discord) call(ctx context.Context, method string, args map[string]any) error {
	resp, err := request(ctx, method, discordAPI+d.path, args)
	if err != nil {
		return clean(err, d.secret)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}

	var answer struct {
		Message    string  `json:"message"`
		RetryAfter float64 `json:"retry_after"` // Seconds.
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("discord answered %s without a readable reason", resp.Status)
	}
	var hint string
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		hint = " (the webhook link is wrong, or the webhook was deleted)"
	}
	err = clean(fmt.Errorf("discord answered %d: %s%s", resp.StatusCode, answer.Message, hint), d.secret)
	if answer.RetryAfter > 0 {
		return &WaitError{For: time.Duration(answer.RetryAfter * float64(time.Second)), Err: err}
	}
	return err
}

// fit shortens s to a length in UTF-16 units, where most emoji count as two.
// That's the strictest way to count, so the message always gets through.
func fit(s string, units int) string {
	if len(utf16.Encode([]rune(s))) <= units {
		return s
	}
	n := 1 // For the dots.
	for i, r := range s {
		if n += utf16.RuneLen(r); n > units {
			return s[:i] + "…"
		}
	}
	return s
}
