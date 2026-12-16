//go:build multiesrig

package multiesrig

import (
	"testing"
	"time"
)

// TestSmokePathA brings everything up and runs one sign-in from the phone.
func TestSmokePathA(t *testing.T) {
	r := newRig(t)
	ops := r.signUp("Ops Operator", r.opsEmail)
	olive := r.signUp("Olive Owner", "olive-"+randomText()[:6]+"@example.com")
	ops.signIn()
	ops.setMnet(olive.OrgID, true)
	r.note("Olive: user %s, workspace %s %q", olive.UserID, olive.OrgID, olive.OrgName)
	a := r.newPhone("olive-phone")
	ap := a.signInA(olive, olive.OrgID, "Olive's Pixel", "")
	r.note("enrolled: %v (Allow to enrolled %s)", a.joined, time.Since(ap.AllowedAt).Round(time.Millisecond))
	if err := a.start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	r.note("Allow to first map: %s", time.Since(ap.AllowedAt).Round(time.Millisecond))
	st := a.status()
	r.note("status: state=%s network=%s ip=%s workspace=%q self=%+v", st.Status, st.Network, st.IPv4, st.WorkspaceName, st.Self)
	a.stop()
}
