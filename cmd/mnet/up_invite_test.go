package main

import (
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/invite"
)

// A key in the form the control plane issues, built here so that no
// tracked file holds something shaped like a real credential.
var fixtureInviteKey = "mnet_" + strings.Repeat("Kq7", 8)

func fixtureInvite(base string) string { return invite.Link(base, "home", fixtureInviteKey) }

// An invite is shorthand, not a second way to join: the daemon receives
// exactly what the three flags would have sent.
func TestUpInviteSendsWhatTheFlagsWouldHaveSent(t *testing.T) {
	flags, notice, err := upRequest([]string{"--server", "https://control.example.com", "--network", "home", "--auth-key", fixtureInviteKey})
	if err != nil || notice != "" {
		t.Fatalf("flag form: %v, notice %q", err, notice)
	}
	if want := (map[string]any{"server": "https://control.example.com", "network": "home", "auth_key": fixtureInviteKey}); !reflect.DeepEqual(flags, want) {
		t.Fatalf("flag form changed: %v", flags)
	}
	for _, link := range []string{
		fixtureInvite("https://control.example.com"),
		invite.AppLink("https://control.example.com", "home", fixtureInviteKey),
		"  " + fixtureInvite("https://Control.Example.com/") + "\n",
	} {
		got, notice, err := upRequest([]string{link})
		if err != nil || !reflect.DeepEqual(got, flags) {
			t.Errorf("invite request = %v, %v; want the flag form's request", got, err)
		}
		if notice != "Joining home on control.example.com" {
			t.Errorf("notice = %q", notice)
		}
	}
	_, notice, err = upRequest([]string{fixtureInvite("https://control.example.com:8443")})
	if err != nil || notice != "Joining home on control.example.com:8443" {
		t.Errorf("notice with a port = %q, %v", notice, err)
	}
	named := map[string]any{"server": "https://control.example.com", "network": "home", "auth_key": fixtureInviteKey, "name": "laptop"}
	for _, args := range [][]string{
		{fixtureInvite("https://control.example.com"), "--name", "laptop"},
		{"--name", "laptop", fixtureInvite("https://control.example.com")},
	} {
		got, notice, err := upRequest(args)
		if err != nil || !reflect.DeepEqual(got, named) || strings.Contains(notice, fixtureInviteKey) {
			t.Errorf("invite with --name = %v, %q, %v", got, notice, err)
		}
	}
}

// refusedUp runs upRequest for arguments that must be refused, and checks
// what every refusal has in common: nothing is sent, and the key a person
// may have pasted is not repeated back into a terminal or a log.
func refusedUp(t *testing.T, args ...string) string {
	t.Helper()
	request, notice, err := upRequest(args)
	if err == nil {
		t.Fatalf("mnet up %q was accepted: %v", args, request)
	}
	if request != nil || notice != "" {
		t.Fatalf("mnet up %q was refused but still produced %v %q", args, request, notice)
	}
	if strings.Contains(err.Error(), fixtureInviteKey) || strings.Contains(err.Error(), "Kq7Kq7") {
		t.Fatalf("mnet up %q: refusal repeats the key: %v", args, err)
	}
	return err.Error()
}

// The link already says where to join. A flag that says it again could
// disagree with it, so the pair is refused rather than one silently winning.
func TestUpInviteRefusesTheFlagsItReplaces(t *testing.T) {
	link := fixtureInvite("https://control.example.com")
	for flag, value := range map[string]string{"--server": "https://other.example.com", "--network": "office", "--auth-key": "another"} {
		for _, args := range [][]string{{link, flag, value}, {flag, value, link}} {
			message := refusedUp(t, args...)
			if !strings.Contains(message, "invite link already") || !strings.Contains(message, flag) {
				t.Errorf("mnet up %q: %s", args, message)
			}
			for other := range map[string]bool{"--server": true, "--network": true, "--auth-key": true} {
				if other != flag && strings.Contains(message, "with "+other) {
					t.Errorf("mnet up %q blames %s, which was not given: %s", args, other, message)
				}
			}
		}
	}
	message := refusedUp(t, link, "--network", "office", "--server", "https://other.example.com")
	if !strings.Contains(message, "--server, --network") {
		t.Errorf("both conflicting flags should be named: %s", message)
	}
	if message := refusedUp(t, link, fixtureInvite("https://other.example.com")); !strings.Contains(message, "one invite link") {
		t.Errorf("two invites: %s", message)
	}
}

