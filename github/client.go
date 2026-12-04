// Package github talks to GitHub as a GitHub App: the one Yōkify creates for
// itself through GitHub's manifest flow.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Client calls GitHub. Make one with New.
type Client struct {
	API  string       // the REST API, https://api.github.com
	Web  string       // the website, https://github.com
	HTTP *http.Client // with a timeout

	mu     sync.Mutex
	tokens map[int64]token // installation tokens, by installation ID
}

type token struct {
	value   string
	expires time.Time
}

// New returns a client for github.com.
func New() *Client {
	return &Client{
		API:    "https://api.github.com",
		Web:    "https://github.com",
		HTTP:   &http.Client{Timeout: 30 * time.Second},
		tokens: map[int64]token{},
	}
}

// Error is an answer from GitHub that isn't a success.
type Error struct {
	Status  int    // the HTTP status
	Message string // GitHub's own message, if it sent one
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("GitHub answered %d", e.Status)
	}
	return fmt.Sprintf("GitHub answered %d: %s", e.Status, e.Message)
}

// Manifest describes the app Yōkify asks GitHub to create. base is where
// GitHub sends the browser back, such as http://127.0.0.1:8080. The app reads
// repository contents. It has no webhook: GitHub only takes one on a public
// URL, so Yōkify checks for pushes itself until it has one.
func Manifest(name, base string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"name":         name,
		"url":          base,
		"redirect_url": base + "/api/github/manifest",
		"setup_url":    base + "/api/github/installed",
		"public":       false,
		"default_permissions": map[string]string{
			"contents": "read",
			"metadata": "read",
		},
	})
}

// NewAppURL is where the browser posts the manifest to create the app.
func (c *Client) NewAppURL(state string) string {
	return c.Web + "/settings/apps/new?state=" + url.QueryEscape(state)
}

// InstallURL is where the user installs the app and picks its repositories.
func (c *Client) InstallURL(slug, state string) string {
	return c.Web + "/apps/" + url.PathEscape(slug) + "/installations/new?state=" + url.QueryEscape(state)
}

// ManageURL is where the user changes which repositories the app can read.
func (c *Client) ManageURL(installation int64) string {
	return fmt.Sprintf("%s/settings/installations/%d", c.Web, installation)
}

// AppSettingsURL is where the owner can delete the app.
func (c *Client) AppSettingsURL(slug string) string {
	return c.Web + "/settings/apps/" + url.PathEscape(slug) + "/advanced"
}

// send sends a request with auth as its bearer token, if any, through hc, and
// returns the answer when it is a success. The caller closes its body.
func (c *Client) send(ctx context.Context, hc *http.Client, method, path, auth string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	res, err := hc.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err // the URL can hold the one-time manifest code
		}
		return nil, fmt.Errorf("reach GitHub: %w", err)
	}
	if res.StatusCode >= 300 {
		defer func() { _ = res.Body.Close() }()
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
		return nil, &Error{Status: res.StatusCode, Message: e.Message}
	}
	return res, nil
}

// do sends a request like send, through the client's HTTP client, and
// decodes a JSON answer into out, if out isn't nil.
func (c *Client) do(ctx context.Context, method, path, auth string, out any) error {
	res, err := c.send(ctx, c.HTTP, method, path, auth)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("read GitHub's answer: %w", err)
	}
	return nil
}
