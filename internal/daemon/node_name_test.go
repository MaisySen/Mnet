package daemon

import (
	"regexp"
	"testing"
)

// The control plane accepts a device name only in this form (after it
// lowercases it). A client that sends anything else is refused at join.
var controlNameForm = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// The name a device joins with usually comes from the machine, not from a
// person: a hostname, a phone model, the name the phone's owner gave it.
// Those carry spaces, dots, capitals and apostrophes, and none of them may
// make the first join fail.
func TestJoinNameIsAlwaysAcceptedByTheControlPlane(t *testing.T) {
	for raw, want := range map[string]string{
		"phone":                        "phone",
		"sm-s918b":                     "sm-s918b",
		"SM-S918B":                     "sm-s918b",
		"Android SDK built for x86_64": "android-sdk-built-for-x86-64",
		"Pixel 8 Pro":                  "pixel-8-pro",
		"Maisy's iPhone":               "maisy-s-iphone",
		"studio.local":                 "studio-local",
		"build_host_01":                "build-host-01",
		"  spaced  out  ":              "spaced-out",
		"-edge-":                       "edge",
		"a":                            "a",
		"":                             "device",
		"...":                          "device",
		"फोन":                          "device",
		"a-very-long-workstation-name-that-goes-past-the-limit": "a-very-long-workstation-name-tha",
		"thirty-one-characters-then-dash-x":                     "thirty-one-characters-then-dash",
	} {
		got := joinName(raw)
		if got != want {
			t.Errorf("joinName(%q) = %q, want %q", raw, got, want)
		}
		if !controlNameForm.MatchString(got) {
			t.Errorf("joinName(%q) = %q, which the control plane refuses", raw, got)
		}
	}
}

// A machine's own name is a DNS name on many systems. Only its first label
// identifies the machine.
func TestDefaultJoinNameUsesTheFirstHostLabel(t *testing.T) {
	for raw, want := range map[string]string{
		"studio.local":           "studio",
		"Maisys-MacBook-Pro.lan": "maisys-macbook-pro",
		"DESKTOP-4F2K":           "desktop-4f2k",
		"":                       "device",
		".local":                 "device",
	} {
		if got := defaultJoinName(raw); got != want {
			t.Errorf("defaultJoinName(%q) = %q, want %q", raw, got, want)
		}
	}
}
