package sharing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/netmap"
)

func key(n byte) string {
	b := make([]byte, 32)
	b[0] = n
	return base64.StdEncoding.EncodeToString(b)
}

// server stands in for the control server's /api/map and /api/sharing.
type server struct {
	*httptest.Server
	mu      sync.Mutex
	m       netmap.Map
	status  int // of /api/sharing, 0 for 200
	ops     []netmap.SharingOp
	raw     []string
	onOp    func(op netmap.SharingOp)
	refuse  func(op netmap.SharingOp) bool // answered 400
	tries   int                            // requests answered with status
	history bool
}

func newServer(t *testing.T) *server {
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Header.Get("X-Node-ID") != "node-1" || r.Header.Get("X-Node-Token") != "token-1" || r.URL.RawQuery != "" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/api/map" {
			if r.Header.Get(netmap.CapsHeader) != "access1" {
				t.Error("the map is asked for without saying what this device can do")
			}
			json.NewEncoder(w).Encode(s.m)
			return
		}
		if s.status != 0 {
			s.tries++
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(s.status)
			return
		}
		op := netmap.SharingOp{Op: "get"}
		if r.Method == http.MethodPost {
			var body json.RawMessage
			json.NewDecoder(r.Body).Decode(&body)
			json.Unmarshal(body, &op)
			if s.refuse != nil && s.refuse(op) {
				w.WriteHeader(400)
				return
			}
			s.raw = append(s.raw, string(body))
		}
		s.ops = append(s.ops, op)
		if s.onOp != nil {
			s.onOp(op)
		}
		grants := []netmap.ViewGrant{}
		if s.m.Self.Sharing != nil {
			for _, g := range s.m.Self.Sharing.Grants {
				grants = append(grants, netmap.ViewGrant{Kind: g.Kind, ID: g.ID, Level: g.Level, Name: "from server"})
			}
		}
		json.NewEncoder(w).Encode(netmap.DeviceView{Device: netmap.ViewDevice{ID: "enr_me", Name: "Phone", Platform: "android"}, Grants: grants,
			People: []netmap.ViewPerson{{ID: "usr_sam", Name: "Sam"}}, Devices: []netmap.ViewDevice{{ID: "enr_tab", Name: "Tablet", Platform: "android"}}, Policy: netmap.ViewPolicy{AlwaysAllowed: true}})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) set(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

func (s *server) sent(op string) (out []netmap.SharingOp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.ops {
		if o.Op == op {
			out = append(out, o)
		}
	}
	return out
}

var (
	me     = access.Device{ID: "enr_me", OwnerID: "usr_bidur", Platform: "android"}
	tablet = Peer{Device: access.Device{ID: "enr_tab", OwnerID: "usr_bidur"}, Key: key(1), OwnerName: "Bidur", DeviceName: "Tablet"}
	sams   = Peer{Device: access.Device{ID: "enr_sam", OwnerID: "usr_sam"}, Key: key(2), OwnerName: "Sam", DeviceName: "Sam's phone"}
	sams2  = Peer{Device: access.Device{ID: "enr_sam2", OwnerID: "usr_sam"}, Key: key(3), OwnerName: "Sam", DeviceName: "Sam's new phone"}
)

var both = []access.Grant{{Kind: "mine", Level: "control"}, {Kind: "person", ID: "usr_sam", Level: "control"}}

// rig is one device with a clock the test moves.
type rig struct {
	t    *testing.T
	s    *server
	dir  string
	wall time.Time
	run  time.Duration
	mu   sync.Mutex
	h    *Host
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, s: newServer(t), dir: filepath.Join(t.TempDir(), "state"), wall: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	alwaysTries = []time.Duration{0, 10 * time.Millisecond, 10 * time.Millisecond}
	r.start()
	t.Cleanup(func() { r.h.Close() })
	r.word(1, both, true, 0)
	return r
}

// start is a new process on the same files.
func (r *rig) start() {
	if r.h != nil {
		r.h.Close()
	}
	r.h = newHost(r.dir, func() (Credential, bool) { return Credential{r.s.URL, "node-1", "token-1"}, true },
		func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.wall },
		func() time.Duration { r.mu.Lock(); defer r.mu.Unlock(); return r.run })
	r.h.reports.delays = []time.Duration{5 * time.Millisecond}
}

// pass lets time go by; set moves only the clock on the wall.
func (r *rig) pass(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wall, r.run = r.wall.Add(d), r.run+d
}
func (r *rig) set(d time.Duration) { r.mu.Lock(); defer r.mu.Unlock(); r.wall = r.wall.Add(d) }
func (r *rig) now() int64          { r.mu.Lock(); defer r.mu.Unlock(); return r.wall.UnixMilli() }

func observation(url string, rev int64, grants []access.Grant, allowed bool, stop int64, peers ...Peer) Observation {
	if peers == nil {
		peers = []Peer{tablet, sams}
	}
	return Observation{Server: url, NodeID: "node-1", Self: me, Marked: true, Sharing: &netmap.Sharing{Rev: rev, Grants: grants, AlwaysAllowed: allowed, AlwaysStop: stop}, Peers: peers}
}

