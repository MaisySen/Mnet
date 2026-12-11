package invite

import (
	"strings"
	"testing"
)

// The same cases as android/tests/au/fintex/mnet/InviteTest.java: a link
// must mean the same thing on every device.
func TestParseAcceptsBothFormsOfAnInvite(t *testing.T) {
	const key = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x"
	for link, want := range map[string][3]string{
		"https://control.example.com/invite#n=home&k=" + key:                       {"https://control.example.com", "home", key},
		"https://control.example.com:8443/invite#n=home-2&k=" + key:                {"https://control.example.com:8443", "home-2", key},
		"https://control.example.com/invite#k=" + key + "&n=home":                  {"https://control.example.com", "home", key},
		"  https://control.example.com/invite#n=home&k=" + key + "\n":              {"https://control.example.com", "home", key},
		"HTTPS://Control.Example.com/invite#n=home&k=" + key:                       {"https://control.example.com", "home", key},
		"mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key:        {"https://control.example.com", "home", key},
		"mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home&k=" + key: {"https://control.example.com:8443", "home", key},
		"http://127.0.0.1:8080/invite#n=home&k=" + key:                             {"http://127.0.0.1:8080", "home", key},
		"http://localhost:8080/invite#n=home&k=" + key:                             {"http://localhost:8080", "home", key},
		"mnet://invite?s=http%3A%2F%2F127.0.0.1%3A8080&n=home&k=" + key:            {"http://127.0.0.1:8080", "home", key},
	} {
		server, network, got, err := Parse(link)
		if err != nil {
			t.Errorf("Parse(%q): %v", link, err)
			continue
		}
		if server != want[0] || network != want[1] || got != want[2] {
			t.Errorf("Parse(%q) = %q %q %q, want %q", link, server, network, got, want)
		}
	}
}

func TestParseRefusesWhatIsNotAnInvite(t *testing.T) {
	const key = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x"
	for _, link := range []string{
		"",
		"home",
		key,
		"https://control.example.com/",
		"https://control.example.com/invite",
		"https://control.example.com/invite#n=home",
		"https://control.example.com/invite#k=" + key,
		"https://control.example.com/invite#n=Home Network&k=" + key,
		"https://control.example.com/invite#n=home&k=not-a-key",
		"https://control.example.com/invite#n=home&k=" + key + "&n=other",
		"https://control.example.com/other#n=home&k=" + key,
		"https://control.example.com/invite/more#n=home&k=" + key,
		"https://control.example.com/invite?x=1#n=home&k=" + key,
		"https://user:pw@control.example.com/invite#n=home&k=" + key,
		"http://control.example.com/invite#n=home&k=" + key,
		"ftp://control.example.com/invite#n=home&k=" + key,
		"mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key,
		"mnet://invite?s=https%3A%2F%2Fcontrol.example.com%2Fpath&n=home&k=" + key,
		"mnet://invite?s=http%3A%2F%2Fcontrol.example.com&n=home&k=" + key,
		"mnet://invite?n=home&k=" + key,
		"https://control.example.com/invite#n=home&k=" + key + strings.Repeat("A", 600),
	} {
		if server, network, got, err := Parse(link); err == nil {
			t.Errorf("Parse(%q) accepted it as %q %q %q", link, server, network, got)
		}
	}
}

func TestLinkRoundTrips(t *testing.T) {
	const key = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x"
	link := Link("https://control.example.com/", "home", key)
	if link != "https://control.example.com/invite#n=home&k="+key {
		t.Fatalf("Link = %q", link)
	}
	server, network, got, err := Parse(link)
	if err != nil || server != "https://control.example.com" || network != "home" || got != key {
		t.Fatalf("round trip = %q %q %q %v", server, network, got, err)
	}
	app := AppLink("https://control.example.com:8443", "home", key)
	if app != "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home&k="+key {
		t.Fatalf("AppLink = %q", app)
	}
	if server, _, _, err := Parse(app); err != nil || server != "https://control.example.com:8443" {
		t.Fatalf("app link round trip = %q %v", server, err)
	}
}

// The server's host is what a person is shown and asked to trust, so it is
// plain ASCII with a real port and nothing riding along. The Android reader
// refuses the same links.
func TestParseRefusesAHostThatCouldMislead(t *testing.T) {
	const key = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x"
	for name, link := range map[string]string{
		"a Cyrillic letter in the host":   "https://contrоl.example.com/invite#n=home&k=" + key,
		"a right-to-left override":        "https://control.example.com‮/invite#n=home&k=" + key,
		"an empty port":                   "https://control.example.com:/invite#n=home&k=" + key,
		"a port past 65535":               "https://control.example.com:99999/invite#n=home&k=" + key,
		"an escaped path":                 "https://control.example.com/%69nvite#n=home&k=" + key,
		"user info on the app form":       "mnet://user@invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key,
		"a Cyrillic host in the app form": "mnet://invite?s=https%3A%2F%2Fcontr%D0%BEl.example.com&n=home&k=" + key,
		"an empty port in the app form":   "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A&n=home&k=" + key,
	} {
		if server, _, _, err := Parse(link); err == nil {
			t.Errorf("%s: Parse accepted it with server %q", name, server)
		}
	}
	for _, link := range []string{
		"http://[::1]:8080/invite#n=home&k=" + key,
		"https://control.example.com:65535/invite#n=home&k=" + key,
		"https://xn--bcher-kva.example/invite#n=home&k=" + key,
	} {
		if _, _, _, err := Parse(link); err != nil {
			t.Errorf("Parse(%q): %v", link, err)
		}
	}
}
