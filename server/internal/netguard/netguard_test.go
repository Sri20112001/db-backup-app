package netguard

import (
	"context"
	"net"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":         true,
		"127.0.0.1":       false,
		"10.1.2.3":        false,
		"192.168.1.5":     false,
		"172.16.0.9":      false,
		"169.254.169.254": false,
		"100.64.0.1":      false,
		"0.0.0.0":         false,
		"::1":             false,
		"fd00::1":         false,
		"2606:4700::1111": true,
	}
	for s, want := range cases {
		if got := IsPublicIP(net.ParseIP(s)); got != want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestCheckRejectsPrivateLiteral(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_OUTBOUND", "")
	if _, err := Check(context.Background(), "169.254.169.254"); err != ErrNotAllowed {
		t.Fatalf("want ErrNotAllowed, got %v", err)
	}
	if err := CheckURL(context.Background(), "http://127.0.0.1:7541/x"); err == nil {
		t.Fatal("loopback URL must be rejected")
	}
	if err := CheckURL(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("non-http scheme must be rejected")
	}
}

func TestCheckAllowsPrivateWhenOptedIn(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_OUTBOUND", "true")
	if _, err := Check(context.Background(), "127.0.0.1"); err != nil {
		t.Fatalf("opt-in should allow loopback: %v", err)
	}
}
