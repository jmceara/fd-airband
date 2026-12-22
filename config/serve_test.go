package config

import (
	"errors"
	"testing"
)

func serveFields(t *testing.T, c *Config) map[string]bool {
	t.Helper()
	have := map[string]bool{}
	var ve *ValidationError
	if err := c.Validate(); errors.As(err, &ve) {
		for _, fe := range ve.Errors {
			have[fe.Path] = true
		}
	}
	return have
}

func TestServeValidation(t *testing.T) {
	c := sample()
	if f := serveFields(t, c); f["serve.allow"] || f["serve.rtl_tcp"] {
		t.Fatalf("an empty serve block must be valid: %v", f)
	}
	c.Serve = Serve{RTLTCP: "0.0.0.0:1234"}
	if !serveFields(t, c)["serve.allow"] {
		t.Fatal("serving with nobody allowed must be refused")
	}
	c.Serve = Serve{RTLTCP: "1234", SpyServer: "host:5555", Allow: []string{"10.0.0.0/8", "bad"}, MaxClients: 99, Device: "ghost"}
	f := serveFields(t, c)
	for _, want := range []string{"serve.rtl_tcp", "serve.allow[1]", "serve.max_clients", "serve.device"} {
		if !f[want] {
			t.Errorf("missing %s in %v", want, f)
		}
	}
	if f["serve.spyserver"] || f["serve.allow[0]"] {
		t.Fatalf("valid entries flagged: %v", f)
	}
	c.Serve = Serve{RTLTCP: "127.0.0.1:1234", Allow: []string{"192.168.1.5", "10.0.0.0/8"}, Device: c.Devices[0].ID}
	if f := serveFields(t, c); len(f) != 0 && (f["serve.allow"] || f["serve.device"] || f["serve.rtl_tcp"]) {
		t.Fatalf("valid serve block refused: %v", f)
	}
}

// A publication names its dongle: nothing is picked for the operator (the first configured one was before).
func TestServeNeedsADevice_Regression20261222(t *testing.T) {
	c := sample()
	c.Serve = Serve{RTLTCP: "127.0.0.1:1234", Allow: []string{"10.0.0.0/8"}}
	if !serveFields(t, c)["serve.device"] {
		t.Fatal("a server without serve.device must be refused")
	}
	c.Serve.Device = c.Devices[0].ID
	if serveFields(t, c)["serve.device"] {
		t.Fatal("a named device is fine")
	}
	c.Serve = Serve{}
	if serveFields(t, c)["serve.device"] {
		t.Fatal("no server, no device needed")
	}
}