// word is Multies' latest word: the server serves it and the engine sees it.
func (r *rig) word(rev int64, grants []access.Grant, allowed bool, stop int64, peers ...Peer) {
	o := observation(r.s.URL, rev, grants, allowed, stop, peers...)
	r.serve(o)
	r.h.Observe(o)
}
func (r *rig) serve(o Observation) {
	m := netmap.Map{Access: 1, Self: netmap.Node{DeviceID: me.ID, OwnerID: me.OwnerID, Platform: me.Platform, Sharing: o.Sharing}}
	for _, p := range o.Peers {
		m.Peers = append(m.Peers, netmap.Node{DeviceID: p.ID, OwnerID: p.OwnerID, OwnerName: p.OwnerName, DeviceName: p.DeviceName, PubKey: p.Key, TheirAccess: access.Of(p.Device, me, o.Sharing.Grants).String()})
	}
	r.s.set(func() { r.s.m = m })
}

func (r *rig) admits(p Peer) string {
	if a, ok := r.h.Admit(p); ok {
		return a.Level.String()
	}
	return "none"
}

func (r *rig) want(step string, p Peer, level string) {
	r.t.Helper()
	if got := r.admits(p); got != level {
		r.t.Fatalf("%s: %s is let in at %s, want %s", step, p.DeviceName, got, level)
	}
}

func (r *rig) always(kind, id, level string, until int64) {
	r.t.Helper()
	if err := r.h.SetAlways(context.Background(), kind, id, level, until); err != nil {
		r.t.Fatalf("SetAlways %s %s: %v", kind, id, err)
	}
}

