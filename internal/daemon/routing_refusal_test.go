package daemon

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// A routing role saved by an earlier version, or through the mobile setter,
// makes every later start fail. The refusal named no way out, although one
// exists: `mnet up --reset-routing`.
func TestSavedUnsupportedRoutingRefusalNamesTheRecovery(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir(), ManagedIface: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.SetRouting(false, nil, "gateway"); err != nil {
		t.Fatal(err)
	}
	err = d.Up("http://127.0.0.1:1", "fixture", "node", "")
	if err == nil || !strings.Contains(err.Error(), "--reset-routing") || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("refusal does not name the recovery: %v", err)
	}
	d.runLocalUp(localUpRequest{}, d.stopGeneration)
	if got := d.Status().LastError; !strings.Contains(got, "--reset-routing") {
		t.Fatalf("status error does not name the recovery: %q", got)
	}
	// The named recovery works.
	d.runLocalUp(localUpRequest{ResetRouting: true}, d.stopGeneration)
	if got := d.Status().LastError; !strings.Contains(got, "for the first join") {
		t.Fatalf("reset did not reach ordinary startup: %q", got)
	}
}

// `mnet up --exit-node X` saved the selection and then refused to start.
// Every later plain `mnet up` was refused as well, for a role the user had
// only asked for once and never got.
func TestLocalUpDoesNotSaveRoutingItWillRefuse(t *testing.T) {
	requests := map[string]localUpRequest{
		"selected-exit":   {UseExitNode: "gateway"},
		"advertised-exit": {AdvertiseExit: true},
		"mixed":           {AdvertiseRoutes: []string{"10.9.0.0/24"}, UseExitNode: "gateway"},
	}
	if runtime.GOOS != "linux" {
		requests["subnet-serving"] = localUpRequest{AdvertiseRoutes: []string{"10.9.0.0/24"}}
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			d, err := New(Config{StateDir: t.TempDir(), ManagedIface: true})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			before := d.State()
			d.runLocalUp(request, d.stopGeneration)
			status := d.Status()
			if status.Status != "down" || !strings.Contains(status.LastError, "not supported") || !strings.Contains(status.LastError, "not saved") {
				t.Fatalf("unsupported request: status %q error %q", status.Status, status.LastError)
			}
			saved, err := LoadState(d.cfg.StateDir)
			if err != nil || !reflect.DeepEqual(before, d.State()) || saved.UseExitNode != "" || saved.ExitNode || len(saved.AdvertiseRoutes) != 0 || saved.PrivateKey != "" {
				t.Fatalf("refused routing request changed saved state: %+v %v", saved, err)
			}
			// The next plain start is an ordinary start, not another refusal.
			d.runLocalUp(localUpRequest{}, d.stopGeneration)
			if got := d.Status().LastError; !strings.Contains(got, "for the first join") {
				t.Fatalf("plain start after a refused routing request: %q", got)
			}
		})
	}
}

// An unmanaged tunnel (mobile) cannot serve subnets on any platform.
func TestUnmanagedSubnetServingRequestIsNotSaved(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.RequestRouting(false, []string{"10.9.0.0/24"}, ""); err == nil || !strings.Contains(err.Error(), "not saved") {
		t.Fatalf("unmanaged subnet serving request: %v", err)
	}
	if len(d.State().AdvertiseRoutes) != 0 {
		t.Fatal("refused routes were saved")
	}
}

// Managed Linux subnet serving is supported and is still saved for later starts.
func TestSupportedRoutingRequestIsStillSaved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("managed subnet serving is Linux only")
	}
	d, err := New(Config{StateDir: t.TempDir(), ManagedIface: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.RequestRouting(false, []string{"10.9.0.0/24"}, ""); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadState(d.cfg.StateDir)
	if err != nil || !reflect.DeepEqual(saved.AdvertiseRoutes, []string{"10.9.0.0/24"}) {
		t.Fatalf("supported routes were not saved: %+v %v", saved, err)
	}
	d.Close()
	if err := d.RequestRouting(false, nil, ""); err == nil || !strings.Contains(err.Error(), "node is closed") {
		t.Fatalf("closed daemon accepted a routing request: %v", err)
	}
}
