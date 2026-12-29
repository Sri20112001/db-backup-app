package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":                true,
		"52.216.1.1":             true,
		"2606:4700:4700::1111":   true,
		"127.0.0.1":              false,
		"10.1.2.3":               false,
		"172.16.0.1":             false,
		"192.168.1.10":           false,
		"169.254.169.254":        false, // cloud metadata
		"100.100.100.200":        false,
		"0.0.0.0":                false,
		"255.255.255.255":        false,
		"224.0.0.1":              false,
		"::1":                    false,
		"::":                     false,
		"::ffff:10.0.0.1":        false,
		"::ffff:169.254.169.254": false,
		"fd00:ec2::254":          false,
		"fe80::1%eth0":           false,
		"64:ff9b::a00:1":         false,
		"2002:a00:1::":           false,
	} {
		if got := IsPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()

	resp, err := HTTPClient(5 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatalf("guard off: %v", err)
	}
	resp.Body.Close()

	SetPublicOnly(true)
	defer SetPublicOnly(false)
	if _, err := HTTPClient(5 * time.Second).Get(srv.URL); !errors.Is(err, ErrBlocked) {
		t.Errorf("HTTP client reached a loopback server: %v", err)
	}
	_, port, _ := net.SplitHostPort(addr)
	for _, host := range []string{"127.0.0.1", "localhost"} {
		if _, err := (Dialer{}).DialContext(context.Background(), "tcp", host+":"+port); !errors.Is(err, ErrBlocked) {
			t.Errorf("dial %s: %v, want ErrBlocked", host, err)
		}
	}
}