func (r *rig) both() {
	r.t.Helper()
	r.always("device", "enr_tab", "control", 0)
	r.always("person", "usr_sam", "view", r.now()+int64(48*time.Hour/time.Millisecond))
	r.want("fixture", tablet, "control")
	r.want("fixture", sams, "view")
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestEntryCoversTheDevicesOfThatMoment(t *testing.T) {
	r := newRig(t)
	r.want("before", tablet, "none")
	r.both()
	r.word(2, both, true, 0, tablet, sams, sams2)
	r.want("another device of Sam", sams2, "none")
	r.want("the one that was there", sams, "view")
	if !strings.Contains(r.h.View(), `"new_device":true`) {
		t.Fatalf("the app is not told about Sam's new device: %s", r.h.View())
	}
	// Turning it on again covers both.
	r.always("person", "usr_sam", "view", r.now()+3600_000)
	r.want("turned on again", sams2, "view")

	// The key decides, and whose it is has to match too.
	impostor := sams
	impostor.OwnerID = "usr_maya"
	r.want("Sam's key under another person", impostor, "none")
	stranger := tablet
	stranger.Key = key(9)
	r.want("the tablet's name with another key", stranger, "none")
	taken := tablet
	taken.OwnerID = "usr_sam"
	r.want("the tablet, now someone else's", taken, "none")
}

func TestOwnersLimits(t *testing.T) {
	r := newRig(t)
	day := int64(24 * time.Hour / time.Millisecond)
	for _, c := range []struct {
		name, kind, id, level string
		until                 int64
		want                  error
	}{
		{"all my devices", "mine", "", "view", 0, errAlwaysWho},
		{"everyone", "everyone", "", "view", r.now() + day, errAlwaysWho},
		{"only to see", "device", "enr_tab", "see", 0, errBadRequest},
		{"nonsense", "device", "enr_tab", "admin", 0, errBadRequest},
		{"a person for ever", "person", "usr_sam", "view", 0, errAlwaysEnd},
		{"a person past 90 days", "person", "usr_sam", "view", r.now() + 90*day + 1, errAlwaysEnd},
		{"already over", "person", "usr_sam", "view", r.now(), errAlwaysPast},
		{"before 1970", "device", "enr_tab", "view", -5, errAlwaysPast},
		{"someone with nothing", "person", "usr_maya", "view", r.now() + day, errAlwaysLevel},
		{"oneself as a person", "person", "usr_bidur", "view", r.now() + day, errAlwaysLevel},
		{"a device that is not there", "device", "enr_gone", "view", 0, errAlwaysDevice},
	} {
		if err := r.h.SetAlways(context.Background(), c.kind, c.id, c.level, c.until); err != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// A person who may view, with no device here yet.
	r.word(1, both, true, 0, tablet)
	if err := r.h.SetAlways(context.Background(), "person", "usr_sam", "view", r.now()+day); err != errAlwaysNobody {
		t.Errorf("someone without a device: %v", err)
	}
	r.word(1, both, true, 0)
	r.always("person", "usr_sam", "view", r.now()+90*day)
	r.always("device", "enr_tab", "view", r.now()+200*day)

	// Never above the grant, and not where the workspace forbids it.
	r.word(2, []access.Grant{{Kind: "mine", Level: "view"}}, true, 0)
	if err := r.h.SetAlways(context.Background(), "device", "enr_tab", "control", 0); err != errAlwaysLevel {
		t.Errorf("above the grant: %v", err)
	}
	r.word(3, both, false, 0)
	if err := r.h.SetAlways(context.Background(), "device", "enr_tab", "view", 0); err != errAlwaysOff {
		t.Errorf("forbidden by the workspace: %v", err)
	}
	// An iPhone shares no screen this way.
	iphone := me
	iphone.Platform = "ios"
	o := observation(r.s.URL, 4, both, true, 0)
	o.Self = iphone
	r.serve(o)
	r.s.set(func() { r.s.m.Self.Platform = "ios" })
	if err := r.h.SetAlways(context.Background(), "device", "enr_tab", "view", 0); err != errAlwaysLevel {
		t.Errorf("on an iPhone: %v", err)
	}
}

// While anything is missing or unclear an entry lets nobody in, is not
// deleted, and counts again with the next clear word.
func TestUnclearSuspendsAndDeletesNothing(t *testing.T) {
	malformed := &netmap.Sharing{Malformed: true}
	for name, unclear := range map[string]func(r *rig){
		"no sharing in the map": func(r *rig) { o := observation(r.s.URL, 2, both, true, 0); o.Sharing = nil; r.h.Observe(o) },
		"malformed":             func(r *rig) { o := observation(r.s.URL, 2, both, true, 0); o.Sharing = malformed; r.h.Observe(o) },
		"a lower revision, with nothing in it": func(r *rig) {
			r.word(5, both, true, 0)
			r.h.Observe(observation(r.s.URL, 4, nil, false, 9))
		},
		"a server from before permissions": func(r *rig) { o := observation(r.s.URL, 2, nil, false, 0); o.Marked = false; r.h.Observe(o) },
		"another enrollment, unclear": func(r *rig) {
			o := observation(r.s.URL, 2, nil, false, 0)
			o.Self.ID, o.Sharing = "enr_other", malformed
			r.h.Observe(o)
		},
		"no owner in the map": func(r *rig) { o := observation(r.s.URL, 2, nil, false, 0); o.Self.OwnerID = ""; r.h.Observe(o) },
		"no map":              func(r *rig) { r.h.Suspend() },
		"a restart":           func(r *rig) { r.start() },
		"a restart into no sharing": func(r *rig) {
			r.start()
			o := observation(r.s.URL, 2, both, true, 0)
			o.Sharing = nil
			r.h.Observe(o)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.both()
			unclear(r)
			r.want("while unclear", tablet, "none")
			r.want("while unclear", sams, "none")
			r.word(6, both, true, 0)
			r.want("clear again", tablet, "control")
			r.want("clear again", sams, "view")
		})
	}
}

func TestAnExplicitWordDeletesOrLowers(t *testing.T) {
	mine := both[:1]
	for name, c := range map[string]struct {
		word         func(r *rig)
		tablet, sams string
	}{
		"Sam's grant is gone":    {func(r *rig) { r.word(2, mine, true, 0) }, "control", "none"},
		"only to be seen":        {func(r *rig) { r.word(2, []access.Grant{{Kind: "mine", Level: "see"}, both[1]}, true, 0) }, "none", "view"},
		"lowered to view":        {func(r *rig) { r.word(2, []access.Grant{{Kind: "mine", Level: "view"}, both[1]}, true, 0) }, "view", "view"},
		"forbidden by workspace": {func(r *rig) { r.word(2, both, false, 0) }, "none", "none"},
		"the same revision too":  {func(r *rig) { r.word(1, both, false, 0) }, "none", "none"},
		"stopped from Multies":   {func(r *rig) { r.word(2, both, true, 1) }, "none", "none"},
		"signed out":             {func(r *rig) { r.h.Reset() }, "none", "none"},
		"another network":        {func(r *rig) { o := observation(r.s.URL, 1, both, true, 0); o.NodeID = "node-2"; r.h.Observe(o) }, "none", "none"},
		"covered by everyone":    {func(r *rig) { r.word(2, []access.Grant{both[0], {Kind: "everyone", Level: "view"}}, true, 0) }, "control", "view"},
		"same device, new record": {func(r *rig) {
			moved := tablet
			moved.ID = "enr_tab2"
			r.word(2, []access.Grant{{Kind: "device", ID: "enr_tab2", Level: "control"}, both[1]}, true, 0, moved, sams)
		}, "control", "view"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.both()
			c.word(r)
			pad := tablet
			if name == "same device, new record" {
				pad.ID = "enr_tab2"
			}
			r.want(name, pad, c.tablet)
			r.want(name, sams, c.sams)
			// It stays so after a restart and a generous word. A level that
			// was lowered does not rise by itself either.
			r.start()
			if name == "another network" || name == "signed out" {
				r.word(9, both, true, 1)
				r.want("later", tablet, "none")
				return
			}
			stop := int64(0)
			if name == "stopped from Multies" {
				stop = 1
			}
			r.word(9, append([]access.Grant{{Kind: "device", ID: "enr_tab2", Level: "control"}}, both...), true, stop, pad, sams)
			r.want("later", sams, c.sams)
			r.want("later", pad, c.tablet)
		})
	}
}

func TestTimeOnlyMovesForward(t *testing.T) {
	hour := int64(time.Hour / time.Millisecond)
	r := newRig(t)
	r.always("person", "usr_sam", "view", r.now()+hour)
	r.set(-48 * time.Hour)
	r.want("clock set back", sams, "view")
	r.pass(59 * time.Minute)
	r.want("just before the end", sams, "view")
	r.pass(2 * time.Minute)
	r.want("over, whatever the clock says", sams, "none")
	if _, ok := r.h.Holds(sams); ok {
		t.Fatal("a running session goes on past the end")
	}

	// Set forward it only ends sooner.
	r = newRig(t)
	r.always("person", "usr_sam", "view", r.now()+hour)
	r.set(2 * time.Hour)
	r.want("clock set forward", sams, "none")

	// Off for a while with the clock set back meanwhile: how long it was off
	// is not known, so the entry waits until the clock is right again.
	r = newRig(t)
	r.always("person", "usr_sam", "view", r.now()+3*hour)
	r.always("device", "enr_tab", "view", 0)
	r.pass(time.Hour)
	r.h.Tick()            // one hour used
	r.set(-2 * time.Hour) // the clock says an hour before it began
	r.start()
	r.word(3, both, true, 0)
	r.want("after a restart with the clock back", sams, "none")
	r.want("no end, so no clock", tablet, "view")
	r.set(3 * time.Hour) // right again, and an hour was spent off: two used
	r.want("the clock is right", sams, "view")
	r.pass(59 * time.Minute)
	r.want("just before the end", sams, "view")
	r.pass(2 * time.Minute)
	r.want("and it still ends on time", sams, "none")
}

