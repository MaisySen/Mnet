package daemon

import (
	"strings"
	"testing"

	"fintex.au/mnet/internal/invite"
)

// A key in the form the control plane issues, built here so that no
// tracked file holds something shaped like a real credential.
var fixtureInviteKey = "mnet_" + strings.Repeat("Kq7", 8)

// Someone opens an invite on a computer that already belongs to another
// network. They did not choose a "target" and have no flags to compare, so
// the refusal has to say where the computer already belongs and what can
// be done, without repeating any credential.
func TestInviteForAnotherNetworkSaysWhereTheDeviceBelongs(t *testing.T) {
	saved := &State{Server: "https://control.example.com:8443/", Network: "home", NodeID: "saved-node-id", NodeToken: "saved-node-token", AuthKey: "saved-enrollment-key"}
	server, network, _, err := invite.Parse(invite.Link("https://other.example.com", "office", fixtureInviteKey))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range [][2]string{{server, network}, {server, "home"}, {"https://control.example.com:8443", network}} {
		err := saved.validateJoinTarget(target[0], target[1])
		if err == nil {
			t.Fatalf("an invite for %s moved an enrolled device", target)
		}
		message := err.Error()
		for _, want := range []string{"already enrolled", `network "home"`, "on control.example.com:8443", "mnet up", "state directory"} {
			if !strings.Contains(message, want) {
				t.Errorf("refusal for %s does not say %q: %s", target, want, message)
			}
		}
		for _, secret := range []string{fixtureInviteKey, "saved-node-id", "saved-node-token", "saved-enrollment-key"} {
			if strings.Contains(message, secret) {
				t.Errorf("refusal repeats a credential: %s", message)
			}
		}
	}
	// A saved credential with no readable target still refuses, in general words.
	broken := &State{Server: "", Network: "", NodeToken: "saved-node-token"}
	if err := broken.validateJoinTarget(server, network); err == nil || !strings.Contains(err.Error(), "already enrolled") || strings.Contains(err.Error(), `""`) {
		t.Fatalf("incomplete saved target: %v", err)
	}
}

// An invite always spells the server's host in lower case with no trailing
// slash. A computer that joined with --server typed another way is still in
// the same place: using an invite for its own network must not be refused
// as a move. Anything that really is another server still is.
func TestInviteForTheSavedNetworkIsNotAMove(t *testing.T) {
	saved := &State{Server: "https://Control.Example.com/", Network: "home", NodeName: "laptop", NodeID: "saved-node-id", NodeToken: "saved-node-token"}
	server, network, _, err := invite.Parse(invite.Link("https://control.example.com", "home", fixtureInviteKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.validateJoinTarget(server, network); err != nil {
		t.Fatalf("invite for the saved network refused: %v", err)
	}
	for _, other := range []string{
		"http://control.example.com",
		"https://control.example.com:8443",
		"https://control.example.org",
		"https://control.example.com/other",
		"https://control.example.com/?tenant=other",
		"https://user@control.example.com",
		"control.example.com",
	} {
		if err := saved.validateJoinTarget(other, "home"); err == nil {
			t.Errorf("%s was treated as the saved server", other)
		}
	}
	// The same rule decides whether a repeated Up names the running target.
	dir := t.TempDir()
	onDisk := &State{Server: saved.Server, Network: saved.Network, NodeName: saved.NodeName}
	if err := onDisk.EnsureKey(dir); err != nil {
		t.Fatal(err)
	}
	onDisk.NodeID, onDisk.NodeToken = saved.NodeID, saved.NodeToken
	if err := onDisk.Save(dir); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if !d.repeatsSavedTarget(localUpRequest{Server: server, Network: network, AuthKey: fixtureInviteKey}) {
		t.Error("an invite for the saved network was not recognised as the saved target")
	}
	if d.repeatsSavedTarget(localUpRequest{Server: "https://control.example.org", Network: network}) {
		t.Error("another server was recognised as the saved target")
	}
}

// A plain `mnet up` on a computer that has never joined: most people hold
// an invite link, not a server address and a network name.
func TestFirstJoinWithoutATargetAsksForAnInvite(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	err = d.Up("", "", "", "")
	if err == nil {
		t.Fatal("first join with no target succeeded")
	}
	message := err.Error()
	invitePart, flagPart := strings.Index(message, "invite link"), strings.Index(message, "--server and --network")
	if invitePart < 0 || flagPart < invitePart || !strings.Contains(message, "for the first join") {
		t.Fatalf("first-join refusal should name the invite link before the flags: %s", message)
	}
}

// The usual moment someone tries an invite for another network is while
// the computer is connected to the one it belongs to. "already up" alone
// reads as success; the refusal has to say that the invite was not used
// and why. The running connection is left exactly as it was.
func TestInviteForAnotherNetworkWhileConnectedSaysWhereTheDeviceBelongs(t *testing.T) {
	for _, status := range []string{"up", "joining", "waiting-approval", "key-expired"} {
		t.Run(status, func(t *testing.T) {
			d, err := New(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			d.mu.Lock()
			d.status = status
			d.state.Server, d.state.Network, d.state.NodeName = "https://control.example.com", "home", "laptop"
			d.state.NodeID, d.state.NodeToken = "saved-node-id", "saved-node-token"
			generation := d.stopGeneration
			d.mu.Unlock()
			defer d.Close()
			server, network, key, err := invite.Parse(invite.Link("https://other.example.com", "office", fixtureInviteKey))
			if err != nil {
				t.Fatal(err)
			}
			d.runLocalUp(localUpRequest{Server: server, Network: network, AuthKey: key}, generation)
			st := d.Status()
			if st.Status != status || !strings.Contains(st.LastError, `already enrolled in network "home" on control.example.com`) {
				t.Fatalf("status %q error %q", st.Status, st.LastError)
			}
			for _, secret := range []string{fixtureInviteKey, "saved-node-id", "saved-node-token"} {
				if strings.Contains(st.LastError, secret) {
					t.Fatalf("refusal repeats a credential: %s", st.LastError)
				}
			}
			if state := d.State(); state.Server != "https://control.example.com" || state.Network != "home" || state.NodeToken != "saved-node-token" {
				t.Fatal("refused invite changed the running target")
			}
			// The same invite network again, or only a new name, is still the
			// plain "already running" answer.
			d.mu.Lock()
			d.lastErr = ""
			d.mu.Unlock()
			d.runLocalUp(localUpRequest{Name: "desk"}, generation)
			if st := d.Status(); !strings.Contains(st.LastError, "already "+status) {
				t.Fatalf("a different name while running: %q", st.LastError)
			}
		})
	}
}
