//go:build multiesrig

package multiesrig

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestServeForPhones keeps a Multies and a control running for real phones
// (emulators, or phones on USB), on fixed loopback ports the phones reach through
// `adb reverse tcp:18080 tcp:18080` and `adb reverse tcp:18090 tcp:18090`:
// control at http://127.0.0.1:18080 (through the recording tap), Multies at
// http://127.0.0.1:18090, which control also gives phones to open in their
// browser. It makes a workspace with sample people and a few rig devices,
// writes who they are to the file MNET_RIG_SERVE names (with passwords made
// for this run; keep it outside any repository and delete it after), and
// runs until a file of the same name plus ".stop" appears. The app build
// must use http://127.0.0.1:18080 as its control server.
func TestServeForPhones(t *testing.T) {
	out := os.Getenv("MNET_RIG_SERVE")
	if out == "" {
		t.Skip("set MNET_RIG_SERVE to the file to write the people to")
	}
	r := newRigWith(t, rigOptions{appPort: 18080, multiesPort: 18090, direct: true})
	ops := r.signUp("Ops Operator", r.opsEmail)
	owner := r.signUp("Olivia Park", mail("olivia"))
	ops.signIn()
	ops.must("POST", "/api/console/billing/workspaces/"+owner.OrgID+"/comp", map[string]any{"on": true, "reason": "phone test: room for the team"}, 200)
	ops.setMnet(owner.OrgID, true)
	owner.must("PATCH", "/api/org", map[string]string{"name": "Northwind Studio"}, 200)
	sam := owner.invite("Sam Carter", mail("sam"), "member")
	priya := owner.invite("Priya Shah", mail("priya"), "member")
	leo := owner.invite("Leo Grant", mail("leo"), "member")
	// Ada also runs a workspace of her own with Mnet on, so her Allow page
	// offers two workspaces.
	ada := r.signUp("Ada Lim", mail("ada"))
	ada.must("PATCH", "/api/org", map[string]string{"name": "Lim Design"}, 200)
	ops.setMnet(ada.OrgID, true)
	owner.inviteExisting(ada, "admin")

	// Devices the rig runs, so the phones see a team.
	var phones []*phone
	t.Cleanup(func() {
		for _, ph := range phones {
			if ph.node != nil {
				ph.node.Close()
			}
		}
	})
	for _, d := range []struct {
		who  *person
		name string
	}{{priya, "Priya's Pixel"}, {leo, "Leo's tablet"}, {ada, "Front desk tablet"}} {
		ph := r.newPhone(d.name)
		_, link, _ := d.who.addCode(owner.OrgID)
		if err := ph.addWithCode(link, d.name); err != nil {
			t.Fatalf("%s: %v", d.name, err)
		}
		if err := ph.start(); err != nil {
			t.Fatalf("%s start: %v", d.name, err)
		}
		phones = append(phones, ph)
	}

	type who struct {
		Name, Email, Password, UserID string
	}
	people := map[string]any{
		"multies":   r.appURL,
		"control":   r.app.url(),
		"workspace": owner.OrgID,
		"people": map[string]who{
			"owner": {owner.Name, owner.Email, owner.password, owner.UserID},
			"sam":   {sam.Name, sam.Email, sam.password, sam.UserID},
			"ada":   {ada.Name, ada.Email, ada.password, ada.UserID},
		},
	}
	b, _ := json.MarshalIndent(people, "", "  ")
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Fatal(err)
	}
	r.note("READY: Multies %s, control for phones %s; people in %s", r.appURL, r.app.url(), out)
	// While it runs: "<file>.norelay" takes the relay away from every device
	// (so traffic between devices can only be direct) until it is deleted,
	// and every endpoint report and relay connection is logged, so the log
	// says which route each device offered and used.
	deadline := time.Now().Add(6 * time.Hour)
	seen, relayOn := time.Now(), true
	for time.Now().Before(deadline) {
		if _, err := os.Stat(out + ".stop"); err == nil {
			break
		}
		_, err := os.Stat(out + ".norelay")
		if on := err != nil; on != relayOn {
			relayOn = on
			r.app.setRelay(on)
			r.note("relay for devices: on %v", on)
		}
		now := time.Now()
		for _, ex := range r.app.since(seen, func(ex *exchange) bool {
			return (ex.Method == "POST" && ex.Path == "/api/endpoints") || ex.Path == "/api/relay/ws"
		}) {
			r.note("%s %s node %s: %d %s", ex.Method, ex.Path, ex.ReqHeader.Get("X-Node-ID")+ex.Query.Get("node_id"), ex.Status, trimBody(ex.ReqBody))
		}
		seen = now
		time.Sleep(2 * time.Second)
	}
	os.Remove(out)
	os.Remove(out + ".stop")
}