// The time is written down without any map, and an entry that has ended is
// gone from the disk as soon as that is noticed. (Security review, December
// 2026.)
func TestTimeIsKeptWithoutMaps(t *testing.T) {
	hour := int64(time.Hour / time.Millisecond)
	for name, look := range map[string]func(r *rig){
		"by the minute": func(r *rig) { r.h.Tick() },
		"when asked":    func(r *rig) { r.want("over while running", sams, "none") },
	} {
		r := newRig(t)
		r.always("person", "usr_sam", "view", r.now()+hour)
		r.pass(2 * time.Hour)
		look(r)
		eventually(t, name+": still on disk", func() bool {
			time.Sleep(50 * time.Millisecond) // an open file cannot be replaced on Windows
			b, err := os.ReadFile(filepath.Join(r.dir, alwaysFile))
			var s savedState
			return err == nil && json.Unmarshal(b, &s) == nil && len(s.Entries) == 0
		})
		r.set(-2 * time.Hour)
		r.start()
		r.word(2, both[:1], true, 0)
		r.word(3, both, true, 0)
		r.want(name+", after a restart with the clock back", sams, "none")
	}
	// Not over yet: what was used counts after the restart.
	r := newRig(t)
	r.always("person", "usr_sam", "view", r.now()+hour)
	r.pass(50 * time.Minute)
	r.h.Tick()
	r.start()
	r.word(2, both, true, 0)
	r.want("ten minutes left", sams, "view")
	r.set(-50 * time.Minute)
	r.pass(11 * time.Minute)
	r.want("and no more", sams, "none")
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	if len(r.h.state.Entries) > 0 && r.h.timer == nil {
		t.Fatal("nobody writes the time down")
	}
}

// A map with an older sharing never gives more than the newest one did, also
// after a restart.
func TestAnOlderSharingGivesNoMore(t *testing.T) {
	r := newRig(t)
	r.word(5, []access.Grant{{Kind: "mine", Level: "view"}}, true, 0)
	older := &netmap.Sharing{Rev: 4, Grants: both, AlwaysAllowed: true}
	for _, step := range []string{"running", "restarted"} {
		if got := r.h.Level(sams.Device, me, older); got != access.None {
			t.Errorf("%s: Sam has %v", step, got)
		}
		if got := r.h.Level(tablet.Device, me, older); got != access.View {
			t.Errorf("%s: the tablet has %v", step, got)
		}
		r.start()
	}
	if got := r.h.Level(sams.Device, me, &netmap.Sharing{Rev: 6, Grants: both}); got != access.Control {
		t.Errorf("a newer one gives %v", got)
	}
	if got := r.h.Level(sams.Device, me, nil); got != access.None {
		t.Errorf("none gives %v", got)
	}
}

func TestPauseAndResume(t *testing.T) {
	r := newRig(t)
	if err := r.h.Pause(); err != nil || strings.Contains(r.h.View(), `"paused":true`) {
		t.Fatalf("nothing to pause: %v", err)
	}
	r.both()
	if err := r.h.Pause(); err != nil {
		t.Fatal(err)
	}
	r.want("paused", tablet, "none")
	if _, ok := r.h.Holds(tablet); ok {
		t.Fatal("a session goes on through the pause")
	}
	r.start()
	r.word(2, both, true, 0)
	r.want("paused after a restart", tablet, "none")
	eventually(t, "Multies is not told of the pause", func() bool {
		a := r.s.sent("always")
		return len(a) > 0 && *a[len(a)-1].Paused && len(*a[len(a)-1].Always) == 2
	})
	// Turning it back on needs an answer first.
	r.s.set(func() { r.s.status = 503 })
	if err := r.h.ResumeAlways(context.Background()); err != errUnreachable {
		t.Fatalf("resumed without an answer: %v", err)
	}
	r.want("still paused", tablet, "none")
	r.s.set(func() { r.s.status = 0 })
	if err := r.h.ResumeAlways(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.want("resumed", tablet, "control")
	// With the last entry the pause goes too.
	r.h.Pause()
	r.h.ClearAlways("device", "enr_tab")
	r.h.ClearAlways("person", "usr_sam")
	r.always("device", "enr_tab", "view", 0)
	r.want("a new entry after the pause", tablet, "view")
}

// Less access counts here before anyone has heard of it, across a restart and
// against an older word, and then follows Multies again.
func TestLoweringCountsAtOnceAndOffline(t *testing.T) {
	r := newRig(t)
	r.both()
	r.s.set(func() { r.s.status = 503 })
	calls := 0
	r.h.OnChange(func() { calls++ })
	if err := r.h.SetGrant(context.Background(), "mine", "", "view"); err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("the engine was not told before SetGrant returned")
	}
	level := func() string { return access.Of(tablet.Device, me, r.h.Limit(both)).String() }
	if level() != "view" {
		t.Fatalf("level %s", level())
	}
	r.want("the entry is lowered with it", tablet, "view")
	r.word(1, both, true, 0)
	if level() != "view" {
		t.Fatal("a map from before brought it back")
	}
	r.start()
	r.word(1, both, true, 0)
	if level() != "view" {
		t.Fatal("a restart brought it back")
	}
	if !strings.Contains(r.h.View(), `{"kind":"mine","id":"","name":"","level":"view"}`) {
		t.Fatalf("the app shows %s", r.h.View())
	}
	if err := r.h.SetGrant(context.Background(), "person", "usr_sam", "none"); err != nil {
		t.Fatal(err)
	}
	r.want("taken away", sams, "none")

	// Multies answers again: it gets both, in order, and once the map agrees
	// nothing is held back any more.
	r.s.set(func() { r.s.status = 0 })
	eventually(t, "the changes do not reach Multies", func() bool { return len(r.s.sent("grant")) == 2 })
	if g := r.s.sent("grant"); g[0].Kind != "mine" || g[0].Level != "view" || g[1].TargetID != "usr_sam" || g[1].Level != "none" {
		t.Fatalf("sent %+v", g)
	}
	r.word(3, []access.Grant{{Kind: "mine", Level: "view"}}, true, 0)
	r.word(4, both, true, 0)
	if level() != "control" {
		t.Fatal("raised again in Multies, but still held back here")
	}
}

