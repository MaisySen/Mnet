package daemon

import (
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// Two devices that ask for the same name (two phones of one model, say) get
// different names from the control plane: the second becomes "phone-2".
// Peers know this device by the name in their map, and a session host checks
// the name a viewer gives against it. Status gave the name this device asked
// for, so a viewer claimed the other phone's name and the host refused it as
// an identity it could not check. Status now gives the map's name.
func TestStatusNamesThisDeviceAsTheNetworkMapDoes(t *testing.T) {
	d := &Daemon{state: &State{NodeName: "phone"}, status: "up"}
	if got := d.Status().NodeName; got != "phone" {
		t.Fatalf("before any map the device is named %q", got)
	}
	d.lastMap = &netmap.Map{Self: netmap.Node{Name: "phone-2", IPv4: "100.64.0.3"}}
	if got := d.Status().NodeName; got != "phone-2" {
		t.Fatalf("the device is named %q, its map says phone-2", got)
	}
	// An authorization withdrawal applies an empty map: the saved name stays.
	d.lastMap = &netmap.Map{}
	if got := d.Status().NodeName; got != "phone" {
		t.Fatalf("after an empty map the device is named %q", got)
	}
}
