package tailscale

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/logtail"
	"tailscale.com/tsnet"
)

func init() {
	// Yōkify never uploads Tailscale's debug logs to log.tailscale.com.
	logtail.Disable()
}

// Tag is the tag Yōkify's devices ask for when they join with an OAuth
// client secret.
const Tag = "tag:yokify"

// TSNet makes a real device: a full Tailscale node inside Yōkify, about
// 20–30 MB of memory each. authKey is an auth key, or an OAuth client secret
// that makes one for each device.
func TSNet(name, dir, authKey string) Device {
	key, tags := joinKey(authKey)
	return &tsnetDevice{s: &tsnet.Server{
		Hostname:      name,
		Dir:           dir,
		AuthKey:       key,
		AdvertiseTags: tags,
		Logf:          func(string, ...any) {}, // Tailscale's own debug chatter
		UserLogf: func(format string, args ...any) {
			log.Printf("tailscale %s: "+format, append([]any{name}, args...)...)
		},
	}}
}

// joinKey is the key a device joins with, and the tags it asks for. An OAuth
// client secret needs a tag, and its devices must outlive a restart and not
// wait for approval, which the secret's own options otherwise default against.
func joinKey(authKey string) (string, []string) {
	if !strings.HasPrefix(authKey, "tskey-client-") {
		return authKey, nil
	}
	if !strings.Contains(authKey, "?") {
		authKey += "?ephemeral=false&preauthorized=true"
	}
	return authKey, []string{Tag}
}

type tsnetDevice struct{ s *tsnet.Server }

// Up joins the tailnet and returns the device's name on it, without the
// trailing dot.
func (d *tsnetDevice) Up(ctx context.Context) (string, error) {
	st, err := d.s.Up(ctx)
	if err != nil {
		return "", err
	}
	if st.Self == nil || st.Self.DNSName == "" {
		return "", errors.New("the tailnet gave this device no name; turn on MagicDNS")
	}
	return strings.TrimSuffix(st.Self.DNSName, "."), nil
}

// Funnel listens for Funnel visitors on port 443, and only for them.
func (d *tsnetDevice) Funnel() (net.Listener, error) {
	ln, err := d.s.ListenFunnel("tcp", ":443", tsnet.FunnelOnly())
	if err != nil {
		return nil, err
	}
	return visitorListener{ln}, nil
}

// Ready fetches host's certificate, so the first visitor doesn't wait for
// it, then waits until public DNS knows host.
func (d *tsnetDevice) Ready(ctx context.Context, host string) error {
	lc, err := d.s.LocalClient()
	if err != nil {
		return err
	}
	if _, _, err := lc.CertPair(ctx, host); err != nil {
		return fmt.Errorf("get the certificate: %w", err)
	}
	return waitForDNS(ctx, host, publicLookup, 5*time.Second)
}

// publicDNS asks a public DNS server directly. This machine's own resolver
// would remember that a brand-new name doesn't exist yet, and keep failing
// for a while after it does.
var publicDNS = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, "1.1.1.1:53")
}}

func publicLookup(ctx context.Context, host string) error {
	_, err := publicDNS.LookupHost(ctx, host+".") // the dot: never try search domains
	return err
}

// waitForDNS looks host up every interval until lookup finds it or ctx ends.
func waitForDNS(ctx context.Context, host string, lookup func(context.Context, string) error, interval time.Duration) error {
	for {
		err := lookup(ctx, host)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("public DNS doesn't know %s yet: %w", host, err)
		case <-time.After(interval):
		}
	}
}

// Logout takes the device off the tailnet.
func (d *tsnetDevice) Logout(ctx context.Context) error {
	lc, err := d.s.LocalClient()
	if err != nil {
		return err
	}
	return lc.Logout(ctx)
}

// Close disconnects the device, keeping its state.
func (d *tsnetDevice) Close() error { return d.s.Close() }

// visitorListener makes each Funnel connection's RemoteAddr the visitor's,
// which Funnel reports, rather than the Tailscale relay's.
type visitorListener struct{ net.Listener }

// Accept returns the next connection, with the visitor's address when
// Funnel reports it.
func (l visitorListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*tls.Conn); ok {
		if fc, ok := tc.NetConn().(*ipn.FunnelConn); ok && fc.Src.IsValid() {
			return visitorConn{Conn: c, from: net.TCPAddrFromAddrPort(fc.Src)}, nil
		}
	}
	return c, nil
}

// visitorConn is a connection with the visitor's address. It still does
// TLS: the wrapped tls.Conn handshakes on its first read.
type visitorConn struct {
	net.Conn
	from net.Addr
}

// RemoteAddr is the visitor's address.
func (c visitorConn) RemoteAddr() net.Addr { return c.from }