func TestRaisingNeedsAnAnswer(t *testing.T) {
	r := newRig(t)
	r.word(2, both[:1], true, 0)
	for status, want := range map[int]error{503: errUnreachable, 500: errUnreachable, 429: errBusy, 403: errNotAllowed, 400: errRefused, 404: errNotAvailable, 401: errRemoved} {
		r.s.set(func() { r.s.status = status })
		if err := r.h.SetGrant(context.Background(), "person", "usr_sam", "view"); err != want {
			t.Errorf("%d: %v, want %v", status, err, want)
		}
		if err := r.h.SetAlways(context.Background(), "device", "enr_tab", "view", 0); err != want {
			t.Errorf("%d: always: %v, want %v", status, err, want)
		}
		r.want("nothing was turned on", tablet, "none")
	}
	if got := access.Of(sams.Device, me, r.h.Limit(both[:1])); got != access.None {
		t.Fatal("given without an answer")
	}
	for _, bad := range [][3]string{{"person", "", "view"}, {"mine", "x", "view"}, {"mine", "", "admin"}, {"mine", "", ""}, {"team", "", "view"}} {
		if err := r.h.SetGrant(context.Background(), bad[0], bad[1], bad[2]); err != errBadRequest {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

// A list that allows less and cannot be written is tried until it is.
func TestALesserListIsSavedInTheEnd(t *testing.T) {
	r := newRig(t)
	r.both()
	path := filepath.Join(r.dir, alwaysFile)
	// A directory that is not empty can be neither replaced nor removed.
	keep := filepath.Join(path, "x")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keep, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.h.ClearAlways("person", "usr_sam"); err == nil {
		t.Fatal("said to be saved")
	}
	r.want("cleared all the same", sams, "none")
	eventually(t, "fixture stays", func() bool { return os.RemoveAll(path) == nil })
	eventually(t, "never saved", func() bool { time.Sleep(50 * time.Millisecond); _, err := os.ReadFile(path); return err == nil })
}

// A slow disk does not hold up the engine, and the latest state is what ends
// up on it.
func TestASlowDiskHoldsNothingUp(t *testing.T) {
	r := newRig(t)
	r.both()
	r.h.filesMu.Lock() // a write that does not end
	done := make(chan error, 2)
	go func() { done <- r.h.SetGrant(context.Background(), "person", "usr_sam", "none") }()
	eventually(t, "taking access away waits for the disk", func() bool { _, ok := r.h.Admit(sams); return !ok })
	go func() { done <- r.h.Pause() }()
	eventually(t, "the pause waits for the disk", func() bool { _, ok := r.h.Holds(tablet); return !ok })
	r.h.filesMu.Unlock()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	r.start()
	r.word(2, both, true, 0)
	r.want("after a restart", tablet, "none")
	if strings.Contains(r.h.View(), "Sam's") || r.admits(sams) != "none" {
		t.Fatal("an older state was written last")
	}
}

// Taken away in Multies while the owner is turning it on here: taken away wins.
func TestStopWhileTurningOn(t *testing.T) {
	r := newRig(t)
	r.s.set(func() {
		r.s.onOp = func(op netmap.SharingOp) {
			if op.Op == "always" {
				r.h.Observe(observation(r.s.URL, 2, both, true, 1))
			}
		}
	})
	if err := r.h.SetAlways(context.Background(), "device", "enr_tab", "view", 0); err == nil {
		t.Fatal("turned on over a stop")
	}
	r.want("after the stop", tablet, "none")
}

// Reports go out in order and survive a restart; one that is refused does not
// hold up the rest, and a server without the route keeps them.
func TestReportsInOrderAcrossRestartAndRefusal(t *testing.T) {
	r := newRig(t)
	r.s.set(func() { r.s.status = 503 })
	r.h.SessionStarted("ses_1", sams.Key, access.View, true)
	r.h.SessionLevel("ses_1", access.Control)
	r.h.SessionEnded("ses_1", "viewer")
	eventually(t, "the queue is not on disk", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.dir, reportsFile))
		return strings.Count(string(b), "ses_1") == 3
	})
	r.start()
	r.s.set(func() { r.s.status = 404 })
	r.word(1, both, true, 0)
	time.Sleep(50 * time.Millisecond)
	r.s.set(func() { r.s.status = 0 })
	r.word(2, both, true, 0)
	eventually(t, "the reports do not arrive", func() bool { return len(r.s.sent("session_end")) == 1 })
	r.s.mu.Lock()
	var order []string
	for _, raw := range r.s.raw {
		if strings.Contains(raw, "ses_1") {
			order = append(order, raw)
		}
	}
	r.s.mu.Unlock()
	want := []string{
		`{"op":"session_start","level":"view","session_id":"ses_1","viewer_pubkey":"` + sams.Key + `","unattended":true}`,
		`{"op":"session_level","level":"control","session_id":"ses_1"}`,
		`{"op":"session_end","session_id":"ses_1","ended_by":"viewer"}`,
	}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Fatalf("sent\n%s\nwant\n%s", strings.Join(order, "\n"), strings.Join(want, "\n"))
	}
	// A refusal may be for a moment only: it is tried again, in order, and
	// does not hold up another session's. One that stays refused is dropped.
	r.s.set(func() {
		r.s.refuse = func(op netmap.SharingOp) bool { return op.SessionID == "ses_2" && op.Op == "session_start" }
	})
	r.h.reports.delays = []time.Duration{5 * time.Millisecond, 300 * time.Millisecond}
	r.h.SessionStarted("ses_2", sams.Key, access.View, true)
	r.h.SessionEnded("ses_2", "permission")
	r.h.SessionEnded("ses_3", "viewer")
	eventually(t, "a refused report holds up another session", func() bool { return len(r.s.sent("session_end")) == 2 })
	if ends := r.s.sent("session_end"); ends[1].SessionID != "ses_3" {
		t.Fatalf("out of order: %+v", ends)
	}
	r.s.set(func() { r.s.refuse = nil })
	eventually(t, "the refused report is lost", func() bool { return len(r.s.sent("session_end")) == 3 })
	if starts := r.s.sent("session_start"); starts[len(starts)-1].SessionID != "ses_2" {
		t.Fatalf("started %+v", starts)
	}
	r.h.reports.delays = []time.Duration{5 * time.Millisecond}
	r.s.set(func() { r.s.status, r.s.tries = 400, 0 })
	r.h.SessionStarted("ses_4", sams.Key, access.View, true)
	eventually(t, "a refused report stays", func() bool { r.h.reports.mu.Lock(); defer r.h.reports.mu.Unlock(); return len(r.h.reports.queue) == 0 })

	r.s.set(func() {
		if r.s.tries != 5 {
			t.Errorf("tried %d times, want %d", r.s.tries, 5)
		}
	})

	// At most 100, the oldest sessions go first, and what was taken away here
	// is never among them.
	r.s.set(func() { r.s.status = 503 })
	if err := r.h.SetGrant(context.Background(), "mine", "", "none"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 150; i++ {
		r.h.SessionEnded(fmt.Sprintf("ses_%d", i), "lost")
	}
	r.h.reports.mu.Lock()
	defer r.h.reports.mu.Unlock()
	if q := r.h.reports.queue; len(q) != maxReports || q[0].Op != "grant" || q[len(q)-1].Body.SessionID != "ses_149" {
		t.Fatalf("%d queued, first %+v", len(q), q[0])
	}
}

