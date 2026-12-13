package main

import (
	"strings"
	"testing"

	"fintex.au/mnet/internal/invite"
)

// A key in the form the control plane issues, built here so that no
// tracked file holds something shaped like a real credential.
var fixtureInviteKey = "mnet_" + strings.Repeat("Kq7", 8)

func fixtureInvite(base string) string { return invite.Link(base, "home", fixtureInviteKey) }

// -invite is shorthand for the three flags it replaces: the daemon starts
// with exactly the options they would have set, and joins without -up
// having to be typed as well.
func TestInviteFlagSetsWhatTheFlagsWouldHaveSet(t *testing.T) {
	for _, link := range []string{
		fixtureInvite("https://control.example.com:8443"),
		invite.AppLink("https://control.example.com:8443", "home", fixtureInviteKey),
	} {
		got := options{stateDir: "/var/lib/mnet", name: "laptop"}
		if err := got.useInvite(link); err != nil {
			t.Fatal(err)
		}
		want := options{stateDir: "/var/lib/mnet", name: "laptop", up: true, server: "https://control.example.com:8443", network: "home", authKey: fixtureInviteKey,
			joinNotice: "joining home on control.example.com:8443"}
		if got != want {
			t.Fatalf("options from an invite = %+v", got)
		}
	}
	// No invite: nothing changes, and -up is not implied.
	plain := options{server: "https://control.example.com", network: "home", authKey: "key", name: "laptop"}
	if err := plain.useInvite(""); err != nil || plain != (options{server: "https://control.example.com", network: "home", authKey: "key", name: "laptop"}) {
		t.Fatalf("flag form changed: %+v %v", plain, err)
	}
}

// refusedInvite checks what every refusal has in common: the options are
// left alone and the key is not repeated into a terminal or a log.
func refusedInvite(t *testing.T, o options, link string) string {
	t.Helper()
	before := o
	err := o.useInvite(link)
	if err == nil {
		t.Fatalf("-invite %q with %+v was accepted", link, before)
	}
	if o != before {
		t.Fatalf("refused -invite still changed the options: %+v", o)
	}
	if strings.Contains(err.Error(), fixtureInviteKey) || strings.Contains(err.Error(), "Kq7Kq7") {
		t.Fatalf("refusal repeats the key: %v", err)
	}
	return err.Error()
}

func TestInviteFlagRefusesTheFlagsItReplaces(t *testing.T) {
	link := fixtureInvite("https://control.example.com")
	for flag, o := range map[string]options{
		"-server":   {server: "https://other.example.com"},
		"-network":  {network: "office"},
		"-auth-key": {authKey: "another"},
	} {
		message := refusedInvite(t, o, link)
		if !strings.Contains(message, "invite link already") || !strings.Contains(message, "with "+flag+";") {
			t.Errorf("-invite with %s: %s", flag, message)
		}
	}
	message := refusedInvite(t, options{server: "https://other.example.com", network: "office", authKey: "another"}, link)
	if !strings.Contains(message, "-server, -network, -auth-key") {
		t.Errorf("all conflicting flags should be named: %s", message)
	}
}

func TestInviteFlagRefusesWhatIsNotAnInvite(t *testing.T) {
	for _, word := range []string{"home", "https://control.example.com", fixtureInviteKey} {
		message := refusedInvite(t, options{}, word)
		if !strings.HasPrefix(message, "-invite: "+invite.ErrNotInvite.Error()) || strings.Contains(message, "quotes") {
			t.Errorf("-invite %q: %s", word, message)
		}
		for _, flag := range []string{"-server", "-network", "-auth-key", "mnetd -h"} {
			if !strings.Contains(message, flag) {
				t.Errorf("-invite %q: no hint about %s: %s", word, flag, message)
			}
		}
	}
	// Pasted without quotes, a shell hands over the link only up to '&'.
	cut, _, _ := strings.Cut(fixtureInvite("https://control.example.com"), "&")
	if message := refusedInvite(t, options{}, cut); !strings.HasPrefix(message, "-invite: "+invite.ErrNotInvite.Error()) || !strings.Contains(message, "double quotes") {
		t.Errorf("cut link: %s", message)
	}
}

// A link given to one of the older flags would be saved as the server
// address or the device name, key and all, and shown by status.
func TestOlderFlagsRefuseAnInviteAsTheirValue(t *testing.T) {
	link := fixtureInvite("https://control.example.com")
	for flag, o := range map[string]options{
		"-server":   {server: link},
		"-network":  {network: link},
		"-name":     {name: link},
		"-auth-key": {authKey: link},
	} {
		message := refusedInvite(t, o, "")
		if !strings.Contains(message, flag+" was given an invite link") || !strings.Contains(message, "-invite") {
			t.Errorf("%s <invite>: %s", flag, message)
		}
	}
}

// A saved service definition never holds a key. An invite is resolved to
// the same options the flags set, so the existing refusal covers it.
func TestInviteCannotBeWrittenIntoAServiceDefinition(t *testing.T) {
	o := options{stateDir: "/var/lib/mnet", ifname: "mnet0", proofDir: "/tmp/mnet-session-proof"}
	if err := validateSavedService("/usr/local/bin/mnetd", o); err != nil {
		t.Fatalf("fixture is not a valid saved service: %v", err)
	}
	if err := o.useInvite(fixtureInvite("https://control.example.com")); err != nil {
		t.Fatal(err)
	}
	err := validateSavedService("/usr/local/bin/mnetd", o)
	if err == nil || strings.Contains(err.Error(), fixtureInviteKey) {
		t.Fatalf("service definition accepted an invite or repeated its key: %v", err)
	}
}
