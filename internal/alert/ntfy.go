package alert

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/history"
)

// ntfyPublic is the public one, for a topic without an address.
const ntfyPublic = "https://ntfy.sh/"

// maxNtfy is how many bytes a message can have. ntfy.sh refuses a longer one with
// a 500, although its docs say that it becomes a file (tried 2026-12-23).
const maxNtfy = 4096

// Ntfy sends push messages to every phone that follows a topic.
type Ntfy struct {
	server *url.URL // With the token as the password, if there is one.
	topic  string
}

var (
	topicShape = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)
	// A token goes into a header, so no spaces or line breaks.
	ntfyTokenShape = regexp.MustCompile(`^[!-~]*$`)
)

// NewNtfy takes a topic on ntfy.sh, or the address of one on any server. Only
// servers with a login need a token. It doesn't contact ntfy, see Check.
func NewNtfy(topic, token string) (*Ntfy, error) {
	address := topic
	if topicShape.MatchString(topic) {
		address = ntfyPublic + topic
	}
	// Without the topic: on ntfy.sh, whoever knows it can read along.
	wrong := &InvalidError{"topic", errors.New("the ntfy topic is missing or can't be used. It should look like my-topic or https://ntfy.example.com/my-topic")}
	u, err := parseAddress(address)
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, wrong
	}
	name := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
	if !topicShape.MatchString(name) {
		return nil, wrong
	}
	if !ntfyTokenShape.MatchString(token) {
		return nil, &InvalidError{"ntfy-token", errors.New("the ntfy token can't contain spaces. It should look like tk_abc123")}
	}
	server := &url.URL{Scheme: u.Scheme, User: u.User, Host: u.Host, Path: "/"}
	if token != "" {
		server.User = url.UserPassword("", token) // ntfy takes it like that.
	}
	return &Ntfy{server: server, topic: name}, nil
}

// Check asks if the server is there. It can't ask about the topic or the token
// without sending something.
func (n *Ntfy) Check(ctx context.Context) error {
	resp, err := request(ctx, http.MethodGet, n.server.JoinPath("v1/health").String(), nil)
	if err != nil {
		return ownWords("the ntfy server", err)
	}
	return resp.Body.Close()
}

// Send sends a push message. A site that's down gets the attention of the
// phone, everything else is a normal notification.
func (n *Ntfy) Send(ctx context.Context, a Alert) error {
	const normal, high = 3, 4
	priority := normal
	if slices.ContainsFunc(a.Due.Outages, func(o history.OutageEvent) bool { return o.End.IsZero() }) {
		priority = high
	}
	resp, err := request(ctx, http.MethodPost, n.server.String(), map[string]any{
		"topic": n.topic, "title": "CrayonKat", "message": fitBytes(a.Text, maxNtfy), "priority": priority,
	})
	if err != nil {
		return ownWords("the ntfy server", err)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code/100 == 2:
		return nil
	case code/100 == 3:
		return errors.New("the ntfy server points to another address. Use that address instead")
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return errors.New("ntfy didn't accept messages for this topic. Check the topic and the token")
	case code == http.StatusTooManyRequests:
		return retryAfter(resp, errors.New("ntfy received too many messages from this network. Try again later"))
	default:
		return retryAfter(resp, fmt.Errorf("ntfy answered %d %s", code, http.StatusText(code)))
	}
}

// fitBytes shortens s to a length in bytes, without cutting a letter in half.
func fitBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const dots = "…"
	n -= len(dots)
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + dots
}