func TestDamagedFilesAllowNobody(t *testing.T) {
	r := newRig(t)
	r.both()
	path := filepath.Join(r.dir, alwaysFile)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(string) string{
		"cut off":              func(s string) string { return s[:len(s)/2] },
		"another form":         func(s string) string { return strings.Replace(s, `"v": 1`, `"v": 2`, 1) },
		"for everyone":         func(s string) string { return strings.ReplaceAll(s, `"device"`, `"everyone"`) },
		"a person with no end": func(s string) string { return strings.Replace(s, `"kind": "device"`, `"kind": "person"`, 1) },
		"no keys":              func(s string) string { return strings.ReplaceAll(s, key(1), "") },
	} {
		r.h.Close()
		if err := os.WriteFile(path, []byte(change(string(good))), 0o600); err != nil {
			t.Fatal(err)
		}
		r.start()
		r.word(2, both, true, 0)
		r.want(name, tablet, "none")
	}
}

// Beside a Node in one process the app's Sharing is the same one.
func TestOneHostPerDirectory(t *testing.T) {
	dir := t.TempDir()
	none := func() (Credential, bool) { return Credential{}, false }
	a, b := Open(dir, none), Open(dir+string(filepath.Separator)+".", none)
	defer a.Close()
	if a != b {
		t.Fatal("two lists for one device")
	}
	if err := a.Refresh(context.Background()); err != errNotJoined {
		t.Fatal(err)
	}
	if err := a.SetGrant(context.Background(), "mine", "", "none"); err != errNotJoined {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a device without a workspace got files: %v", entries)
	}
	var v map[string]any
	if json.Unmarshal([]byte(a.View()), &v) != nil || v["stale"] != true || v["paused"] != false {
		t.Fatalf("view %s", a.View())
	}
	for _, k := range []string{"grants", "people", "devices", "always"} {
		if _, ok := v[k].([]any); !ok {
			t.Errorf("%s is not a list: %s", k, a.View())
		}
	}
}

