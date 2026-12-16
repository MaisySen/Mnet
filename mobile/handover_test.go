package mobile

import (
	"strings"
	"testing"

	"fintex.au/mnet/internal/daemon"
)

func joinedDir(t *testing.T, node string) string {
	t.Helper()
	dir := t.TempDir()
	st := &daemon.State{}
	if err := st.EnsureKey(dir); err != nil {
		t.Fatal(err)
	}
	st.Server, st.Network, st.NodeName = "https://control.example", "ws-one", "phone"
	st.NodeID, st.NodeToken, st.Enrollment = node, "token-"+node, daemon.EnrollmentMulties
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestIdentityHandover(t *testing.T) {
	if got, err := ExportIdentity(t.TempDir()); err != nil || got != "" {
		t.Fatal("a device that never joined has nothing to hand over", err)
	}
	first, err := ExportIdentity(joinedDir(t, "one"))
	if err != nil || first == "" {
		t.Fatal(err)
	}
	engine := t.TempDir()
	if SavedServer(engine) != "" || SavedNetwork(engine) != "" {
		t.Fatal("an empty folder names a network")
	}
	for range 2 { // the same identity again changes nothing
		if err := ImportIdentity(engine, first); err != nil {
			t.Fatal(err)
		}
	}
	if SavedServer(engine) != "https://control.example" || SavedNetwork(engine) != "ws-one" || SavedName(engine) != "phone" {
		t.Fatal("the engine cannot start by itself")
	}
	if again, _ := ExportIdentity(engine); again != first {
		t.Fatal("the identity changed on the way")
	}
	second, _ := ExportIdentity(joinedDir(t, "two"))
	if err := ImportIdentity(engine, second); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "{}", "null", first[:40], strings.Replace(first, `"node_token":"token-one"`, `"node_token":""`, 1)} {
		err := ImportIdentity(engine, bad)
		if err == nil {
			t.Fatal("accepted a broken identity")
		}
		if strings.Contains(err.Error(), "token-one") {
			t.Fatal("the error carries the credential")
		}
	}
	if kept, _ := ExportIdentity(engine); kept != second {
		t.Fatal("a refused identity replaced the saved one")
	}
}

func TestPhonePlatform(t *testing.T) {
	if platformOf("ios") != "ios" || platformOf("android") != "android" || platformOf("linux") != "android" {
		t.Fatal("platform")
	}
}
