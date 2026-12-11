// Package cloudflare serves public links through a Cloudflare Tunnel: a
// cloudflared container connects out to Cloudflare, so no port is opened,
// and one wildcard DNS record sends every name under the domain to it.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPI is where Cloudflare's API answers.
const DefaultAPI = "https://api.cloudflare.com/client/v4"

// API calls Cloudflare's API with one token.
type API struct {
	base   string
	token  string
	client *http.Client
}

// NewAPI returns a client for the API at base, such as DefaultAPI.
func NewAPI(base, token string) *API {
	return &API{base: strings.TrimSuffix(base, "/"), token: token, client: &http.Client{Timeout: 30 * time.Second}}
}

// Error is what Cloudflare said went wrong, as Cloudflare words it.
type Error struct {
	Status   int // the HTTP status; 0 when Cloudflare couldn't be reached
	Messages []string
}

func (e *Error) Error() string {
	msg := strings.Join(e.Messages, "; ")
	if e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden {
		msg += ". The token needs Account · Cloudflare Tunnel · Edit, Zone · DNS · Edit and Zone · Zone · Read"
	}
	return "Cloudflare: " + msg
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

// call sends method path, with body as JSON, reads the result into out, and
// returns how many pages of results there are.
func (a *API) call(ctx context.Context, method, path string, body, out any) (int, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, payload)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		return 0, &Error{Messages: []string{err.Error()}}
	}
	defer func() { _ = res.Body.Close() }()
	var env envelope
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&env); err != nil {
		return 0, &Error{Status: res.StatusCode, Messages: []string{"answered " + res.Status}}
	}
	if !env.Success {
		return 0, failure(res, env)
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return 0, fmt.Errorf("read Cloudflare's answer: %w", err)
		}
	}
	return env.ResultInfo.TotalPages, nil
}

func failure(res *http.Response, env envelope) *Error {
	e := &Error{Status: res.StatusCode}
	for _, m := range env.Errors {
		e.Messages = append(e.Messages, m.Message)
	}
	if len(e.Messages) == 0 {
		e.Messages = []string{"answered " + res.Status}
	}
	return e
}

// all reads every page of the list at path, which may have a query already.
func all[T any](ctx context.Context, a *API, path string) ([]T, error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	var list []T
	for page := 1; ; page++ {
		var items []T
		pages, err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s%sper_page=50&page=%d", path, sep, page), nil, &items)
		if err != nil {
			return nil, err
		}
		list = append(list, items...)
		if page >= pages {
			return list, nil
		}
	}
}

// Zone is a domain on Cloudflare.
type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
}

// Zones lists the domains the token can see.
func (a *API) Zones(ctx context.Context) ([]Zone, error) {
	return all[Zone](ctx, a, "/zones")
}

// Tunnel is a Cloudflare Tunnel.
type Tunnel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // inactive, degraded, healthy or down
}

func tunnelsOf(account string) string {
	return "/accounts/" + url.PathEscape(account) + "/cfd_tunnel"
}

func tunnelPath(account, id string) string {
	return tunnelsOf(account) + "/" + url.PathEscape(id)
}

// FindTunnel returns the tunnel called name, if there is one.
func (a *API) FindTunnel(ctx context.Context, account, name string) (Tunnel, bool, error) {
	var list []Tunnel
	q := url.Values{"name": {name}, "is_deleted": {"false"}}
	if _, err := a.call(ctx, http.MethodGet, tunnelsOf(account)+"?"+q.Encode(), nil, &list); err != nil {
		return Tunnel{}, false, err
	}
	for _, t := range list {
		if t.Name == name {
			return t, true, nil
		}
	}
	return Tunnel{}, false, nil
}

// CreateTunnel makes a tunnel called name, configured from Cloudflare.
func (a *API) CreateTunnel(ctx context.Context, account, name string) (Tunnel, error) {
	var t Tunnel
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	_, err := a.call(ctx, http.MethodPost, tunnelsOf(account), body, &t)
	return t, err
}

// GetTunnel returns the tunnel with id, as it is now.
func (a *API) GetTunnel(ctx context.Context, account, id string) (Tunnel, error) {
	var t Tunnel
	_, err := a.call(ctx, http.MethodGet, tunnelPath(account, id), nil, &t)
	return t, err
}

// TunnelToken returns the token cloudflared runs the tunnel with.
func (a *API) TunnelToken(ctx context.Context, account, id string) (string, error) {
	var token string
	_, err := a.call(ctx, http.MethodGet, tunnelPath(account, id)+"/token", nil, &token)
	return token, err
}

// Ingress is one rule of where a tunnel sends visitors.
type Ingress struct {
	Hostname string `json:"hostname,omitempty"`
	Service  string `json:"service"`
}

// SetIngress replaces the tunnel's rules.
func (a *API) SetIngress(ctx context.Context, account, id string, rules []Ingress) error {
	body := map[string]any{"config": map[string]any{"ingress": rules}}
	_, err := a.call(ctx, http.MethodPut, tunnelPath(account, id)+"/configurations", body, nil)
	return err
}

// DeleteTunnel disconnects the tunnel's connectors, then deletes it.
func (a *API) DeleteTunnel(ctx context.Context, account, id string) error {
	if _, err := a.call(ctx, http.MethodDelete, tunnelPath(account, id)+"/connections", nil, nil); err != nil {
		return err
	}
	_, err := a.call(ctx, http.MethodDelete, tunnelPath(account, id), nil, nil)
	return err
}

// Record is a DNS record.
type Record struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl,omitempty"` // 1 = automatic
	Comment string `json:"comment,omitempty"`
}

func recordsOf(zone string) string {
	return "/zones/" + url.PathEscape(zone) + "/dns_records"
}

// Records lists every DNS record of the zone.
func (a *API) Records(ctx context.Context, zone string) ([]Record, error) {
	return all[Record](ctx, a, recordsOf(zone))
}

// RecordsNamed lists the zone's records for one name, such as shop.com or
// *.example.com.
func (a *API) RecordsNamed(ctx context.Context, zone, name string) ([]Record, error) {
	return all[Record](ctx, a, recordsOf(zone)+"?name.exact="+url.QueryEscape(name))
}

// RecordsMarked lists the zone's records whose comment is exactly comment.
func (a *API) RecordsMarked(ctx context.Context, zone, comment string) ([]Record, error) {
	return all[Record](ctx, a, recordsOf(zone)+"?comment.exact="+url.QueryEscape(comment))
}

// CreateRecord adds r to the zone.
func (a *API) CreateRecord(ctx context.Context, zone string, r Record) error {
	_, err := a.call(ctx, http.MethodPost, recordsOf(zone), r, nil)
	return err
}

// DeleteRecord deletes the zone's record with id.
func (a *API) DeleteRecord(ctx context.Context, zone, id string) error {
	_, err := a.call(ctx, http.MethodDelete, recordsOf(zone)+"/"+url.PathEscape(id), nil, nil)
	return err
}