// The owner gives Sam access and turns Always allow on at once. The engine
// still holds the map from before, and may even get it again: the new entry
// waits for the next map and is not taken for one whose grant is gone.
func TestTurningOnRightAfterGiving(t *testing.T) {
	r := newRig(t)
	r.word(4, both[:1], true, 0)
	r.serve(observation(r.s.URL, 5, both, true, 0))
	r.always("person", "usr_sam", "view", r.now()+3600_000)
	r.h.Observe(observation(r.s.URL, 4, both[:1], true, 0))
	r.want("the older map again", sams, "none")
	r.word(5, both, true, 0)
	r.want("the newer map", sams, "view")
}

// The credential cannot be read for a moment, as while the file is replaced:
// reports wait for the next try, not for the next map.
func TestReportsSurviveAnUnreadableCredential(t *testing.T) {
	r := newRig(t)
	var failing atomic.Int32
	failing.Store(3)
	good := r.h.credentials
	r.h.credentials = func() (Credential, bool) {
		if failing.Add(-1) >= 0 {
			return Credential{}, false
		}
		return good()
	}
	r.h.SessionStarted("ses_1", sams.Key, access.View, false)
	r.h.SessionEnded("ses_1", "viewer")
	eventually(t, "the reports wait for the next map", func() bool { return len(r.s.sent("session_end")) == 1 })
}

