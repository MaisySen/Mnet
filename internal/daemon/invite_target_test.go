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
