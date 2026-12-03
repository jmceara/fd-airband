package main

import (
	"net"
	"strings"
	"testing"
)

func TestListenNetworkPrefersIPv4(t *testing.T) {
	for addr, want := range map[string]string{":8090": "tcp4", "0.0.0.0:8090": "tcp4", "127.0.0.1:1": "tcp4",
		"[::]:8090": "tcp", "[::1]:8090": "tcp"} {
		if got := listenNetwork(addr); got != want {
			t.Errorf("%s: %s, want %s", addr, got, want)
		}
	}
}

func TestAccessURLsListEveryAddressWhenOpen(t *testing.T) {
	ips := func() []string { return []string{"192.168.1.20"} }
	got := accessURLs(&net.TCPAddr{IP: net.IPv4zero, Port: 8090}, ips)
	if strings.Join(got, " ") != "http://localhost:8090 http://192.168.1.20:8090" {
		t.Errorf("got %v", got)
	}
	got = accessURLs(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8090}, ips)
	if len(got) != 1 || got[0] != "http://127.0.0.1:8090" {
		t.Errorf("got %v", got)
	}
}

func TestBannerIsPlainWithoutATerminal(t *testing.T) {
	var b strings.Builder
	printBanner(&b, "1.2.3", "c.json", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8090}, true)
	if strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), "http://127.0.0.1:8090") {
		t.Errorf("banner: %q", b.String())
	}
}
