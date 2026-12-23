package alert

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	slackSecret = "s3cretSlackHook"
	slackHook   = "https://hooks.slack.com/services/T000/B000/" + slackSecret
)

func fakeSlack(t *testing.T, code int, answer string) (request *http.Request, body *map[string]any) {
	t.Helper()
	request, body = new(http.Request), new(map[string]any)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request.Method, request.URL = r.Method, r.URL
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			t.Error(err)
		}
		if code == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "30")
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	old := slackAPI
	slackAPI = srv.URL
	t.Cleanup(func() { slackAPI = old })
	return request, body
}

func slackOf(t *testing.T) *Slack {
	t.Helper()
	s, err := NewSlack(slackHook)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSlackSend(t *testing.T) {
	r, body := fakeSlack(t, http.StatusOK, "ok")
	if err := slackOf(t).Send(t.Context(), Alert{Text: "🔴 <!channel> *Tom & Co* is down"}); err != nil {
		t.Fatal(err)
	}
	if want := "/services/T000/B000/" + slackSecret; r.Method != "POST" || r.URL.Path != want {
		t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.Path, want)
	}
	// Nobody is pinged, whatever a site is called.
	if want := "🔴 &lt;!channel&gt; *Tom &amp; Co* is down"; (*body)["text"] != want {
		t.Errorf("text = %q, want %q", (*body)["text"], want)
	}
	for _, k := range []string{"mrkdwn", "unfurl_links", "unfurl_media"} {
		if (*body)[k] != false {
			t.Errorf("%s = %v, want false", k, (*body)[k])
		}
	}
}

// An empty message is refused, but only after Slack knows the link is right.
func TestSlackCheck(t *testing.T) {
	for answer, ok := range map[string]bool{"no_text": true, "invalid_payload": true, "channel_is_archived": false} {
		_, body := fakeSlack(t, http.StatusBadRequest, answer)
		if err := slackOf(t).Check(t.Context()); (err == nil) != ok {
			t.Errorf("Check with %s = %v, want it to work: %v", answer, err, ok)
		}
		if (*body)["text"] != "" {
			t.Errorf("Check sent the text %v, want an empty one", (*body)["text"])
		}
	}
}

func TestSlackErrors(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		answer   string
		want     string
		wantWait time.Duration
	}{
		{"deleted", 404, "no_service", "404: no_service (the webhook link is wrong", 0},
		{"wrong secret", 403, "invalid_token", "the webhook link is wrong", 0},
		{"archived", 410, "channel_is_archived", "(the channel is archived", 0},
		{"blocked", 403, "action_prohibited", "(your Slack workspace admin doesn't allow this)", 0},
		{"too fast", 429, "rate_limited", "429: rate_limited", 30 * time.Second},
		{"not slack", 502, "<html>bad gateway", "without a readable reason", 0},
		{"a redirect isn't followed", 302, "", "302", 0},
		{"repeats the secret", 400, "bad " + slackSecret, "400", 0},
		// A send that's refused for its text is an error, unlike in Check.
		{"no text", 400, "no_text", "400: no_text", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeSlack(t, tt.code, tt.answer)
			err := slackOf(t).Send(t.Context(), Alert{Text: "hi"})
			check(t, err, tt.want, tt.wantWait)
			if strings.Contains(err.Error(), slackSecret) {
				t.Errorf("error shows the secret: %v", err)
			}
		})
	}
	t.Run("nobody there", func(t *testing.T) {
		old := slackAPI
		slackAPI = "http://127.0.0.1:1"
		defer func() { slackAPI = old }()
		err := slackOf(t).Send(t.Context(), Alert{Text: "hi"})
		check(t, err, "refused", 0)
		if strings.Contains(err.Error(), slackSecret) {
			t.Errorf("error shows the secret: %v", err)
		}
	})
}

func TestNewSlack(t *testing.T) {
	for link, ok := range map[string]bool{
		slackHook: true,
		"":        false,
		"http://hooks.slack.com/services/T0/B0/a":               false,
		"https://evil.example/services/T0/B0/a":                 false,
		"https://hooks.slack.com.evil.example/services/T0/B0/a": false,
		"https://hooks.slack.com/services/T0/B0/a/../../x":      false,
		"https://hooks.slack.com/services/T0/B0/a?x=1":          false,
		"https://hooks.slack.com/services/T0/B0":                false,
		"https://hooks.slack.com/triggers/T0/1/a":               false,
		"https://example.slack.com/archives/C0":                 false,
	} {
		_, err := NewSlack(link)
		if (err == nil) != ok {
			t.Errorf("NewSlack(%q) = %v, want it to work: %v", link, err, ok)
		}
	}
}
