package main

import "testing"

// Without -base-url the server advertises a local origin derived from
// -listen. That origin is the relay URL sent to devices and the only Origin
// the admin and account routes accept, so it must be a real URL for every
// listen form net.Listen takes, not only the bare ":port" default.
func TestDefaultPublicBaseFollowsListenAddress(t *testing.T) {
	for listen, want := range map[string]string{
		":8080":                 "http://localhost:8080",
		"0.0.0.0:8080":          "http://localhost:8080",
		"[::]:8080":             "http://localhost:8080",
		"127.0.0.1:9000":        "http://127.0.0.1:9000",
		"192.0.2.10:8080":       "http://192.0.2.10:8080",
		"[::1]:8080":            "http://[::1]:8080",
		"control.internal:8443": "http://control.internal:8443",
	} {
		if got, err := defaultPublicBase(listen); err != nil || got != want {
			t.Errorf("-listen %q: public base %q (%v), want %q", listen, got, err, want)
		}
	}
	for _, listen := range []string{"", "8080", "localhost", "[::1]"} {
		if got, err := defaultPublicBase(listen); err == nil {
			t.Errorf("-listen %q without a port produced %q", listen, got)
		}
	}
}
