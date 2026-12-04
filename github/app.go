package github

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// App is a GitHub App as the manifest flow creates it.
type App struct {
	ID            int64
	Slug          string // its name in URLs
	PEM           string // its private key
	WebhookSecret string
	Owner         string // the login of the account that owns it
}

// ConvertManifest turns the code GitHub sends back after creating the app
// into the app itself. A code works once, for an hour.
func (c *Client) ConvertManifest(ctx context.Context, code string) (App, error) {
	var a struct {
		ID            int64  `json:"id"`
		Slug          string `json:"slug"`
		PEM           string `json:"pem"`
		WebhookSecret string `json:"webhook_secret"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	path := "/app-manifests/" + url.PathEscape(code) + "/conversions"
	if err := c.do(ctx, http.MethodPost, path, "", &a); err != nil {
		return App{}, fmt.Errorf("create the GitHub App: %w", err)
	}
	return App{ID: a.ID, Slug: a.Slug, PEM: a.PEM, WebhookSecret: a.WebhookSecret, Owner: a.Owner.Login}, nil
}

// Token returns a token that acts as the installation, from the cache while
// it has five minutes or more left.
func (c *Client) Token(ctx context.Context, app App, installation int64) (string, error) {
	c.mu.Lock()
	t, ok := c.tokens[installation]
	c.mu.Unlock()
	if ok && time.Until(t.expires) > 5*time.Minute {
		return t.value, nil
	}
	jwt, err := appJWT(app, time.Now())
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installation)
	if err := c.do(ctx, http.MethodPost, path, jwt, &out); err != nil {
		return "", fmt.Errorf("get a token for the GitHub App: %w", err)
	}
	c.mu.Lock()
	c.tokens[installation] = token{value: out.Token, expires: out.ExpiresAt}
	c.mu.Unlock()
	return out.Token, nil
}

// RepositoryCount is how many repositories the installation can read.
func (c *Client) RepositoryCount(ctx context.Context, app App, installation int64) (int, error) {
	tok, err := c.Token(ctx, app, installation)
	if err != nil {
		return 0, err
	}
	var out struct {
		TotalCount int `json:"total_count"`
	}
	if err := c.do(ctx, http.MethodGet, "/installation/repositories?per_page=1", tok, &out); err != nil {
		return 0, fmt.Errorf("list the repositories: %w", err)
	}
	return out.TotalCount, nil
}

// Installations lists the IDs of the app's installations.
func (c *Client) Installations(ctx context.Context, app App) ([]int64, error) {
	jwt, err := appJWT(app, time.Now())
	if err != nil {
		return nil, err
	}
	var out []struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, http.MethodGet, "/app/installations", jwt, &out); err != nil {
		return nil, fmt.Errorf("list the GitHub App's installations: %w", err)
	}
	ids := make([]int64, len(out))
	for i, in := range out {
		ids[i] = in.ID
	}
	return ids, nil
}

// Uninstall removes the installation. One that is already gone is not an
// error.
func (c *Client) Uninstall(ctx context.Context, app App, installation int64) error {
	c.mu.Lock()
	delete(c.tokens, installation)
	c.mu.Unlock()
	jwt, err := appJWT(app, time.Now())
	if err != nil {
		return err
	}
	err = c.do(ctx, http.MethodDelete, fmt.Sprintf("/app/installations/%d", installation), jwt, nil)
	var gh *Error
	if errors.As(err, &gh) && gh.Status == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("uninstall the GitHub App: %w", err)
	}
	return nil
}

// appJWT signs the token the app uses to act as itself (RS256). It starts a
// minute early, against clock drift, and lasts nine minutes; GitHub allows ten.
func appJWT(app App, now time.Time) (string, error) {
	key, err := privateKey(app.PEM)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]int64{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": app.ID,
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("sign the GitHub App token: %w", err)
	}
	return signed + "." + enc.EncodeToString(sig), nil
}

// privateKey reads the app's key. GitHub sends PKCS #1; PKCS #8 is read too.
func privateKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the GitHub App's private key isn't PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("read the GitHub App's private key: %w", err)
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the GitHub App's private key isn't RSA")
	}
	return rsaKey, nil
}
