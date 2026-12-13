package control

import (
	"encoding/base64"
	"path/filepath"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// ACL rules name devices, and a device chooses its own name when it joins.
// Deleting a device leaves the rules that named it in place, so the next
// joiner must not be able to take that name and inherit what they allow.
func TestDeletedDeviceNameInACLCannotBeClaimed(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := s.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAuthKey(network.ID, "shared enrollment key", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	seed := byte(0)
	join := func(name string) *netmap.Node {
		t.Helper()
		seed++
		pk := make([]byte, 32)
		pk[0] = seed
		joined, err := s.Join(netmap.JoinRequest{Network: "home", Name: name, PubKey: base64.StdEncoding.EncodeToString(pk), AuthKey: key.Key})
		if err != nil {
			t.Fatal(err)
		}
		node := cloneNode(s.data.Nodes[joined.NodeID])
		return &node
	}
	peers := func(n *netmap.Node) int {
		t.Helper()
		m, err := s.Map(n.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(m.Peers)
	}
	operator, database := join("operator"), join("database")
	if err := s.SetACL(network.ID, &netmap.ACLPolicy{Rules: []netmap.ACLRule{{Src: "operator", Dst: "database"}}}); err != nil {
		t.Fatal(err)
	}
	if peers(operator) != 1 || peers(database) != 1 || peers(join("bystander")) != 0 {
		t.Fatal("fixture policy not enforced")
	}
	if err := s.DeleteNode(operator.ID); err != nil {
		t.Fatal(err)
	}
	for _, claimed := range []string{"operator", "OPERATOR"} {
		claimant := join(claimed)
		if claimant.Name == "operator" || peers(claimant) != 0 || peers(database) != 0 {
			t.Fatalf("new device %q took over the deleted device's policy: %d peers", claimant.Name, peers(claimant))
		}
	}
	// Once no rule refers to the name it is an ordinary free name again.
	if err := s.SetACL(network.ID, nil); err != nil {
		t.Fatal(err)
	}
	if again := join("operator"); again.Name != "operator" {
		t.Fatalf("unreferenced name stayed reserved: %q", again.Name)
	}
}