// The iPhone app has no engine, so no map ever settles what its owner lowered.
// Once Multies has it, a later answer says what is shared now.
func TestWithoutAnEngineALaterAnswerShowsASharingGivenAgain(t *testing.T) {
	r := newRig(t)
	r.start() // a process that never sees a map
	ctx := context.Background()
	const shown = `"id":"usr_sam","name":"from server","level":"control"`
	sam := func() bool { return strings.Contains(r.h.View(), shown) }
	refresh := func() {
		t.Helper()
		if err := r.h.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	if !sam() {
		t.Fatalf("fixture: %s", r.h.View())
	}
	// Not sent yet: no answer that still has Sam brings him back.
	block := make(chan struct{})
	r.s.set(func() {
		r.s.onOp = func(op netmap.SharingOp) {
			if op.Op == "grant" {
				<-block
			}
		}
	})
	if err := r.h.SetGrant(ctx, "person", "usr_sam", "none"); err != nil {
		t.Fatal(err)
	}
	late := make(chan error, 1)
	go func() { late <- r.h.Refresh(ctx) }() // asked before Multies confirmed
	time.Sleep(50 * time.Millisecond)
	if sam() {
		t.Fatal("shown before Multies has it")
	}
	close(block)
	if err := <-late; err != nil {
		t.Fatal(err)
	}
	eventually(t, "not marked as sent", func() bool {
		r.h.mu.Lock()
		defer r.h.mu.Unlock()
		return len(r.h.state.Lowered) == 1 && r.h.state.Lowered[0].Sent
	})
	if sam() {
		t.Fatal("an answer asked for before the confirmation brought Sam back")
	}
	// The server still says control: given again in Multies.
	refresh()
	if !sam() {
		t.Fatalf("still hidden: %s", r.h.View())
	}
	// Shown is not enforced: an engine that starts now with an older map stays
	// at what was lowered until the map has caught up.
	r.word(1, both, true, 0)
	if got := access.Of(sams.Device, me, r.h.Limit(both)); got != access.None {
		t.Fatalf("an older map counts as %v", got)
	}
	// Lowered once more: hidden again at once.
	if err := r.h.SetGrant(ctx, "person", "usr_sam", "none"); err != nil {
		t.Fatal(err)
	}
	if sam() {
		t.Fatal("shown after it was lowered again")
	}
}

// Of two answers the one asked for later stays, whichever arrives last.
func TestALateAnswerDoesNotReplaceANewerView(t *testing.T) {
	r := newRig(t)
	r.start()
	r.h.mu.Lock()
	r.h.requests = 5
	r.h.mu.Unlock()
	newer := &netmap.DeviceView{Device: netmap.ViewDevice{ID: "enr_me", Name: "newer"}}
	older := &netmap.DeviceView{Device: netmap.ViewDevice{ID: "enr_me", Name: "older"}}
	r.h.mu.Lock()
	r.h.takeViewLocked(newer, 5)
	r.h.takeViewLocked(older, 4)
	r.h.mu.Unlock()
	if !strings.Contains(r.h.View(), `"name":"newer"`) {
		t.Fatal(r.h.View())
	}
}

// Told to wait, the sender waits that long and no longer, however many more
// reports come in meanwhile.
func TestReportsWaitAsLongAsTheServerSays(t *testing.T) {
	r := newRig(t)
	r.h.reports.delays = []time.Duration{50 * time.Millisecond, time.Hour}
	r.s.set(func() { r.s.status = 429 })
	for i := 0; i < 5; i++ {
		r.h.SessionStarted(fmt.Sprintf("ses_%d", i), sams.Key, access.View, false)
		time.Sleep(20 * time.Millisecond)
	}
	r.s.set(func() { r.s.status = 0 })
	eventually(t, "the sender waits far longer", func() bool { return len(r.s.sent("session_start")) == 5 })
}

// While nothing can be saved there is one timer, which waits longer each time,
// and afterwards the pace is the usual one. (Security review, December 2026.)
func TestFailedSavesDoNotMultiply(t *testing.T) {
	r := newRig(t)
	r.always("person", "usr_sam", "view", r.now()+int64(time.Hour/time.Millisecond))
	path := filepath.Join(r.dir, alwaysFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	asked := func() uint64 { r.h.mu.Lock(); defer r.h.mu.Unlock(); return r.h.asked }
	if err := r.h.Pause(); err == nil {
		t.Fatal("said to be saved")
	}
	for i := 0; i < 5; i++ { // what happens meanwhile plans nothing more
		r.h.Tick()
	}
	before := asked()
	time.Sleep(11 * time.Second)
	if n := asked() - before; n < 1 || n > 4 {
		t.Fatalf("%d saves tried in 11 s", n)
	}
	eventually(t, "fixture stays", func() bool { return os.RemoveAll(path) == nil })
	r.h.Tick()
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	if r.h.unsaved || r.h.saveFails != 0 {
		t.Fatal("still counted as failing")
	}
}

// The same phone, with the same key and address, joins again under a new
// enrollment. Nothing of the old one counts, and the new one's sharing does.
func TestANewEnrollmentStartsClean(t *testing.T) {
	for _, restart := range []bool{false, true} {
		r := newRig(t)
		r.word(7, both, true, 0)
		r.both()
		r.s.set(func() { r.s.status = 503 })
		if err := r.h.SetGrant(context.Background(), "mine", "", "view"); err != nil {
			t.Fatal(err)
		}
		r.h.SessionStarted("ses_old", sams.Key, access.View, true)
		if restart {
			r.start()
		}
		again := me
		again.ID = "enr_again"
		word := func(rev int64) Observation {
			o := observation(r.s.URL, rev, both, true, 0)
			o.Self = again
			return o
		}
		r.h.Observe(word(1)) // its revisions start again
		r.want("carried over", tablet, "none")
		r.want("carried over", sams, "none")
		if got := r.h.Level(tablet.Device, again, word(1).Sharing); got != access.Control {
			t.Fatalf("the new sharing gives the tablet %v", got)
		}
		r.s.set(func() { r.s.status = 0 })
		r.serve(word(2))
		r.s.set(func() { r.s.m.Self.DeviceID = again.ID })
		r.h.Observe(word(2))
		r.always("device", "enr_tab", "view", 0)
		r.want("turned on for the new enrollment", tablet, "view")
		r.start()
		r.h.Observe(word(2))
		r.want("after a restart", tablet, "view")
		r.want("after a restart", sams, "none")
		if old := r.s.sent("session_start"); len(old) != 0 {
			t.Fatalf("a visit of the old enrollment is reported: %+v", old)
		}
		for _, g := range r.s.sent("grant") {
			t.Fatalf("a grant of the old enrollment is sent: %+v", g)
		}
	}
}

// older rewrites the list as a version from before control included typing
// and the phone's buttons wrote it: without what control included.
func (r *rig) older() {
	r.t.Helper()
	r.h.Close()
	path := filepath.Join(r.dir, alwaysFile)
	var saved map[string]any
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &saved) != nil {
		r.t.Fatalf("the list cannot be read: %v", err)
	}
	for _, e := range saved["entries"].([]any) {
		delete(e.(map[string]any), "includes")
	}
	if b, err = json.Marshal(saved); err == nil {
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) again() (out []string) {
	r.t.Helper()
	var v struct {
		Always []struct {
			ID    string `json:"id"`
			Level string `json:"level"`
			Again bool   `json:"control_again"`
		} `json:"always"`
	}
	if err := json.Unmarshal([]byte(r.h.View()), &v); err != nil {
		r.t.Fatal(err)
	}
	for _, a := range v.Always {
		if a.Again {
			out = append(out, a.ID+" "+a.Level)
		}
	}
	return out
}

func TestControlGivenBeforeItIncludedTypingIsAskedForAgain(t *testing.T) {
	r := newRig(t)
	r.both()
	r.older()
	r.start()
	// Nobody has to see anything first: it counts from the first map on.
	r.word(1, both, true, 0)
	r.want("after the update", tablet, "view")
	r.want("after the update", sams, "view")
	if got := strings.Join(r.again(), ","); got != "enr_tab view" {
		t.Fatalf("to be asked again: %q, want the tablet only", got)
	}
	eventually(t, "Multies was not told of the lower level", func() bool {
		for _, op := range r.s.sent("always") {
			for _, a := range *op.Always {
				if a.TargetID == "enr_tab" && a.Level == "view" {
					return true
				}
			}
		}
		return false
	})
	// It stays so, and is still said, after a save and another start.
	r.word(2, both, true, 0)
	r.start()
	r.word(2, both, true, 0)
	r.want("one start later", tablet, "view")
	if got := strings.Join(r.again(), ","); got != "enr_tab view" {
		t.Fatalf("one start later, to be asked again: %q", got)
	}
	// Given again by the owner it is control, and stays that.
	r.always("device", "enr_tab", "control", 0)
	r.start()
	r.word(2, both, true, 0)
	r.want("given again", tablet, "control")
	if got := r.again(); len(got) != 0 {
		t.Fatalf("given again, and still to be asked: %v", got)
	}
}

func TestControlThatIsNoLongerSharedIsNotAskedForAgain(t *testing.T) {
	r := newRig(t)
	r.both()
	r.older()
	r.start()
	r.word(2, []access.Grant{{Kind: "mine", Level: "view"}, both[1]}, true, 0)
	r.want("shared to view only", tablet, "view")
	if got := r.again(); len(got) != 0 {
		t.Fatalf("asked for control the owner does not share: %v", got)
	}
}
