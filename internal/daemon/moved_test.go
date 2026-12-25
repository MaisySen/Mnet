package daemon

import (
	"os"
	"strings"
	"testing"
)

const (
	oldAddress = "https://mnet-control.onrender.com"
	newAddress = "https://mnet.multies.si"
)

func TestCurrentServer(t *testing.T) {
	for in, want := range map[string]string{
		oldAddress:                           newAddress,
		"https://MNET-control.onrender.com/": newAddress,
		newAddress:                           newAddress,
		"":                                   "",
		// Not the server that moved, however alike.
		"http://mnet-control.onrender.com":               "http://mnet-control.onrender.com",
		"https://mnet-control.onrender.com.example.test": "https://mnet-control.onrender.com.example.test",
		"https://mnet-control.onrender.com/other":        "https://mnet-control.onrender.com/other",
		"https://user@mnet-control.onrender.com":         "https://user@mnet-control.onrender.com",
		"https://control.example.test":                   "https://control.example.test",
	} {
		if got := CurrentServer(in); got != want {
			t.Errorf("CurrentServer(%q) = %q, want %q", in, got, want)
		}
	}
}

// A device that joined at the old address keeps its identity and uses the new
// one, and may be asked to connect with either.
func TestJoinedDeviceMovesToTheNewAddress(t *testing.T) {
	dir := t.TempDir()
	st := &State{Server: newAddress, Network: "fintex", Enrollment: EnrollmentMulties}
	if err := st.EnsureKey(dir); err != nil {
		t.Fatal(err)
	}
	st.NodeID, st.NodeToken = "node", "token"
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(statePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), newAddress, oldAddress, 1))
	if !strings.Contains(string(b), oldAddress) {
		t.Fatal("the saved state does not name the old address")
	}
	if err := os.WriteFile(statePath(dir), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Server != newAddress || got.NodeID != "node" || got.NodeToken != "token" || got.PrivateKey != st.PrivateKey {
		t.Fatalf("loaded %+v", got)
	}
	for _, server := range []string{oldAddress, newAddress, ""} {
		if err := got.validateJoinTarget(server, "fintex"); err != nil {
			t.Errorf("asked to connect with %q: %v", server, err)
		}
	}
	if err := got.validateJoinTarget("https://control.example.test", "fintex"); err == nil {
		t.Error("the credential may go to another server")
	}
}
