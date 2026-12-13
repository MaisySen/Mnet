package daemon_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// Found by running the Android app against a real control plane: the app
// offers the phone's model as the device name, the control plane refused it
// ("names use lowercase letters, numbers and dashes"), and the first
// connection failed with nothing the person could act on.
func TestFirstJoinSucceedsWithAPhoneModelAsTheDeviceName(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	srv, _, err := control.NewServer(store, relay.NewHub(), "http://placeholder", "pw")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	lb, _ := json.Marshal(map[string]string{"password": "pw"})
	lr, err := http.Post(ts.URL+"/admin/api/login", "application/json", bytes.NewReader(lb))
	if err != nil {
		t.Fatal(err)
	}
	cookie := lr.Cookies()[0].String()
	lr.Body.Close()
	var network netmap.Network
	json.Unmarshal(adminPost(t, ts.URL, cookie, "/admin/api/networks", map[string]string{"name": "home"}), &network)
	var key netmap.AuthKey
	json.Unmarshal(adminPost(t, ts.URL, cookie, "/admin/api/authkeys", map[string]any{"network_id": network.ID}), &key)

	d, err := daemon.New(daemon.Config{StateDir: t.TempDir(), ManagedIface: false})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Prepare(ts.URL, "home", "Android SDK built for x86_64", key.Key); err != nil {
		t.Fatalf("first join with a phone model as the name: %v", err)
	}
	if got := d.Status().NodeName; got != "android-sdk-built-for-x86-64" {
		t.Fatalf("this device reports its name as %q, want the name it joined with", got)
	}
}
