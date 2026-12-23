package alert

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// slackAPI is a variable so tests can use a server of their own.
var slackAPI = "https://hooks.slack.com"

// Slack sends messages to one channel, through an incoming webhook.
type Slack struct{ path, secret string }

// slackShape is an incoming webhook. Only the path is used, so a message can't
// be sent to any other server.
var slackShape = regexp.MustCompile(`^https://hooks\.slack\.com(/services/\w+/\w+/(\w+))$`)

// NewSlack checks that the webhook link looks right. It doesn't contact Slack,
// see Check.
func NewSlack(webhook string) (*Slack, error) {
	m := slackShape.FindStringSubmatch(webhook)
	if m == nil {
		// Without the link: whoever has it can write to the channel.
		return nil, &InvalidError{"slack", errors.New("the Slack webhook link is missing or incomplete, it looks like https://hooks.slack.com/services/T123/B123/abc")}
	}
	return &Slack{path: m[1], secret: m[2]}, nil
}

// Check asks Slack if the webhook works, without a message in the channel.
// There's no question for that, so it sends an empty text. Slack looks at the
// link first, so when it only complains about the text, the link is fine.
func (s *Slack) Check(ctx context.Context) error {
	reason, err := s.post(ctx, "")
	if reason == "no_text" || reason == "invalid_payload" {
		return nil
	}
	return err
}

// slackEscape covers the only characters that mean something to Slack once
// formatting is off. <!channel> would ring every phone in the channel.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Send sends a text message. Slack takes far longer ones than we write.
func (s *Slack) Send(ctx context.Context, text string) error {
	_, err := s.post(ctx, text)
	return err
}

// slackReason is how Slack says what's wrong: one word, as plain text.
var slackReason = regexp.MustCompile(`^[a-z_]{1,60}$`)

// slackHints explain the reasons that people can do something about.
var slackHints = map[string]string{
	"no_service":                        "the webhook link is wrong, or the webhook was deleted",
	"no_active_hooks":                   "the webhook link is wrong, or the webhook was deleted",
	"no_team":                           "the webhook link is wrong, or the webhook was deleted",
	"invalid_token":                     "the webhook link is wrong, or the webhook was deleted",
	"channel_not_found":                 "the channel was deleted, make a webhook for another one",
	"channel_is_archived":               "the channel is archived, make a webhook for another one",
	"action_prohibited":                 "an admin of the workspace doesn't allow it",
	"posting_to_general_channel_denied": "an admin of the workspace doesn't allow it in this channel",
}

// post also returns Slack's word for what's wrong, if it said one.
func (s *Slack) post(ctx context.Context, text string) (reason string, err error) {
	resp, err := request(ctx, http.MethodPost, slackAPI+s.path, map[string]any{
		"text":   slackEscape.Replace(text),
		"mrkdwn": false, // Or *shop* would be bold.
		// No preview of sites named like their address.
		"unfurl_links": false,
		"unfurl_media": false,
	})
	if err != nil {
		return "", clean(err, s.secret)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return "", nil
	}

	// Anything else than a word is a page from some server on the way.
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if reason = strings.TrimSpace(string(b)); slackReason.MatchString(reason) {
		err = fmt.Errorf("slack answered %d: %s", resp.StatusCode, reason)
		if hint := slackHints[reason]; hint != "" {
			err = fmt.Errorf("%w (%s)", err, hint)
		}
	} else {
		reason, err = "", fmt.Errorf("slack answered %s without a readable reason", resp.Status)
	}
	if wait, _ := strconv.Atoi(resp.Header.Get("Retry-After")); wait > 0 {
		err = &WaitError{For: time.Duration(wait) * time.Second, Err: err}
	}
	return reason, err
}
