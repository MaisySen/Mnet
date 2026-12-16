//go:build multiesrig

package multiesrig

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/mobile"
)

// checkAllows says whether one service/check answer allowed every
// enrollment it named, and how many it named.
func checkAllows(ex exchange) (bool, int) {
	var a struct {
		Results []struct {
			Allowed bool `json:"allowed"`
		} `json:"results"`
	}
	if ex.Status != 200 || json.Unmarshal(ex.RespBody, &a) != nil {
		return false, 0
	}
	for _, r := range a.Results {
		if !r.Allowed {
			return false, len(a.Results)
		}
	}
	return true, len(a.Results)
}

// waitCheck waits for control's next check after from that Multies answered,
// and says whether it allowed every device it named.
func (r *rig) waitCheck(from time.Time) (time.Duration, bool, int) {
	var allowed bool
	var named int
	took, ok := eventually(80*time.Second, func() bool {
		for _, ex := range r.svc.since(from, pathIs("POST", "/api/mnet/service/check")) {
			if ex.Status == 200 {
				allowed, named = checkAllows(ex)
				return true
			}
		}
		return false
	})
	return took, ok && allowed, named
}

// TestWorkspaceFlag checks Mnet for chosen workspaces end to end: Multies'
// workspace flag mnetEnroll is off by default and an operator turns it on
// per workspace. Joining needs it; devices that joined never depend on it.
func TestWorkspaceFlag(t *testing.T) {
	r := newRig(t)
	var phones []*phone
	t.Cleanup(func() {
		for _, ph := range phones {
			if ph.node != nil {
				ph.node.Close()
			}
		}
	})
	track := func(ph *phone) *phone { phones = append(phones, ph); return ph }

	ops := r.signUp("Ops Operator", r.opsEmail)
	owen := r.signUp("Owen Owner", mail("owen"))
	w := owen.OrgID
	ops.signIn()
	const offSentence = "Mnet is not turned on for this workspace."

	r.step(t, "F1 a workspace with Mnet off refuses joins and the app says why", func(t *testing.T) {
		p := track(r.newPhone("F1"))
		link, err := p.begin("Owen's phone")
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		u, _ := url.Parse(link)
		st, b := owen.call("GET", "/api/mnet/authorize?"+u.RawQuery, nil)
		offered := fmt.Sprint(getJSON(b)["workspaces"])
		stc, bc := owen.call("POST", "/api/mnet/add-codes", map[string]string{"workspaceId": w})
		r.note("F1: off by default: the Allow page offers workspaces %s (%d); an add code answers %d %s", offered, st, stc, trimBody(bc))
		if st != 200 || offered != "[]" || stc != 403 || !strings.Contains(string(bc), "mnet_workspace_off") {
			t.Errorf("a workspace with Mnet off offered joining")
		}

		// Approved while on, used after an operator turned it off.
		ops.setMnet(w, true)
		ap, sta, ba := owen.allow(link, w, "")
		if sta != 200 {
			t.Fatalf("Allow page while on: %d %s", sta, trimBody(ba))
		}
		_, codeLink, _ := owen.addCode(w)
		ops.setMnet(w, false)
		from := time.Now()
		_, errA := mobile.MultiesCompleteSignIn(p.dir, ap.RedirectTo)
		kA, sA := kind(errA)
		q := track(r.newPhone("F1b"))
		kB, sB := kind(q.addWithCode(codeLink, "Owen's tablet"))
		multiesSaid := r.svc.since(from, func(ex *exchange) bool {
			return ex.Path == "/api/mnet/service/exchange" || ex.Path == "/api/mnet/service/redeem"
		})
		r.note("F1: turned off after Allow and after making a code: Multies answered %s %s; the app says %q %q for the sign-in and %q %q for the code",
			statuses(multiesSaid), errorCodes(multiesSaid), kA, sA, kB, sB)
		if kA != mobile.MultiesRefused || sA != offSentence || kB != mobile.MultiesRefused || sB != offSentence {
			t.Errorf("the app did not say that Mnet is not turned on for the workspace")
		}
	})

	var a, b *phone
	r.step(t, "F2 turned off later: joined devices keep working and checks allow them", func(t *testing.T) {
		ops.setMnet(w, true)
		a = track(r.newPhone("FA"))
		a.signInA(owen, w, "Owen's Pixel", "")
		b = track(r.newPhone("FB"))
		_, link, _ := owen.addCode(w)
		if err := b.addWithCode(link, "Owen's tablet"); err != nil {
			t.Fatalf("B: %v", err)
		}
		if err := a.start(); err != nil {
			t.Fatal(err)
		}
		if err := b.start(); err != nil {
			t.Fatal(err)
		}
		if _, ok := eventually(30*time.Second, func() bool { return a.hasPeer("Owen's tablet") && b.hasPeer("Owen's Pixel") }); !ok {
			t.Fatalf("A and B never saw each other")
		}
		before, okBefore := a.ping(b, 20*time.Second)

		ops.setMnet(w, false)
		from := time.Now()
		took, allowed, named := r.waitCheck(from)
		after, okAfter := a.ping(b, 20*time.Second)
		mapA, _ := a.mapNow()
		mapB, _ := b.mapNow()
		stDev, _, _ := owen.devices(w)
		r.note("F2: A to B %s (%v); Mnet turned off; control's next check %s later allowed all %d devices it named: %v; A to B %s (%v); maps A %d B %d; removed A %v B %v; the Devices page answers %d",
			before.Round(time.Millisecond), okBefore, took.Round(time.Second), named, allowed, after.Round(time.Millisecond), okAfter, mapA, mapB, a.status().Removed, b.status().Removed, stDev)
		if !okBefore || !allowed || named == 0 || !okAfter || mapA != 200 || mapB != 200 || a.status().Removed || b.status().Removed || stDev != 403 {
			t.Errorf("turning Mnet off for the workspace affected devices that had joined")
		}
	})

	r.step(t, "F3 an unreadable flag refuses joins and removes nobody", func(t *testing.T) {
		if a == nil || b == nil {
			t.Skip("needs F2's devices")
		}
		ops.setMnet(w, true)
		_, spare, _ := owen.addCode(w)
		r.sql(`ALTER TABLE feature_flag_overrides RENAME TO feature_flag_overrides_rig_away`)
		restored := false
		defer func() {
			if !restored {
				r.sql(`ALTER TABLE feature_flag_overrides_rig_away RENAME TO feature_flag_overrides`)
			}
		}()
		// Multies keeps the flag for up to 60 seconds per isolate.
		time.Sleep(65 * time.Second)
		stc, bc := owen.call("POST", "/api/mnet/add-codes", map[string]string{"workspaceId": w})
		c := track(r.newPhone("FC"))
		from := time.Now()
		kC, sC := kind(c.addWithCode(spare, "Owen's spare phone"))
		redeems := r.svc.since(from, pathIs("POST", "/api/mnet/service/redeem"))
		took, allowed, named := r.waitCheck(from)
		ping, okPing := a.ping(b, 20*time.Second)
		r.note("F3: flag unreadable: an add code answers %d %s; the spare code: Multies answered %s %s and the app says %q %q; control's next check %s later allowed all %d: %v; A to B %s (%v); removed A %v B %v",
			stc, trimBody(bc), statuses(redeems), errorCodes(redeems), kC, sC, took.Round(time.Second), named, allowed, ping.Round(time.Millisecond), okPing, a.status().Removed, b.status().Removed)
		if stc != 503 || !strings.Contains(string(bc), "mnet_unavailable") || len(redeems) != 1 || redeems[0].Status != 503 || kC != mobile.MultiesDown ||
			!allowed || named == 0 || !okPing || a.status().Removed || b.status().Removed {
			t.Errorf("an unreadable flag did not refuse joins as try-again, or it affected joined devices")
		}

		r.sql(`ALTER TABLE feature_flag_overrides_rig_away RENAME TO feature_flag_overrides`)
		restored = true
		back := time.Now()
		var errC error
		took, ok := eventually(75*time.Second, func() bool {
			errC = c.addWithCode(spare, "Owen's spare phone")
			if errC == nil {
				return true
			}
			time.Sleep(5 * time.Second)
			return false
		})
		r.note("F3: the flag readable again: the same spare code joined %s later (%v, last error %v)", took.Round(time.Second), ok, errC)
		if !ok || time.Since(back) < 0 {
			t.Errorf("the code made before the outage did not work once the flag was readable")
		}
	})
}
