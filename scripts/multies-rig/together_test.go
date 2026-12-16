//go:build multiesrig

package multiesrig

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/mobile"
)

// mail is a unique address for one person of this run.
func mail(name string) string {
	return strings.ToLower(name) + "-" + strings.ToLower(randomText()[:8]) + "@example.com"
}

// addCode makes an add code as p and returns the mnet://multies/add link the
// public page's Open in Mnet button follows.
func (p *person) addCode(workspaceID string) (code, link string, answer map[string]any) {
	p.r.t.Helper()
	answer = p.must("POST", "/api/mnet/add-codes", map[string]string{"workspaceId": workspaceID}, 201)
	code, _ = answer["code"].(string)
	return code, "mnet://multies/add?c=" + url.QueryEscape(code), answer
}

type listed struct {
	ID, DeviceName, UserName string
	Mine                     bool
	Online                   *bool
	LastSeen                 *string
}

// devices is the Devices page's list for one workspace.
func (p *person) devices(workspaceID string) (int, []listed, map[string]any) {
	st, b := p.call("GET", "/api/mnet/workspace-devices?workspaceId="+url.QueryEscape(workspaceID), nil)
	if st != 200 {
		return st, nil, getJSON(b)
	}
	var out struct {
		Devices []listed `json:"devices"`
	}
	json.Unmarshal(b, &out)
	return st, out.Devices, getJSON(b)
}

// pollDevices reads p's Devices page every 3 seconds until cond holds.
func (p *person) pollDevices(workspaceID string, limit time.Duration, cond func([]listed) bool) (time.Duration, []listed, bool) {
	start := time.Now()
	for {
		_, list, _ := p.devices(workspaceID)
		if cond(list) {
			return time.Since(start), list, true
		}
		if time.Since(start) > limit {
			return time.Since(start), list, false
		}
		time.Sleep(3 * time.Second)
	}
}

func find(list []listed, deviceName string) *listed {
	for i := range list {
		if list[i].DeviceName == deviceName {
			return &list[i]
		}
	}
	return nil
}

// enrollmentOf is the enrollment id the Devices page shows for a device.
func (r *rig) enrollmentOf(p *person, workspaceID, deviceName string) string {
	r.t.Helper()
	_, list, _ := p.devices(workspaceID)
	if d := find(list, deviceName); d != nil {
		return d.ID
	}
	r.t.Fatalf("%s is not on %s's Devices page", deviceName, p.Name)
	return ""
}

// servicePresence calls control's presence route the way Multies does.
func (r *rig) servicePresence(base, workspaceID, secret string) (int, map[string]any) {
	req, _ := http.NewRequest("GET", base+"/api/multies/presence?workspace_id="+url.QueryEscape(workspaceID), nil)
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return -1, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, getJSON(b)
}

// noStatus fails when any listed exchange answered one of the statuses.
func (r *rig) noStatus(what string, list []exchange, bad ...int) {
	r.t.Helper()
	for _, ex := range list {
		for _, b := range bad {
			if ex.Status == b {
				r.t.Errorf("%s: %s %s answered %d at %s", what, ex.Method, ex.Path, ex.Status, ex.At.Format("15:04:05.000"))
			}
		}
	}
}

