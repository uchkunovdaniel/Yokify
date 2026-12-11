// Package publish gives functions, and the dashboard if you want, public
// links through one provider at a time, such as your own domain. Providers
// only deliver visitors; the Gateway decides where each one goes.
package publish

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// Dashboard is the name of the dashboard's link, so no function can have it.
const Dashboard = "yokify"

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidName says why a function can't have a public link under its name, or
// returns nil if it can. Names are never rewritten, so two functions can't
// end up with the same link.
func ValidName(name string) error {
	if name == Dashboard {
		return errors.New(`"yokify" is kept for the dashboard's link`)
	}
	if !dnsLabel.MatchString(name) {
		return errors.New("a public link needs a name of lowercase letters, digits and hyphens, " +
			"at most 63 characters, that doesn't start or end with a hyphen")
	}
	return nil
}

// NameIn returns the name a host asks for under base, such as web for
// web.apps.example.com under apps.example.com. A port and a final dot are
// ignored, and so is letter case.
func NameIn(host, base string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	name, ok := strings.CutSuffix(host, "."+base)
	if !ok || name == "" || strings.Contains(name, ".") {
		return "", false
	}
	return name, true
}

// Site is a public name and the addresses of its own it has besides
// <name>.<base>, such as shop.com. Only some providers serve those.
type Site struct {
	Name  string
	Hosts []string
}

// Names returns the sites' names, in order.
func Names(sites []Site) []string {
	names := make([]string, 0, len(sites))
	for _, s := range sites {
		names = append(names, s.Name)
	}
	return names
}

// CleanHost returns host as an address of its own, in lowercase and without
// a final dot, or says why it can't be one.
func CleanHost(host string) (string, error) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	labels := strings.Split(h, ".")
	ok := len(h) <= 253 && len(labels) >= 2 && strings.Trim(labels[len(labels)-1], "0123456789") != ""
	for _, l := range labels {
		ok = ok && dnsLabel.MatchString(l)
	}
	if !ok {
		return "", fmt.Errorf("%q isn't an address; use letters, digits, hyphens and dots, such as shop.com", host)
	}
	return h, nil
}
