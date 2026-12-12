package daemon

import (
	"strings"
	"testing"
)

// `mnet up` repeated against a node that is already starting or running for
// the same target changes nothing. Recording "already up" as LastError made a
// healthy node show an error, and after a later Down made `mnet wait` report
// a failed startup. A request for a different target is still reported.
func TestLocalAPIRepeatedUpDoesNotPoisonRunningStatus(t *testing.T) {
	for _, status := range []string{"up", "key-expired", "waiting-approval", "joining"} {
		t.Run(status, func(t *testing.T) {
			d, err := New(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			d.mu.Lock()
			d.status = status
			d.state.Server, d.state.Network, d.state.NodeName = "https://control.example", "home", "alpha"
			generation := d.stopGeneration
			d.mu.Unlock()
			defer d.Close()
			for _, repeat := range []localUpRequest{
				{},
				{Server: "https://control.example/", Network: "home"},
				{Server: "https://control.example", Network: "home", Name: "alpha", AuthKey: "fixture-enrollment-key"},
			} {
				d.runLocalUp(repeat, generation)
				if st := d.Status(); st.Status != status || st.LastError != "" {
					t.Fatalf("repeated Up %+v left status %q error %q", repeat, st.Status, st.LastError)
				}
			}
			for _, different := range []localUpRequest{
				{Server: "https://other.example", Network: "home"},
				{Network: "work"},
				{Name: "beta"},
			} {
				d.mu.Lock()
				d.lastErr = ""
				d.mu.Unlock()
				d.runLocalUp(different, generation)
				if st := d.Status(); st.Status != status || !strings.Contains(st.LastError, "already "+status) {
					t.Fatalf("Up for a different target %+v was not refused visibly: status %q error %q", different, st.Status, st.LastError)
				}
			}
			if state := d.State(); state.Server != "https://control.example" || state.Network != "home" || state.NodeName != "alpha" {
				t.Fatal("refused Up changed the running target")
			}
		})
	}
}
