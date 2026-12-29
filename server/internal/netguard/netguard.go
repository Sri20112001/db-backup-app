// Package netguard keeps customer-supplied addresses (database hosts, S3
// endpoints, alert webhooks) from reaching the server's own network when one
// server is shared by many customers.
//
// The check runs when a socket is opened, on the resolved IP address, so DNS
// names that point at private addresses and HTTP redirects are covered too.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrBlocked is wrapped by every connection error caused by the guard.
var ErrBlocked = errors.New("this address is on a private network, which the server is not allowed to connect to")

var publicOnly atomic.Bool

// SetPublicOnly turns the guard on or off for the whole process. It is off by
// default: a self-hosted server legitimately talks to its own network.
func SetPublicOnly(on bool) { publicOnly.Store(on) }

// PublicOnly reports whether the guard is on.
func PublicOnly() bool { return publicOnly.Load() }

// blocked holds the special-purpose ranges that netip has no predicate for.
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",      // this host
		"100.64.0.0/10",  // carrier-grade NAT, also used by cloud metadata and VPNs
		"192.0.0.0/24",   // protocol assignments
		"198.18.0.0/15",  // benchmarking
		"240.0.0.0/4",    // reserved and broadcast
		"64:ff9b::/96",   // NAT64: embeds an IPv4 address
		"64:ff9b:1::/48", // local NAT64
		"2002::/16",      // 6to4: embeds an IPv4 address
		"2001::/32",      // Teredo: embeds an IPv4 address
		"::/96",          // IPv4-compatible
		"fec0::/10",      // deprecated site-local
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsPublic reports whether ip is an ordinary internet address.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func control(network, address string, _ syscall.RawConn) error {
	if !publicOnly.Load() {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !IsPublic(ap.Addr()) {
		return fmt.Errorf("%w (%s %s)", ErrBlocked, network, address)
	}
	return nil
}

// Dialer opens connections subject to the guard. The zero value is ready to
// use and satisfies the dialer interfaces of the database drivers.
type Dialer struct{}

func (Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	return d.DialContext(ctx, network, address)
}

// HTTPClient returns a client whose connections are subject to the guard. A
// timeout of 0 leaves the deadline to the request context.
func HTTPClient(timeout time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = Dialer{}.DialContext
	// One client per call: idle connections would outlive it.
	t.DisableKeepAlives = true
	if publicOnly.Load() {
		// Through a proxy the guard would only see the proxy's address.
		t.Proxy = nil
	}
	return &http.Client{Timeout: timeout, Transport: t}
}