// Anything else in the invite's place gets the sentence written for the
// person, and a pointer to the flags for someone who meant those.
func TestUpRefusesAWordThatIsNotAnInvite(t *testing.T) {
	for _, word := range []string{
		"home",
		"https://control.example.com",
		"https://control.example.com/admin",
		fixtureInviteKey,
		strings.Replace(fixtureInvite("https://control.example.com"), "https://", "http://", 1), // not this machine
	} {
		message := refusedUp(t, word)
		if !strings.HasPrefix(message, invite.ErrNotInvite.Error()) {
			t.Errorf("mnet up %q does not lead with the invite sentence: %s", word, message)
		}
		for _, flag := range []string{"--server", "--network", "--auth-key", "mnet help"} {
			if !strings.Contains(message, flag) {
				t.Errorf("mnet up %q: no hint about %s: %s", word, flag, message)
			}
		}
		if strings.Contains(message, "quotes") {
			t.Errorf("mnet up %q is not a cut link, but the message talks about quotes: %s", word, message)
		}
	}
}

// Pasted without quotes, a shell runs everything before the '&' and hands
// over only the first half of the link. Say what to do about it.
func TestUpExplainsALinkCutByTheShell(t *testing.T) {
	for _, cut := range []string{
		"https://control.example.com/invite#n=home",
		"https://control.example.com/invite",
		"mnet://invite?s=https%3A%2F%2Fcontrol.example.com",
	} {
		message := refusedUp(t, cut)
		if !strings.HasPrefix(message, invite.ErrNotInvite.Error()) || !strings.Contains(message, "double quotes") {
			t.Errorf("mnet up %q: %s", cut, message)
		}
	}
}

// A link given as a flag's value would be saved as the server address or
// the device name, key and all, and shown by status from then on.
func TestUpRefusesAnInviteAsAFlagValue(t *testing.T) {
	link := fixtureInvite("https://control.example.com")
	for _, flag := range []string{"--server", "--network", "--name", "--auth-key", "--exit-node"} {
		message := refusedUp(t, flag, link)
		if !strings.Contains(message, flag) || !strings.Contains(message, "on its own") {
			t.Errorf("mnet up %s <invite>: %s", flag, message)
		}
	}
}

func TestUpFlagFormIsUnchanged(t *testing.T) {
	if got, notice, err := upRequest(nil); err != nil || notice != "" || len(got) != 0 {
		t.Fatalf("plain mnet up = %v, %q, %v; want an empty request for the saved target", got, notice, err)
	}
	got, _, err := upRequest([]string{"--advertise-routes", "10.0.0.0/24,10.0.1.0/24", "--reset-routing", "--advertise-exit-node", "--exit-node", "gw", "--name", "laptop"})
	want := map[string]any{"advertise_routes": []string{"10.0.0.0/24", "10.0.1.0/24"}, "reset_routing": true, "advertise_exit_node": true, "exit_node": "gw", "name": "laptop"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("routing flags = %v, %v", got, err)
	}
	if message := refusedUp(t, "--network"); message != "--network needs a value" {
		t.Errorf("missing value: %s", message)
	}
	if message := refusedUp(t, "--advertise-routes"); message != "--advertise-routes needs a value" {
		t.Errorf("missing value: %s", message)
	}
	for _, flag := range []string{"--sever", "-server"} {
		if message := refusedUp(t, flag, "https://control.example.com"); message != "unknown flag "+flag {
			t.Errorf("mistyped flag %s: %s", flag, message)
		}
	}
}
