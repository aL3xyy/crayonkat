package tunnel

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// account is a free one at Cloudflare, only for this PC. There's no name, email
// or password in it.
type account struct {
	ID       string    `json:"id,omitempty"`
	Token    string    `json:"token,omitempty"` // To ask about the account.
	Key      string    `json:"key,omitempty"`   // This PC's private one.
	Peer     string    `json:"peer,omitempty"`  // Cloudflare's public one.
	V4       string    `json:"v4,omitempty"`    // This PC's addresses inside the tunnel.
	V6       string    `json:"v6,omitempty"`
	Accepted time.Time `json:"accepted,omitzero"` // Cloudflare's terms.
}

const (
	registerURL = "https://api.cloudflareclient.com/v0a1922/reg"
	apiWithin   = 15 * time.Second
)

// check says why an account can't be used. The helper with admin rights relies on
// it.
func (a account) check() error {
	if _, err := keyBytes(a.Key); err != nil {
		return err
	}
	if _, err := keyBytes(a.Peer); err != nil {
		return err
	}
	four, err := netip.ParseAddr(a.V4)
	if err != nil || !four.Is4() {
		return errors.New("no IPv4 address for the tunnel")
	}
	six, err := netip.ParseAddr(a.V6)
	if err != nil || !six.Is6() || six.Is4In6() || six.Zone() != "" {
		return errors.New("no IPv6 address for the tunnel")
	}
	return nil
}

func keyBytes(s string) ([]byte, error) {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, errors.New("not a key for the tunnel")
	}
	return b, nil
}

func load(path string) account {
	var a account
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &a)
	}
	if err == nil && a.ID != "" {
		err = a.check()
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("saved account for the tunnel unreadable", "file", path, "err", err)
		}
		return account{}
	}
	return a
}

func (a account) save(path string) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return files.Replace(path, data)
}

// registerAt makes a new account. The private key never leaves this PC.
func registerAt(ctx context.Context, url string) (account, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return account{}, err
	}
	now := time.Now().UTC()
	body, err := json.Marshal(map[string]string{
		"key": base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),
		"tos": now.Format(time.RFC3339), "type": "PC", "model": "PC", "locale": "en_US",
	})
	if err != nil {
		return account{}, err
	}
	code, reply, err := ask(ctx, http.MethodPost, url, "", body)
	if err != nil {
		slog.Warn("get an account for the tunnel", "err", err)
		return account{}, errNoAnswer
	}
	if code != http.StatusOK {
		slog.Warn("get an account for the tunnel", "status", code)
		return account{}, errRefused
	}
	var r struct {
		ID, Token string
		Config    struct {
			Peers []struct {
				PublicKey string `json:"public_key"`
			}
			Interface struct {
				Addresses struct{ V4, V6 string }
			}
		}
	}
	if err := json.Unmarshal(reply, &r); err != nil || len(r.Config.Peers) == 0 || r.ID == "" {
		return account{}, fmt.Errorf("cloudflare's answer looks different than expected: %w", errRefused)
	}
	a := account{ID: r.ID, Token: r.Token, Key: base64.StdEncoding.EncodeToString(key.Bytes()), Peer: r.Config.Peers[0].PublicKey,
		V4: r.Config.Interface.Addresses.V4, V6: r.Config.Interface.Addresses.V6, Accepted: now}
	return a, a.check()
}

// knownAt is false only if Cloudflare surely doesn't know the account anymore.
func knownAt(ctx context.Context, url string, a account) bool {
	code, _, err := ask(ctx, http.MethodGet, url+"/"+a.ID, a.Token, nil)
	return err != nil || code != http.StatusUnauthorized && code != http.StatusForbidden && code != http.StatusNotFound
}

func ask(ctx context.Context, method, url, token string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, apiWithin)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CrayonKat")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, reply, err
}