func TestMultiesAndMnetTogether(t *testing.T) {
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

	// The people: one workspace with an owner, an admin and members, and a
	// second workspace of someone else. Ops is a platform operator.
	ops := r.signUp("Ops Operator", r.opsEmail)
	olive := r.signUp("Olive Owner", mail("olive"))
	w1, w1Name := olive.OrgID, olive.OrgName
	// The free plan has three seats; the operator gives the workspace the
	// Business plan, as support would for a test team.
	ops.signIn()
	ops.must("POST", "/api/console/billing/workspaces/"+w1+"/comp", map[string]any{"on": true, "reason": "integration rig: room for the test team"}, 200)
	ops.setMnet(w1, true)
	maxm := olive.invite("Max Member", mail("max"), "member")
	ada := olive.invite("Ada Admin", mail("ada"), "admin")
	gus := olive.invite("Gus Guest", mail("gus"), "member")
	rex := olive.invite("Rex Removed", mail("rex"), "member")
	bea := olive.invite("Bea Banned", mail("bea"), "member")
	zed := r.signUp("Zed Other", mail("zed"))
	ops.setMnet(zed.OrgID, true)
	r.note("people: workspace %s %q (Olive owner, Ada admin, Max, Gus, Rex, Bea members); Zed's workspace %s %q", w1, w1Name, zed.OrgID, zed.OrgName)

	// Started now, used after five minutes: an add code that has expired.
	_, agingLink, _ := olive.addCode(w1)
	agingAt := time.Now()

	// An early device of Olive's, for the five minute presence rule later.
	early := track(r.newPhone("early"))
	_, earlyLink, _ := olive.addCode(w1)
	if err := early.addWithCode(earlyLink, "Olive's old tablet"); err != nil {
		t.Fatalf("early device: %v", err)
	}
	if err := early.start(); err != nil {
		t.Fatalf("early device start: %v", err)
	}
	earlyAt := time.Now()

	a := track(r.newPhone("A"))
	b := track(r.newPhone("B"))
	z := track(r.newPhone("Z"))

	r.step(t, "1 path A", func(t *testing.T) {
		link, err := a.begin("Olive's Pixel")
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		ap, st, body := olive.allow(link, w1, "Olive's Pixel 9")
		if st != 200 {
			t.Fatalf("Allow page: %d %s", st, trimBody(body))
		}
		info := ap.Info
		r.note("1: launch info keys %v, capabilities %v, deviceName %v, workspaces %v", keys(info), info["capabilities"], info["deviceName"], info["workspaces"])
		if !strings.HasPrefix(ap.RedirectTo, mobile.MultiesRedirect+"?") {
			t.Fatalf("redirect %q", ap.RedirectTo)
		}
		cb, _ := url.Parse(ap.RedirectTo)
		r.note("1: Allow redirects to mnet://multies/callback with %v", keys(anyMap(cb.Query())))
		out, err := mobile.MultiesCompleteSignIn(a.dir, ap.RedirectTo)
		enrolled := time.Since(ap.AllowedAt)
		if err != nil {
			t.Fatalf("callback: %v", err)
		}
		a.joined = map[string]string{}
		json.Unmarshal([]byte(out), &a.joined)
		if err := a.start(); err != nil {
			t.Fatalf("start: %v", err)
		}
		firstMap := time.Since(ap.AllowedAt)
		s := a.status()
		r.note("1: Allow to enrolled %s, Allow to first map %s (target under 5 s)", enrolled.Round(time.Millisecond), firstMap.Round(time.Millisecond))
		r.note("1: app result %v", a.joined)
		r.note("1: node status=%s network=%s ip=%s workspace=%q self=%+v", s.Status, s.Network, s.IPv4, s.WorkspaceName, *s.Self)
		wantNet := "ws-" + strings.ToLower(strings.ReplaceAll(w1, "_", "-"))
		if s.Status != "up" || s.Network != wantNet || s.WorkspaceName != w1Name || s.Self == nil ||
			s.Self.OwnerID != olive.UserID || s.Self.OwnerName != olive.Name || s.Self.DeviceName != "Olive's Pixel 9" || s.Self.Platform != "android" {
			t.Errorf("node is not in the workspace network with its owner and name: %+v self %+v (want network %s)", s, s.Self, wantNet)
		}
		if a.joined["workspace_name"] != w1Name || a.joined["owner_name"] != olive.Name || a.joined["device_name"] != "Olive's Pixel 9" {
			t.Errorf("app result names %v (the device name should be the one chosen on the Allow page)", a.joined)
		}
		if firstMap > 5*time.Second {
			t.Errorf("Allow to first map took %s", firstMap)
		}
	})

	r.step(t, "2 path B", func(t *testing.T) {
		code, link, answer := maxm.addCode(w1)
		r.note("2: add code answer keys %v expiresIn %v url host+path %s", keys(answer), answer["expiresIn"], strings.SplitN(fmt.Sprint(answer["url"]), "?", 2)[0])
		// The public page needs no sign-in and does not name who made the code.
		res, err := http.Get(fmt.Sprint(answer["url"]))
		if err != nil {
			t.Fatal(err)
		}
		page, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode == 404 && !r.webBuilt() {
			r.note("2: NOT RUN: the public add page; this Multies checkout has no web build (dist/web), so its node server serves no pages")
		} else {
			r.note("2: public add page %d, names its maker: %v", res.StatusCode, strings.Contains(string(page), maxm.Name) || strings.Contains(string(page), maxm.Email))
			if res.StatusCode != 200 || strings.Contains(string(page), maxm.Email) || strings.Contains(string(page), maxm.Name) {
				t.Errorf("public add page %d", res.StatusCode)
			}
		}
		if got := mobile.MultiesAddCode(link); got != code {
			t.Errorf("MultiesAddCode read %q", got)
		}
		start := time.Now()
		if err := b.addWithCode(link, "Max's tablet"); err != nil {
			t.Fatalf("add with code: %v", err)
		}
		if err := b.start(); err != nil {
			t.Fatalf("start: %v", err)
		}
		s := b.status()
		r.note("2: path B enrolled and first map in %s; status=%s network=%s self=%+v", time.Since(start).Round(time.Millisecond), s.Status, s.Network, *s.Self)
		if s.Self == nil || s.Self.OwnerName != maxm.Name || s.Self.DeviceName != "Max's tablet" || s.WorkspaceName != w1Name {
			t.Errorf("path B node %+v", s)
		}

		// The same code again, from another phone.
		again := r.newPhone("B-reuse")
		from := time.Now()
		err = again.addWithCode(link, "Someone's phone")
		k, sentence := kind(err)
		enrolls := r.app.since(from, pathIs("POST", "/api/multies/enroll"))
		redeems := r.svc.since(from, pathIs("POST", "/api/mnet/service/redeem"))
		r.note("2: reused code: app kind %q sentence %q; control answered %s %s; Multies redeem %s", k, sentence, statuses(enrolls), bodies(enrolls), statuses(redeems))
		if k != mobile.MultiesRefused || sentence == "" || len(enrolls) != 1 || enrolls[0].Status != 403 {
			t.Errorf("reused code not refused as expected")
		}
	})

	r.step(t, "3 two people, two workspaces, traffic", func(t *testing.T) {
		z.signInA(zed, zed.OrgID, "Zed's phone", "")
		if err := z.start(); err != nil {
			t.Fatalf("Z start: %v", err)
		}
		took, ok := eventually(10*time.Second, func() bool { return a.hasPeer("Max's tablet") && b.hasPeer("Olive's Pixel 9") })
		r.note("3: A sees %v; B sees %v; Z sees %v (A and B saw each other within %s)", a.peerNames(), b.peerNames(), z.peerNames(), took.Round(time.Millisecond))
		if !ok {
			t.Errorf("A and B do not see each other")
		}
		if a.hasPeer("Zed's phone") || b.hasPeer("Zed's phone") || len(z.status().Peers) != 0 {
			t.Errorf("the other workspace's device is visible")
		}
		for _, pr := range a.status().Peers {
			if pr.DeviceName == "Max's tablet" && (pr.OwnerName != maxm.Name || pr.Platform != "android") {
				t.Errorf("peer labels %+v", pr)
			}
		}
		if d, ok := a.ping(b, 45*time.Second); ok {
			r.note("3: A to B ping arrived after %s, path %s", d.Round(time.Millisecond), a.pathTo("Max's tablet"))
		} else {
			t.Errorf("A to B ping did not arrive")
		}
		if d, ok := b.ping(a, 45*time.Second); ok {
			r.note("3: B to A ping arrived after %s, path %s", d.Round(time.Millisecond), b.pathTo("Olive's Pixel 9"))
		} else {
			t.Errorf("B to A ping did not arrive")
		}
		if _, ok := z.ping(a, 5*time.Second); ok {
			t.Errorf("Z reached A across workspaces")
		} else {
			r.note("3: Z to A: nothing arrives (no route across workspaces)")
		}
	})

	r.step(t, "4 Devices page and permissions", func(t *testing.T) {
		took, list, ok := olive.pollDevices(w1, 30*time.Second, func(list []listed) bool {
			pa, pb := find(list, "Olive's Pixel 9"), find(list, "Max's tablet")
			return pa != nil && pb != nil && pa.Online != nil && *pa.Online && pb.Online != nil && *pb.Online
		})
		r.note("4: Olive's Devices page (after %s): %s", took.Round(time.Millisecond), describe(list))
		if !ok {
			t.Errorf("both devices not listed online")
		}
		_, _, ol := olive.devices(w1)
		_, ml, mm := maxm.devices(w1)
		_, _, am := ada.devices(w1)
		st, _, zm := zed.devices(w1)
		r.note("4: canRemoveAll owner=%v admin=%v member=%v; Max's list %s; Zed asking for Olive's workspace: %d %v", ol["canRemoveAll"], am["canRemoveAll"], mm["canRemoveAll"], describe(ml), st, zm["error"])
		if ol["canRemoveAll"] != true || am["canRemoveAll"] != true || mm["canRemoveAll"] != false || st != 403 {
			t.Errorf("Devices page roles wrong")
		}
		if d := find(ml, "Max's tablet"); d == nil || !d.Mine {
			t.Errorf("Max's own device not marked mine")
		}
		if d := find(ml, "Olive's Pixel 9"); d == nil || d.Mine {
			t.Errorf("Olive's device on Max's page: %+v", d)
		}
		aID := r.enrollmentOf(olive, w1, "Olive's Pixel 9")
		st, body := maxm.call("DELETE", "/api/mnet/enrollments/"+aID, nil)
		r.note("4: Max removing Olive's device: %d %s", st, trimBody(body))
		if st != 403 {
			t.Errorf("a member removed someone else's device: %d", st)
		}
		// Presence as control answers it, directly.
		pst, pres := r.servicePresence(r.controlURL(r.current()), w1, r.secret)
		r.note("4: control presence %d: %s", pst, presenceText(pres))
		// Offline and last seen.
		b.stop()
		took, list, ok = ada.pollDevices(w1, 30*time.Second, func(list []listed) bool {
			d := find(list, "Max's tablet")
			return d != nil && d.Online != nil && !*d.Online && d.LastSeen != nil
		})
		r.note("4: B stopped: listed offline with last seen after %s: %s", took.Round(time.Millisecond), describe(list))
		if !ok {
			t.Errorf("stopped device not shown offline with last seen")
		}
		if err := b.start(); err != nil {
			t.Fatalf("B restart: %v", err)
		}
		took, _, ok = ada.pollDevices(w1, 30*time.Second, func(list []listed) bool {
			d := find(list, "Max's tablet")
			return d != nil && d.Online != nil && *d.Online
		})
		r.note("4: B started again: online after %s", took.Round(time.Millisecond))
		if !ok {
			t.Errorf("restarted device not online")
		}
	})

	// Devices of the people who lose access, and their enrollment ids.
	g := track(r.newPhone("G"))
	rx := track(r.newPhone("R"))
	e := track(r.newPhone("E"))
	r.step(t, "5 removals end access", func(t *testing.T) {
		_, gl, _ := gus.addCode(w1)
		if err := g.addWithCode(gl, "Gus's phone"); err != nil {
			t.Fatal(err)
		}
		_, rl, _ := rex.addCode(w1)
		if err := rx.addWithCode(rl, "Rex's phone"); err != nil {
			t.Fatal(err)
		}
		e.signInA(bea, w1, "Bea's phone", "")
		for _, ph := range []*phone{g, rx, e} {
			if err := ph.start(); err != nil {
				t.Fatalf("%s start: %v", ph.label, err)
			}
		}
		eventually(10*time.Second, func() bool {
			return a.hasPeer("Gus's phone") && a.hasPeer("Rex's phone") && a.hasPeer("Bea's phone")
		})
		r.note("5: A sees %v", a.peerNames())

		gone := func(what string, ph *phone, deviceName string, from time.Time, limit time.Duration) {
			t.Helper()
			var fromPeers, removed time.Duration
			_, ok1 := eventually(limit, func() bool {
				if a.hasPeer(deviceName) {
					return false
				}
				fromPeers = time.Since(from)
				return true
			})
			_, ok2 := eventually(limit, func() bool {
				if !ph.status().Removed {
					return false
				}
				removed = time.Since(from)
				return true
			})
			code, _ := ph.mapNow()
			lastErr := ph.status().LastError
			id, _ := ph.creds()
			maps := r.app.since(from, both(byNode(id), pathIs("GET", "/api/map")))
			r.note("5 %s: gone from A's map %s after the action; app reports removed %s after (last_error %q); its map now answers %d; its map polls since: %s",
				what, fromPeers.Round(time.Millisecond), removed.Round(time.Millisecond), lastErr, code, statuses(maps))
			if !ok1 || !ok2 || code != 401 {
				t.Errorf("%s: access did not end (gone from peers %v, removed %v, map %d)", what, ok1, ok2, code)
			}
		}

		// An admin removes another member's device in Multies.
		bID := r.enrollmentOf(olive, w1, "Max's tablet")
		from := time.Now()
		ada.must("DELETE", "/api/mnet/enrollments/"+bID, nil, 200)
		revoked := r.back.since(from, pathIs("POST", "/api/multies/revoked"))
		r.note("5a: Ada (admin) removed Max's tablet: Multies told control %s %s (answered %s)", statuses(revoked), reqBodies(revoked), bodies(revoked))
		gone("5a admin removes device", b, "Max's tablet", from, 15*time.Second)

		// The person is removed from the workspace.
		from = time.Now()
		olive.must("DELETE", "/api/team/members/"+rex.UserID, nil, 200)
		gone("5b person removed", rx, "Rex's phone", from, 15*time.Second)
		st, _ := rex.call("POST", "/api/mnet/add-codes", map[string]string{"workspaceId": w1})
		r.note("5b: Rex making an add code afterwards: %d", st)

		// Demoted to guest: Multies sends no notice; control's next check ends it.
		from = time.Now()
		olive.must("PATCH", "/api/team/members/"+gus.UserID, map[string]string{"role": "guest"}, 200)
		notices := r.back.since(from, pathIs("POST", "/api/multies/revoked"))
		gone("5c demoted to guest", g, "Gus's phone", from, 75*time.Second)
		checks := r.svc.since(from, pathIs("POST", "/api/mnet/service/check"))
		r.note("5c: revoke notices after the demotion: %d; checks since: %s", len(notices), statuses(checks))
		st1, _, _ := gus.devices(w1)
		st2, _ := gus.call("POST", "/api/mnet/add-codes", map[string]string{"workspaceId": w1})
		probe := r.newPhone("G-probe")
		glink, _ := probe.begin("Gus again")
		ap, st3, _ := gus.allow(glink, w1, "")
		ws := ""
		if ap.Info != nil {
			ws = fmt.Sprint(ap.Info["workspaces"])
		}
		r.note("5c: Gus as guest: Devices page %d, add code %d, Allow page lists %s and allowing for the workspace answers %d", st1, st2, ws, st3)
		if st1 != 403 || st2 != 403 || st3 == 200 {
			t.Errorf("guest still has Mnet access")
		}
		mobile.MultiesCancelSignIn(probe.dir)

		// Banned by an operator.
		ops.signIn()
		from = time.Now()
		st, body := ops.call("POST", "/api/console/users/"+bea.UserID+"/ban", map[string]any{"reason": "integration rig: ban ends Mnet access"})
		r.note("5d: operator ban: %d %s", st, trimBody(body))
		if st != 200 {
			t.Fatalf("ban refused")
		}
		gone("5d banned", e, "Bea's phone", from, 15*time.Second)

		// A member removes their own device.
		b3 := track(r.newPhone("B3"))
		_, l3, _ := maxm.addCode(w1)
		if err := b3.addWithCode(l3, "Max's watch"); err != nil {
			t.Fatal(err)
		}
		if err := b3.start(); err != nil {
			t.Fatal(err)
		}
		eventually(10*time.Second, func() bool { return a.hasPeer("Max's watch") })
		from = time.Now()
		maxm.must("DELETE", "/api/mnet/enrollments/"+r.enrollmentOf(maxm, w1, "Max's watch"), nil, 200)
		gone("5e member removes own device", b3, "Max's watch", from, 15*time.Second)
	})

	r.step(t, "6 device leaves from the app", func(t *testing.T) {
		b2 := track(r.newPhone("B2"))
		b2.signInA(maxm, w1, "Max's laptop", "")
		if err := b2.start(); err != nil {
			t.Fatal(err)
		}
		if _, list, _ := olive.devices(w1); find(list, "Max's laptop") == nil {
			t.Fatalf("not listed before leaving")
		}
		from := time.Now()
		if err := b2.node.Leave(); err != nil {
			t.Fatalf("leave: %v", err)
		}
		took, _, ok := ada.pollDevices(w1, 15*time.Second, func(list []listed) bool {
			return find(list, "Max's laptop") == nil && !a.hasPeer("Max's laptop")
		})
		left := r.svc.since(from, pathIs("POST", "/api/mnet/service/left"))
		r.note("6: B2 left from the app; control told Multies %s %s; gone from the Devices page and A's map after %s", statuses(left), bodies(left), took.Round(time.Millisecond))
		if !ok {
			t.Errorf("device that left is still listed")
		}
	})

	r.step(t, "6b device leaves and Multies is not told", func(t *testing.T) {
		// Multies is up, so the removal is stored, but every left notice
		// is lost on the way. The five minute rule must catch it (step 9).
		r.svc.drop(func(req *http.Request) bool { return req.URL.Path == "/api/mnet/service/left" })
		from := time.Now()
		if err := early.node.Leave(); err != nil {
			t.Fatalf("leave: %v", err)
		}
		took, ok := eventually(10*time.Second, func() bool { return !a.hasPeer("Olive's old tablet") })
		_, list, _ := olive.devices(w1)
		left := r.svc.since(from, pathIs("POST", "/api/mnet/service/left"))
		r.note("6b: early device left with Multies' left route unreachable: gone from A's map after %s; left notices %s; still on the Devices page (enrolled %s ago): %v",
			took.Round(time.Millisecond), statuses(left), time.Since(earlyAt).Round(time.Second), find(list, "Olive's old tablet") != nil)
		if !ok {
			t.Errorf("left device still in A's map")
		}
	})

	r.step(t, "7a restart control with an empty disk", func(t *testing.T) {
		idBefore, tokBefore := a.creds()
		ipBefore := a.status().IPv4
		from := time.Now()
		r.current().kill()
		ctl := r.startControl(false)
		r.useControl(ctl)
		ready := r.waitState(ctl, "ready", 60*time.Second)
		took, ok := eventually(60*time.Second, func() bool {
			got := r.app.since(from, both(byNode(idBefore), pathIs("GET", "/api/map")))
			for _, ex := range got {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		idAfter, tokAfter := a.creds()
		maps := r.app.since(from, byNode(idBefore))
		r.note("7a: new control ready %s after the kill; A's first good map %s after; A's requests since: %s", ready.Round(time.Millisecond), took.Round(time.Millisecond), statuses(maps))
		r.note("7a: same node id %v, same token %v, same mesh address %v (%s); removed %v", idBefore == idAfter, tokBefore == tokAfter, ipBefore == a.status().IPv4, a.status().IPv4, a.status().Removed)
		if !ok || idBefore != idAfter || tokBefore != tokAfter || ipBefore != a.status().IPv4 || a.status().Removed {
			t.Errorf("device did not continue unchanged")
		}
		r.noStatus("7a A after restart", maps, 401, 403)
	})

	k1 := track(r.newPhone("K1"))
	var k2dir string
	r.step(t, "7b kill control during a write", func(t *testing.T) {
		// An acknowledged enrollment, then an immediate hard stop.
		_, l1, _ := olive.addCode(w1)
		if err := k1.addWithCode(l1, "Olive's spare"); err != nil {
			t.Fatal(err)
		}
		acked := time.Now()
		r.current().kill()
		ctl := r.startControl(true)
		r.useControl(ctl)
		code, err := k1.mapNow()
		r.note("7b: K1 enrollment acknowledged, control killed %s later; after restart K1's map answers %d %v", time.Since(acked).Round(time.Millisecond), code, err)
		if code != 200 {
			t.Errorf("acknowledged enrollment lost")
		}
		if err := k1.start(); err != nil {
			t.Fatalf("K1 start: %v", err)
		}

		// The state write itself is held; control dies while it waits;
		// then the write reaches Multies. The phone never got an answer.
		k2 := track(r.newPhone("K2"))
		k2dir = k2.dir
		_, l2, _ := olive.addCode(w1)
		heldFrom := time.Now()
		g := r.svc.hold(func(req *http.Request) bool { return req.Method == "PUT" && req.URL.Path == "/api/mnet/service/state" })
		done := make(chan error, 1)
		go func() { done <- k2.addWithCode(l2, "Olive's other spare") }()
		select {
		case <-g.arrived:
		case <-time.After(30 * time.Second):
			t.Fatal("no state write arrived")
		}
		r.current().kill()
		g.decide <- true
		err = <-done
		k, sentence := kind(err)
		var held []exchange
		eventually(10*time.Second, func() bool {
			held = r.svc.since(heldFrom, pathIs("PUT", "/api/mnet/service/state"))
			return len(held) > 0 && held[0].Status != 0
		})
		ctl = r.startControl(true)
		r.useControl(ctl)
		pst, pres := r.servicePresence(r.controlURL(ctl), w1, r.secret)
		_, list, _ := olive.devices(w1)
		r.note("7b: write held, control killed, then the write went on to Multies (answered %s): app got kind %q %q; after restart presence %d %s; Devices page %s",
			statuses(held[:min(1, len(held))]), k, sentence, pst, presenceText(pres), describe(list))
		// Try again with a new code from the same phone.
		_, l3, _ := olive.addCode(w1)
		err = k2.addWithCode(l3, "Olive's other spare")
		_, list, _ = olive.devices(w1)
		r.note("7b: K2 tries again with a new code: %v; Devices page now %s", err, describe(list))
		if err != nil {
			t.Errorf("retry with a new code failed: %v", err)
		}
	})

	r.step(t, "7c remove a device while control is down", func(t *testing.T) {
		k1ID := r.enrollmentOf(olive, w1, "Olive's spare")
		id, _ := k1.creds()
		r.current().kill()
		from := time.Now()
		olive.must("DELETE", "/api/mnet/enrollments/"+k1ID, nil, 200)
		notice := r.back.since(from, pathIs("POST", "/api/multies/revoked"))
		// The wake call must not change Multies' answer while control is down.
		_, _, codeAnswer := olive.addCode(w1)
		r.note("7c: K1 removed in Multies while control was down: notice %s; an add code made meanwhile answered keys %v", statuses(notice), keys(codeAnswer))
		started := time.Now()
		ctl := r.startControl(false)
		r.useControl(ctl)
		r.waitState(ctl, "ready", 60*time.Second)
		took, ok := eventually(30*time.Second, func() bool { return k1.status().Removed })
		maps := r.app.since(started, both(byNode(id), pathIs("GET", "/api/map")))
		relay := r.app.since(started, both(byNode(id), pathIs("GET", "/api/relay/ws")))
		r.note("7c: after start K1's map polls %s, relay %s; app reports removed after %s", statuses(maps), statuses(relay), took.Round(time.Millisecond))
		r.noStatus("7c K1 after start", maps, 200)
		r.noStatus("7c K1 relay after start", relay, 101)
		if !ok {
			t.Errorf("K1 not told it was removed")
		}
	})

	r.step(t, "7d two control instances", func(t *testing.T) {
		older := r.current()
		from := time.Now()
		newer := r.startControl(true)
		// The newer claims on its first gated request.
		id, tok := a.creds()
		req, _ := http.NewRequest("GET", r.controlURL(newer)+"/api/map?since=0", nil)
		req.Header.Set("X-Node-ID", id)
		req.Header.Set("X-Node-Token", tok)
		res, err := http.DefaultClient.Do(req)
		claimStatus := -1
		if err == nil {
			claimStatus = res.StatusCode
			res.Body.Close()
		}
		claims := r.svc.since(from, func(ex *exchange) bool { return ex.Method == "PUT" && ex.ReqHeader.Get("X-Mnet-State-Claim") == "true" })
		// A durable change at the older one: an enrollment.
		k3 := track(r.newPhone("K3"))
		_, l, _ := olive.addCode(w1)
		err = k3.addWithCode(l, "Olive's third spare")
		k, sentence := kind(err)
		writes := r.svc.since(from, pathIs("PUT", "/api/mnet/service/state"))
		took, superseded := eventually(15*time.Second, func() bool { return r.controlState(older) == "superseded" })
		// The phones keep asking the older one for a while.
		time.Sleep(8 * time.Second)
		olderAnswers := r.app.since(from, nil)
		r.note("7d: newer instance's first map %d; claims %s; enrollment at the older: kind %q %q; state writes %s %s; older superseded %v after %s",
			claimStatus, statuses(claims), k, sentence, statuses(writes), errorCodes(writes), superseded, took.Round(time.Millisecond))
		r.note("7d: everything the older answered phones since the newer started: %s", statuses(olderAnswers))
		r.noStatus("7d older instance", olderAnswers, 401)
		r.useControl(newer)
		switched := time.Now()
		ok := false
		took, ok = eventually(30*time.Second, func() bool {
			for _, ex := range r.app.since(switched, both(byNode(id), pathIs("GET", "/api/map"))) {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		r.note("7d: phones moved to the newer instance; A's map good again after %s; A removed %v", took.Round(time.Millisecond), a.status().Removed)
		if !superseded || !ok || a.status().Removed {
			t.Errorf("two instances: superseded %v, A back %v", superseded, ok)
		}
		older.kill()
	})

	r.step(t, "8a Multies down while control runs", func(t *testing.T) {
		idA, _ := a.creds()
		from := time.Now()
		r.multies.kill()
		// A device leaves while Multies is down: control cannot store the
		// removal, but the device is gone at once and the leave is answered
		// 200; control stores the removal and tells Multies once it is back.
		_, presBefore := r.servicePresence(r.controlURL(r.current()), w1, r.secret)
		leaver, err := mobile.NewNode(k2dir)
		if err != nil {
			t.Fatal(err)
		}
		leaveFrom := time.Now()
		leaveErr := leaver.Leave()
		leaver.Close()
		leaves := r.app.since(leaveFrom, pathIs("POST", "/api/leave"))
		r.note("8a: K2 left while Multies was down: control answered %s %s; the app's Leave returned %v", statuses(leaves), bodies(leaves), leaveErr)
		if leaveErr != nil || len(leaves) == 0 || leaves[len(leaves)-1].Status != 200 {
			t.Errorf("K2's leave while Multies was down: %s, Leave returned %v", statuses(leaves), leaveErr)
		}
		_, presAfter := r.servicePresence(r.controlURL(r.current()), w1, r.secret)
		if before, after := presenceCount(presBefore), presenceCount(presAfter); after != before-1 {
			t.Errorf("control still lists K2 after it left while Multies was down: %d devices before, %d after", before, after)
		}
		// A refused or unreachable enrollment while Multies is down.
		probe := r.newPhone("down-probe")
		err = probe.addWithCode("mnet://multies/add?c="+randomText(), "Probe")
		k, sentence := kind(err)
		// At least one check round must fail.
		var failed bool
		took, _ := eventually(80*time.Second, func() bool {
			failed = r.current().loggedSince(from, "multies check:")
			return failed && time.Since(from) > 65*time.Second
		})
		maps := r.app.since(from, both(byNode(idA), pathIs("GET", "/api/map")))
		checks := r.svc.since(from, pathIs("POST", "/api/mnet/service/check"))
		left := r.svc.since(from, pathIs("POST", "/api/mnet/service/left"))
		r.note("8a: Multies stopped for %s; enrollment meanwhile: kind %q %q; checks %s; left notices %s; A's maps %s; A removed %v paused %v",
			took.Round(time.Second), k, sentence, statuses(checks), statuses(left), statuses(maps), a.status().Removed, a.status().Paused)
		r.noStatus("8a A while Multies is down", maps, 401, 403)
		if a.status().Removed || !failed {
			t.Errorf("A removed %v, a failed check seen %v", a.status().Removed, failed)
		}
		restarted := time.Now()
		r.startMulties()
		up := time.Since(restarted)
		took, ok := eventually(80*time.Second, func() bool {
			for _, ex := range r.svc.since(restarted, pathIs("POST", "/api/mnet/service/check")) {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		pst, pres := r.servicePresence(r.controlURL(r.current()), w1, r.secret)
		r.note("8a: Multies back after %s; next successful check %s later; A removed %v; control's presence: %d %s", up.Round(time.Second), took.Round(time.Second), a.status().Removed, pst, presenceText(pres))
		if !ok {
			t.Errorf("no successful check after Multies came back")
		}
		// The check rounds store K2's removal and tell Multies, which then
		// drops it from the Devices page.
		var told []exchange
		gone, isGone := eventually(150*time.Second, func() bool {
			told = r.svc.since(restarted, pathIs("POST", "/api/mnet/service/left"))
			_, list, _ := olive.devices(w1)
			return find(list, "Olive's other spare") == nil
		})
		r.note("8a: K2 off the Devices page %s after Multies came back: %v; left notices since %s", gone.Round(time.Second), isGone, statuses(told))
		if !isGone {
			t.Errorf("K2, which left while Multies was down, is still on the Devices page after Multies came back")
		}
	})

	r.step(t, "8b Multies down when control starts", func(t *testing.T) {
		idA, _ := a.creds()
		from := time.Now()
		r.current().kill()
		r.multies.kill()
		ctl := r.startControl(false)
		r.useControl(ctl)
		time.Sleep(20 * time.Second)
		state := r.controlState(ctl)
		maps := r.app.since(from, both(byNode(idA), pathIs("GET", "/api/map")))
		r.note("8b: control started with Multies down: state %q after 20 s; A's maps %s", state, statuses(maps))
		restarted := time.Now()
		r.startMulties()
		up := time.Since(restarted)
		ready := r.waitState(ctl, "ready", 90*time.Second)
		took, ok := eventually(60*time.Second, func() bool {
			for _, ex := range r.app.since(restarted, both(byNode(idA), pathIs("GET", "/api/map"))) {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		maps = r.app.since(from, both(byNode(idA), pathIs("GET", "/api/map")))
		r.note("8b: Multies up after %s; control ready %s after that by itself; A's map good %s after Multies; A's maps over the whole time %s; removed %v",
			up.Round(time.Second), ready.Round(time.Millisecond), took.Round(time.Millisecond), statuses(maps), a.status().Removed)
		r.noStatus("8b A", maps, 401, 403)
		if state != "loading" || !ok || a.status().Removed {
			t.Errorf("control did not wait and recover by itself")
		}
	})

	r.step(t, "10a Multies refuses state writes but answers checks", func(t *testing.T) {
		h := track(r.newPhone("H"))
		_, hl, _ := olive.addCode(w1)
		if err := h.addWithCode(hl, "Olive's spare tablet"); err != nil {
			t.Fatal(err)
		}
		if err := h.start(); err != nil {
			t.Fatal(err)
		}
		eventually(10*time.Second, func() bool { return a.hasPeer("Olive's spare tablet") })
		hID := r.enrollmentOf(olive, w1, "Olive's spare tablet")
		hNode, _ := h.creds()
		r.sql(`CREATE TRIGGER rig_refuse_state BEFORE INSERT ON mnet_control_state BEGIN SELECT RAISE(ABORT, 'refused by the rig'); END`)
		from := time.Now()
		olive.must("DELETE", "/api/mnet/enrollments/"+hID, nil, 200)
		var peersGone, removedAt time.Duration
		_, ok1 := eventually(10*time.Second, func() bool {
			if a.hasPeer("Olive's spare tablet") {
				return false
			}
			peersGone = time.Since(from)
			return true
		})
		_, ok2 := eventually(10*time.Second, func() bool {
			if !h.status().Removed {
				return false
			}
			removedAt = time.Since(from)
			return true
		})
		code, _ := h.mapNow()
		revoked := r.back.since(from, pathIs("POST", "/api/multies/revoked"))
		relay := r.app.since(from, both(byNode(hNode), pathIs("GET", "/api/relay/ws")))
		r.note("10a: state writes refused by a trigger; H removed in Multies: notice %s, gone from A's map %s after, app says removed %s after, its map answers %d, its relay %s",
			statuses(revoked), peersGone.Round(time.Millisecond), removedAt.Round(time.Millisecond), code, statuses(relay))
		r.noStatus("10a H relay after removal", relay, 101)
		if !ok1 || !ok2 || code != 401 {
			t.Errorf("a denied device kept access while its removal could not be stored")
		}
		// A check round comes and goes while writes are still refused.
		checked, ok3 := eventually(75*time.Second, func() bool {
			for _, ex := range r.svc.since(from, pathIs("POST", "/api/mnet/service/check")) {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		time.Sleep(2 * time.Second)
		puts := r.svc.since(from, pathIs("PUT", "/api/mnet/service/state"))
		r.note("10a: a check answered %s after the removal (%v); state writes meanwhile %s %s; H still refused: map %d",
			checked.Round(time.Second), ok3, statuses(puts), errorCodes(puts), func() int { c, _ := h.mapNow(); return c }())
		r.sql(`DROP TRIGGER rig_refuse_state`)
		recovered := time.Now()
		stored, ok4 := eventually(80*time.Second, func() bool {
			for _, ex := range r.svc.since(recovered, pathIs("PUT", "/api/mnet/service/state")) {
				if ex.Status == 200 {
					return true
				}
			}
			return false
		})
		// The removal is in the stored state: a new control from an empty
		// disk does not know the device.
		r.current().kill()
		ctl := r.startControl(true)
		r.useControl(ctl)
		code, _ = h.mapNow()
		_, pres := r.servicePresence(r.controlURL(ctl), w1, r.secret)
		listed := strings.Contains(fmt.Sprint(pres), hID)
		r.note("10a: writes allowed again; a write stored %s later (%v); after a restart from the stored state H's map answers %d and presence lists it: %v",
			stored.Round(time.Second), ok4, code, listed)
		if !ok4 || code != 401 || listed {
			t.Errorf("the removal was not stored once writes recovered")
		}
	})

	r.step(t, "10b enroll flood with made-up add codes", func(t *testing.T) {
		idA, _ := a.creds()
		join := func(label, name string) (error, time.Duration) {
			ph := track(r.newPhone(label))
			_, l, _ := olive.addCode(w1)
			start := time.Now()
			err := ph.addWithCode(l, name)
			return err, time.Since(start)
		}
		for _, round := range []struct {
			name string
			addr func(int) string
		}{
			{"one address", func(int) string { return "203.0.113.9" }},
			{"many addresses", func(n int) string { return fmt.Sprintf("198.18.%d.%d", n/250, n%250+1) }},
		} {
			from := time.Now()
			stop := make(chan struct{})
			result := r.flood(6, round.addr, stop)
			time.Sleep(10 * time.Second)
			err, took := join("F-"+strings.ReplaceAll(round.name, " ", "-"), "Olive's "+round.name+" phone")
			k, _ := kind(err)
			// Keep flooding across one check round.
			eventually(70*time.Second, func() bool {
				for _, ex := range r.svc.since(from, pathIs("POST", "/api/mnet/service/check")) {
					if ex.Status != 0 {
						return true
					}
				}
				return false
			})
			close(stop)
			summary := result()
			redeems := r.svc.since(from, pathIs("POST", "/api/mnet/service/redeem"))
			checks := r.svc.since(from, pathIs("POST", "/api/mnet/service/check"))
			maps := r.app.since(from, both(byNode(idA), pathIs("GET", "/api/map")))
			r.note("10b (%s): flood %s; Multies got %d redeems (%s) and answered checks %s; A's maps %s; a real person at 127.0.0.1 joining during it: %v (kind %q) in %s",
				round.name, summary, len(redeems), statuses(redeems), statuses(checks), statuses(maps), err == nil, k, took.Round(time.Millisecond))
			r.noStatus("10b A during the flood", maps, 401, 403, 429)
			r.noStatus("10b checks during the flood", checks, 429, 503)
			if round.name == "one address" && err != nil {
				t.Errorf("a real person could not join during a flood from one address: %v", err)
			}
			// Let the per-minute budgets refill before the next round.
			time.Sleep(65 * time.Second)
		}
	})

	r.step(t, "10c an old blob stored again as a newer generation", func(t *testing.T) {
		idA, _ := a.creds()
		r.current().kill()
		rows := r.stateRows()
		if len(rows) < 2 {
			t.Fatalf("need two stored generations, have %v", rows)
		}
		head, old := rows[0], rows[len(rows)-1]
		injected := head.Generation + 1
		r.sql(`INSERT INTO mnet_control_state (scope, generation, epoch, write_id, writer, sha256, size, created_at, data)
			SELECT scope, ?, ?, 'rigReplayWrite00000001', 'rigReplayWriter0000001', sha256, size, ?, data FROM mnet_control_state WHERE scope = ? AND generation = ?`,
			injected, head.Epoch+1, time.Now().UnixMilli(), stateScope, old.Generation)
		from := time.Now()
		ctl := r.startControl(false)
		r.useControl(ctl)
		time.Sleep(25 * time.Second)
		state := r.controlState(ctl)
		puts := r.svc.since(from, pathIs("PUT", "/api/mnet/service/state"))
		gets := r.svc.since(from, pathIs("GET", "/api/mnet/service/state"))
		answers := r.app.since(from, byNode(idA))
		r.note("10c: generation %d (sealed as %d) stored again as %d: control %q after 25 s; it read %s and wrote %d times; A got %s",
			old.Generation, old.Generation, injected, state, statuses(gets), len(puts), statuses(answers))
		for _, line := range ctl.linesSince(from, "state:") {
			r.note("10c: control said: %s", line)
		}
		r.noStatus("10c A while the replayed state is offered", answers, 200, 401, 403)
		if state != "loading" || len(puts) != 0 {
			t.Errorf("control served or wrote over a replayed state")
		}
		r.sql(`DELETE FROM mnet_control_state WHERE scope = ? AND generation = ?`, stateScope, injected)
		recovered := time.Now()
		ready := r.waitState(ctl, "ready", 60*time.Second)
		took, ok := r.firstGood(idA, recovered, 60*time.Second)
		r.note("10c: replayed row taken away: control ready %s later by itself, A's map good %s later (%v), A removed %v", ready.Round(time.Millisecond), took.Round(time.Millisecond), ok, a.status().Removed)
		if !ok || a.status().Removed {
			t.Errorf("control did not recover after the replayed row went")
		}
	})

	r.step(t, "10d a short map lifetime", func(t *testing.T) {
		r.app.rewriteMap(10)
		a.stop()
		if err := a.start(); err != nil {
			t.Fatal(err)
		}
		before := a.peerNames()
		from := time.Now()
		r.current().kill()
		took, dropped := eventually(40*time.Second, func() bool { s := a.status(); return len(s.Peers) == 0 && s.Paused })
		r.note("10d: maps said valid_for_s 10; control stopped; A had peers %v and dropped them %s later (%v), paused %v, removed %v",
			before, took.Round(time.Millisecond), dropped, a.status().Paused, a.status().Removed)
		r.app.rewriteMap(0)
		ctl := r.startControl(true)
		r.useControl(ctl)
		back, ok := eventually(40*time.Second, func() bool { s := a.status(); return len(s.Peers) > 0 && !s.Paused && s.Status == "up" })
		r.note("10d: control back: A has peers %v again %s after (%v), removed %v", a.peerNames(), back.Round(time.Millisecond), ok, a.status().Removed)
		if len(before) == 0 || !dropped || a.status().Removed || !ok || time.Since(from) < 0 {
			t.Errorf("map lifetime: dropped %v, back %v", dropped, ok)
		}
	})

	r.step(t, "10e a database failure during a join", func(t *testing.T) {
		j := track(r.newPhone("J"))
		_, link, _ := olive.addCode(w1)
		r.sql(`CREATE TRIGGER rig_refuse_enroll BEFORE INSERT ON mnet_enrollments BEGIN SELECT RAISE(ABORT, 'refused by the rig'); END`)
		from := time.Now()
		err := j.addWithCode(link, "Olive's retry phone")
		k, sentence := kind(err)
		redeems := r.svc.since(from, pathIs("POST", "/api/mnet/service/redeem"))
		enrolls := r.app.since(from, pathIs("POST", "/api/multies/enroll"))
		r.sql(`DROP TRIGGER rig_refuse_enroll`)
		err2 := j.addWithCode(link, "Olive's retry phone")
		r.note("10e: Multies' database refused the enrollment: Multies answered %s, control %s %s, app kind %q %q; the same code afterwards: %v",
			statuses(redeems), statuses(enrolls), bodies(enrolls), k, sentence, err2)
		if len(redeems) != 1 || redeems[0].Status != 503 || k != mobile.MultiesDown || err2 != nil {
			t.Errorf("a database failure was not a try-again that left the code usable")
		}
	})

	r.step(t, "8c paused after 15 minutes without Multies", func(t *testing.T) {
		if os.Getenv("MNET_RIG_HOLD") != "1" {
			r.note("8c: NOT RUN: the 15 minute pause (set MNET_RIG_HOLD=1; it adds about 17 minutes)")
			return
		}
		idA, _ := a.creds()
		from := time.Now()
		r.multies.kill()
		took, held := eventually(18*time.Minute, func() bool {
			return r.current().loggedSince(from, "devices enrolled through Multies are paused")
		})
		_, paused := eventually(30*time.Second, func() bool { return a.status().Paused })
		maps := r.app.since(from, both(byNode(idA), pathIs("GET", "/api/map")))
		r.note("8c: Multies down: control paused its devices %s after; A reports paused %v, removed %v; A's maps %s", took.Round(time.Second), paused, a.status().Removed, statuses(maps))
		r.noStatus("8c A while Multies is down", maps, 401)
		restarted := time.Now()
		r.startMulties()
		tookResume, resumed := eventually(90*time.Second, func() bool {
			return r.current().loggedSince(restarted, "devices enrolled through Multies resume")
		})
		tookBack, back := eventually(30*time.Second, func() bool { s := a.status(); return !s.Paused && s.Status == "up" })
		r.note("8c: Multies back: control resumed %s after; A connected again %s after that, removed %v", tookResume.Round(time.Second), tookBack.Round(time.Millisecond), a.status().Removed)
		if !held || !paused || a.status().Removed || !resumed || !back {
			t.Errorf("pause: held %v, A paused %v, resumed %v, A back %v", held, paused, resumed, back)
		}
	})

	r.step(t, "9 expired code, presence rule, wake, bursts", func(t *testing.T) {
		// The code made at the start is past its five minutes.
		if wait := 305*time.Second - time.Since(agingAt); wait > 0 {
			time.Sleep(wait)
		}
		x := r.newPhone("X")
		from := time.Now()
		err := x.addWithCode(agingLink, "Late phone")
		k, sentence := kind(err)
		enrolls := r.app.since(from, pathIs("POST", "/api/multies/enroll"))
		redeems := r.svc.since(from, pathIs("POST", "/api/mnet/service/redeem"))
		r.note("9: code used %s after it was made: app kind %q %q; control %s %s; Multies redeem %s", time.Since(agingAt).Round(time.Second), k, sentence, statuses(enrolls), bodies(enrolls), statuses(redeems))
		if k != mobile.MultiesRefused || len(enrolls) != 1 || enrolls[0].Status != 403 {
			t.Errorf("expired code not refused")
		}

		// The early device left but Multies was never told; its enrollment
		// is older than five minutes and control no longer holds it, so the
		// Devices page drops it. K3's enrollment (its answer was lost when
		// the older control was superseded) has no device either.
		r.svc.clearDrops()
		if wait := 305*time.Second - time.Since(earlyAt); wait > 0 {
			time.Sleep(wait)
		}
		_, before, _ := olive.devices(w1)
		_, after, _ := olive.devices(w1)
		r.note("9: Devices page %s after the early device was enrolled: early listed %v (again %v); K3's orphaned enrollment listed %v; K2 (left while Multies was down) listed %v",
			time.Since(earlyAt).Round(time.Second), find(before, "Olive's old tablet") != nil, find(after, "Olive's old tablet") != nil,
			find(before, "Olive's third spare") != nil, find(before, "Olive's other spare") != nil)
		if find(before, "Olive's old tablet") != nil || find(after, "Olive's old tablet") != nil {
			t.Errorf("a device that left is still listed after five minutes")
		}
		if find(before, "Olive's other spare") != nil {
			t.Errorf("K2, which left while Multies was down, is still listed")
		}

		// The wake calls Multies made.
		wakes := r.back.since(time.Time{}, pathIs("GET", "/healthz"))
		withSecret := 0
		for _, w := range wakes {
			if w.ReqHeader.Get("Authorization") != "" || w.ReqHeader.Get("Cookie") != "" {
				withSecret++
			}
		}
		r.note("9: wake calls %d (%s), with a secret or cookie: %d, spacing %s", len(wakes), statuses(wakes), withSecret, spacing(wakes))
		if withSecret != 0 {
			t.Errorf("a wake call carried a credential")
		}
		for _, line := range r.wakeAnalysis(wakes) {
			r.note("9: wake: %s", line)
		}
		// The service routes refuse a browser's cookie or origin even with the secret.
		r.note("9: Multies service/check with the secret and a Cookie: %d; with an Origin: %d", serviceWith(r.appURL, r.secret, "Cookie", "a=b"), serviceWith(r.appURL, r.secret, "Origin", r.appURL))

		// Service routes under a burst.
		r.note("9: Multies service/check, 150 calls 15 at a time with the secret: %s", burst(150, 15, func() int {
			return post(r.appURL+"/api/mnet/service/check", r.secret, `{"enrollmentIds":["enr_rig_unknown"]}`)
		}))
		rowsBefore := r.sql(`SELECT COUNT(*) AS n FROM api_rate_limits`)
		r.note("9: Multies service/check, 40 calls with a wrong secret: %s", burst(40, 1, func() int {
			return post(r.appURL+"/api/mnet/service/check", randomText(), `{"enrollmentIds":[]}`)
		}))
		rowsAfter := r.sql(`SELECT COUNT(*) AS n FROM api_rate_limits`)
		r.note("9: rows in Multies' rate limit table before and after the wrong-secret calls: %s %s", rowsBefore, rowsAfter)
		if rowsBefore != rowsAfter {
			t.Errorf("calls without the secret wrote to the database")
		}
		ctlURL := r.controlURL(r.current())
		r.note("9: control presence, 150 calls 15 at a time with the secret: %s", burst(150, 15, func() int {
			st, _ := r.servicePresence(ctlURL, w1, r.secret)
			return st
		}))
		r.note("9: control presence, 40 calls with a wrong secret: %s", burst(40, 1, func() int {
			st, _ := r.servicePresence(ctlURL, w1, randomText())
			return st
		}))
		r.note("9: control enroll/begin, 40 calls from one address: %s", burst(40, 1, func() int {
			key, _ := base64.RawURLEncoding.DecodeString(randomText())
			return post(r.phoneControl()+"/api/multies/enroll/begin", "", `{"pubkey":"`+base64.StdEncoding.EncodeToString(key)+`"}`)
		}))
		// Multies' two service budgets: fill the one for joins (300 a minute)
		// with made-up codes straight from here, then ask a check.
		redeem := func() int {
			return post(r.appURL+"/api/mnet/service/redeem", r.secret,
				`{"code":"`+randomText()+`","deviceKey":"`+randomText()+`","deviceName":"Flood","platform":"android"}`)
		}
		joins := burst(330, 15, redeem)
		checkAfter := post(r.appURL+"/api/mnet/service/check", r.secret, `{"enrollmentIds":["enr_rig_unknown"]}`)
		r.note("9: Multies service/redeem, 330 calls 15 at a time with the secret and made-up codes: %s; service/check right after: %d", joins, checkAfter)
		if checkAfter != 200 || !strings.Contains(joins, "429") {
			t.Errorf("the join budget was not filled, or filling it stopped the checks")
		}
		throttled := r.svc.since(time.Time{}, func(ex *exchange) bool { return ex.Status == 429 })
		r.note("9: control's calls Multies answered 429 over the whole run: %d", len(throttled))
		if len(throttled) != 0 {
			t.Errorf("Multies throttled control")
		}
	})

	r.step(t, "contract", func(t *testing.T) {
		for _, line := range r.checkContract() {
			r.note("contract: %s", line)
		}
	})
}

// step runs one part as a subtest, with the rig's helpers reporting to it.
func (r *rig) step(parent *testing.T, name string, fn func(t *testing.T)) {
	parent.Run(name, func(t *testing.T) {
		prev := r.t
		r.t = t
		defer func() { r.t = prev }()
		fn(t)
	})
}

func (r *rig) current() *proc {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.controls[len(r.controls)-1]
}

func anyMap(v url.Values) map[string]any {
	m := map[string]any{}
	for k := range v {
		m[k] = true
	}
	return m
}

func describe(list []listed) string {
	var parts []string
	for _, d := range list {
		on := "unknown"
		if d.Online != nil {
			on = fmt.Sprint(*d.Online)
		}
		seen := "none"
		if d.LastSeen != nil {
			seen = "set"
		}
		parts = append(parts, fmt.Sprintf("%q of %s (mine %v, online %s, last seen %s)", d.DeviceName, d.UserName, d.Mine, on, seen))
	}
	return "[" + strings.Join(parts, "; ") + "]"
}

func presenceCount(m map[string]any) int {
	devs, _ := m["devices"].([]any)
	return len(devs)
}

func presenceText(m map[string]any) string {
	devs, _ := m["devices"].([]any)
	var parts []string
	for _, d := range devs {
		dm, _ := d.(map[string]any)
		parts = append(parts, fmt.Sprintf("{keys %v online %v mesh_ip %v}", keys(dm), dm["online"], dm["mesh_ip"]))
	}
	return fmt.Sprintf("%d devices %s", len(devs), strings.Join(parts, " "))
}

// bodies shows the JSON answers of failed exchanges (sentences only).
func bodies(list []exchange) string {
	var parts []string
	for _, ex := range list {
		m := getJSON(ex.RespBody)
		if v, ok := m["error"]; ok {
			parts = append(parts, fmt.Sprintf("%v", v))
		} else if v, ok := m["removed"]; ok {
			parts = append(parts, fmt.Sprintf("removed=%v", v))
		}
	}
	return "[" + strings.Join(parts, " | ") + "]"
}

func reqBodies(list []exchange) string {
	var parts []string
	for _, ex := range list {
		parts = append(parts, fmt.Sprintf("keys %v", keys(getJSON(ex.ReqBody))))
	}
	return strings.Join(parts, " ")
}

func errorCodes(list []exchange) string {
	var parts []string
	for _, ex := range list {
		m := getJSON(ex.RespBody)
		if e, ok := m["error"].(map[string]any); ok {
			parts = append(parts, fmt.Sprintf("%d %v", ex.Status, e["code"]))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func spacing(list []exchange) string {
	var parts []string
	for i := 1; i < len(list); i++ {
		parts = append(parts, list[i].At.Sub(list[i-1].At).Round(time.Second).String())
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func post(u, secret, body string) int {
	req, _ := http.NewRequest("POST", u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		return -1
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

// burst makes n calls, par at a time, and counts the answers.
func burst(n, par int, call func() int) string {
	var mu sync.Mutex
	counts := map[int]int{}
	var order []int
	var wg sync.WaitGroup
	sem := make(chan struct{}, par)
	start := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			st := call()
			mu.Lock()
			if _, ok := counts[st]; !ok {
				order = append(order, st)
			}
			counts[st]++
			mu.Unlock()
			<-sem
		}()
	}
	wg.Wait()
	var parts []string
	for _, s := range order {
		parts = append(parts, fmt.Sprintf("%d x%d", s, counts[s]))
	}
	return strings.Join(parts, ", ") + fmt.Sprintf(" in %s", time.Since(start).Round(time.Millisecond))
}

// serviceWith calls Multies' service/check with the secret and one extra
// header a browser would send.
func serviceWith(base, secret, header, value string) int {
	req, _ := http.NewRequest("POST", base+"/api/mnet/service/check", strings.NewReader(`{"enrollmentIds":["enr_rig_unknown"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set(header, value)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return -1
	}
	res.Body.Close()
	return res.StatusCode
}

// wakeAnalysis checks the wake calls against what should have caused them:
// GET /api/mnet/authorize for enrollment and POST /api/mnet/add-codes, at
// most one wake a minute per Multies process.
func (r *rig) wakeAnalysis(wakes []exchange) []string {
	r.mu.Lock()
	calls := append([]browserCall(nil), r.browser...)
	starts := append([]time.Time(nil), r.multiesUp...)
	r.mu.Unlock()
	process := func(at time.Time) int {
		n := -1
		for i, s := range starts {
			if !at.Before(s) {
				n = i
			}
		}
		return n
	}
	var out []string
	expected, matched, unexpected, tooSoon := 0, 0, 0, 0
	last := map[int]time.Time{}
	used := map[int]bool{}
	for _, c := range calls {
		trigger := (c.Method == "GET" && strings.HasPrefix(c.Path, "/api/mnet/authorize?") && strings.Contains(c.Path, "capability=enroll")) ||
			(c.Method == "POST" && c.Path == "/api/mnet/add-codes")
		if !trigger {
			continue
		}
		pr := process(c.At)
		if prev, ok := last[pr]; ok && c.At.Sub(prev) < 60*time.Second {
			continue
		}
		expected++
		found := false
		for i, w := range wakes {
			if !used[i] && !w.At.Before(c.At.Add(-time.Second)) && w.At.Sub(c.At) < 3*time.Second {
				used[i], found = true, true
				last[pr] = w.At
				break
			}
		}
		if found {
			matched++
		} else {
			last[pr] = c.At
		}
	}
	for i, w := range wakes {
		if !used[i] {
			unexpected++
		}
		for j := 0; j < i; j++ {
			if process(wakes[j].At) == process(w.At) && w.At.Sub(wakes[j].At) < 60*time.Second {
				tooSoon++
			}
		}
	}
	out = append(out, fmt.Sprintf("%d wakes due (an enrolling Allow page or an add code, more than a minute after the last wake of that Multies process), %d sent; %d wakes without a cause; %d less than a minute after another of the same process",
		expected, matched, unexpected, tooSoon))
	if matched != expected || unexpected != 0 || tooSoon != 0 {
		r.t.Errorf("wake calls do not match the rule: %s", out[0])
	}
	return out
}

// deviceKeyOf is the contract's deviceKey of a standard base64 public key.
func deviceKeyOf(pub string) string {
	raw, err := base64.StdEncoding.DecodeString(pub)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
