package control

import (
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// The ACL routes resolve a network by ID or by name. Addressing it by name
// must validate against that network's devices and wake its waiting map
// polls exactly as the ID does, or a new restriction reaches devices late.
func TestACLByNetworkNameValidatesAndWakesLikeID(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := s.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Join(netmap.JoinRequest{Network: "home", Name: "alpha", PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{network.ID, "home", "HOME"} {
		for _, src := range []string{"alpha", "*"} {
			woke := make(chan struct{})
			since := s.Version()
			go func() { s.WaitForChange(network.ID, since, 30*time.Second); close(woke) }()
			deadline := time.Now().Add(5 * time.Second)
			for {
				s.mu.Lock()
				waiting := len(s.watchers[network.ID])
				s.mu.Unlock()
				if waiting == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("map poll did not start waiting")
				}
				time.Sleep(time.Millisecond)
			}
			err := s.SetACL(target, &netmap.ACLPolicy{Rules: []netmap.ACLRule{{Src: src, Dst: "*", Comment: target}}})
			if err != nil {
				t.Errorf("network %q, src %q: %v", target, src, err)
			}
			select {
			case <-woke:
				if err != nil {
					t.Errorf("network %q, src %q: refused policy woke map polls", target, src)
				}
			case <-time.After(time.Second):
				if err == nil {
					t.Errorf("network %q, src %q: saved policy did not wake the waiting map poll", target, src)
				}
				// Release the poll so the next case starts clean.
				if err := s.SetACL(network.ID, nil); err != nil {
					t.Fatal(err)
				}
				<-woke
			}
		}
	}
}
