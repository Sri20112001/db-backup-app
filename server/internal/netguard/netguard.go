// Package netguard stops the server from being used to reach hosts it should
// not reach: loopback, private, link-local and metadata addresses. It guards
// outbound calls the server makes on a customer's behalf (alert webhooks,
// S3 endpoint tests, database connection tests).
//
// Set ALLOW_PRIVATE_OUTBOUND=true for self-hosted setups that really do need
// to reach internal hosts (for example a database on the same LAN).
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ErrNotAllowed is returned when a host resolves to a non-public address.
var ErrNotAllowed = errors.New("destination address is not allowed")

// AllowPrivate reports whether internal destinations are explicitly allowed.
func AllowPrivate() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_PRIVATE_OUTBOUND")), "true")
}

// IsPublicIP reports whether ip is a routable, public address.
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	// Carrier-grade NAT (100.64.0.0/10) is internal to the provider.
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1]&0xC0 == 64 {
		return false
	}
	return true
}

// resolve returns every address host maps to. IP literals resolve to themselves.
func resolve(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	return ips, nil
}

// Check resolves host and rejects it if any address is non-public. It returns
// the resolved addresses so callers can dial one of them directly.
func Check(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("empty host")
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("host %q did not resolve", host)
	}
	if AllowPrivate() {
		return ips, nil
	}
	for _, ip := range ips {
		if !IsPublicIP(ip) {
			return nil, ErrNotAllowed
		}
	}
	return ips, nil
}

// CheckURL validates an http or https URL and its host.
func CheckURL(ctx context.Context, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("URL must use http or https")
	}
	if _, err := Check(ctx, u.Hostname()); err != nil {
		return err
	}
	return nil
}

// DialContext returns a dialer that checks the destination at connect time and
// then dials the checked IP directly. That closes the gap where a name resolves
// to a public address during a check and to a private one when connecting.
func DialContext(d *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := Check(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

// HTTPClient returns an HTTP client whose every connection (including
// redirects) goes through the guarded dialer. Proxies are disabled so that
// no request can bypass the check.
func HTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = DialContext(&net.Dialer{Timeout: 10 * time.Second})
	return &http.Client{Timeout: timeout, Transport: tr}
}
