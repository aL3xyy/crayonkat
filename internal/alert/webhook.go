package alert

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Webhook posts alerts as JSON to an address the user picked, for programs
// and services CrayonKat doesn't know. docs/usage.md describes the JSON.
type Webhook struct{ address *url.URL }

// NewWebhook checks that the address can be used. It doesn't contact anyone.
// Unlike with the other channels it can be any server, also one at home without
// https.
func NewWebhook(address string) (*Webhook, error) {
	u, err := parseAddress(address)
	if err != nil {
		// Without the address: it can have a password or a key in it.
		return nil, &InvalidError{"address", errors.New("the webhook address is missing or incomplete. It should look like https://example.com/hook")}
	}
	return &Webhook{u}, nil
}

// parseAddress takes the address of any server. The error says nothing about
// which part is wrong.
func parseAddress(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" {
		return nil, errors.New("not an address")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("not an address")
		}
	}
	return u, nil
}

// Check has nothing to ask. Nobody knows what a request would set off there, so
// a wrong address shows up with the first message.
func (w *Webhook) Check(context.Context) error { return nil }

// ownWords says in our own words why nothing was sent. Go's errors can have
// any part of the address in them, or what the server answered. Each part can
// be the secret, so nothing of them is passed on.
func ownWords(server string, err error) error {
	var timeout net.Error
	var name *net.DNSError
	var cert *tls.CertificateVerificationError
	var dial *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("there was no answer in time. Check your internet connection")
	case errors.As(err, &name):
		return fmt.Errorf("the host name of %s can't be found", server)
	case errors.As(err, &cert):
		return fmt.Errorf("the certificate of %s isn't valid", server)
	case errors.Is(err, http.ErrSchemeMismatch):
		return fmt.Errorf("%s doesn't support https at this address, only http", server)
	case errors.As(err, &dial) && dial.Op == "dial":
		return fmt.Errorf("can't connect to %s", server)
	}
	return fmt.Errorf("%s didn't send an answer CrayonKat could read", server)
}

// webhookEvent is one thing that happened. Other people's programs read it:
// add fields if needed, but don't rename any.
type webhookEvent struct {
	Type    string    `json:"type"` // "down", "up" or "certificate"
	Name    string    `json:"name"`
	Reason  string    `json:"reason,omitzero"` // For down and up, like "TIMEOUT".
	Since   time.Time `json:"since,omitzero"`  // When it went down.
	Until   time.Time `json:"until,omitzero"`  // When it was back, for up.
	Expires time.Time `json:"expires,omitzero"`
}

// Send posts the text, and what it's about in a form that programs can read.
func (w *Webhook) Send(ctx context.Context, a Alert) error {
	events := []webhookEvent{} // Not nil, or it would be null in the JSON.
	for _, o := range a.Due.Outages {
		ev := webhookEvent{Type: "down", Name: o.Name, Reason: string(o.Reason), Since: o.Start.UTC()}
		if !o.End.IsZero() {
			ev.Type, ev.Until = "up", o.End.UTC()
		}
		events = append(events, ev)
	}
	for _, c := range a.Due.Certs {
		events = append(events, webhookEvent{Type: "certificate", Name: c.Name, Expires: c.Expiry.UTC()})
	}
	resp, err := request(ctx, http.MethodPost, w.address.String(), map[string]any{
		"text": a.Text, "test": a.Test, "events": events,
	})
	if err != nil {
		return ownWords("the webhook's server", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode / 100 {
	case 2:
		return nil
	case 3:
		return errors.New("the webhook points to another address. Use that address instead")
	}
	// Not what the server wrote: it could repeat the address.
	return retryAfter(resp, fmt.Errorf("the webhook answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)))
}
