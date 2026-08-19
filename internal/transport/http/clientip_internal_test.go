package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPWithZeroHopsIgnoresForwardedFor(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.9") // attacker-supplied

	got := clientIP(req, 0)
	if got != "10.0.0.1" {
		t.Errorf("clientIP(hops=0) = %q, want %q (RemoteAddr, not the spoofed header)", got, "10.0.0.1")
	}
}

func TestClientIPWithOneHopTrustsOnlyTheAppendedEntry(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "1.2.3.4, 5.6.7.8")

	got := clientIP(req, 1)
	if got != "5.6.7.8" {
		t.Errorf("clientIP(hops=1) = %q, want %q (the proxy-appended entry, not the client-supplied one)", got, "5.6.7.8")
	}
}

func TestClientIPWithOneHopAndSingleEntry(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "9.9.9.9")

	got := clientIP(req, 1)
	if got != "9.9.9.9" {
		t.Errorf("clientIP(hops=1, single entry) = %q, want %q", got, "9.9.9.9")
	}
}

func TestClientIPWithOneHopAndNoHeaderFallsBackToRemoteAddr(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"

	got := clientIP(req, 1)
	if got != "10.0.0.1" {
		t.Errorf("clientIP(hops=1, no header) = %q, want %q", got, "10.0.0.1")
	}
}

func TestClientIPWithTwoHopsReturnsSecondFromEnd(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2, 3.3.3.3")

	got := clientIP(req, 2)
	if got != "2.2.2.2" {
		t.Errorf("clientIP(hops=2) = %q, want %q (second entry from the end)", got, "2.2.2.2")
	}
}

func TestClientIPHandlesIPv6RemoteAddr(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "[::1]:54321"

	got := clientIP(req, 0)
	if got != "::1" {
		t.Errorf("clientIP(IPv6 RemoteAddr) = %q, want %q", got, "::1")
	}
}

func TestClientIPFallsBackWhenFewerEntriesThanHops(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "1.1.1.1")

	got := clientIP(req, 3)
	if got != "10.0.0.1" {
		t.Errorf("clientIP(hops=3, one entry) = %q, want %q (fall back to RemoteAddr)", got, "10.0.0.1")
	}
}
