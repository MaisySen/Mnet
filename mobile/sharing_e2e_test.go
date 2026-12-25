package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/cooldown"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/proofnet"
	"fintex.au/mnet/internal/relay"
	"fintex.au/mnet/internal/session"
	"fintex.au/mnet/internal/stun"
)

// A whole workspace in one process: a stand-in for Multies that follows the
// contract, the real control server, and two real engines whose sessions run
// through WireGuard over the relay.

const rigSecret = "fixture-service-secret-0123456789"

type rigDevice struct {
	ID, Owner, OwnerName, Name, Platform string
	Rev, Stop                            int64
	Grants                               []map[string]any
	Always                               []map[string]any
	Paused, Removed                      bool
}

type fakeMultiesWorkspace struct {
	t       *testing.T
	srv     *httptest.Server
	control string // where changes are told to

	mu      sync.Mutex
	devices map[string]*rigDevice
	ops     []map[string]any
	allowed bool // always allowed by the workspace
	down    bool
}

func newFakeMultiesWorkspace(t *testing.T) *fakeMultiesWorkspace {
	f := &fakeMultiesWorkspace{t: t, devices: map[string]*rigDevice{}, allowed: true}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMultiesWorkspace) sharing(d *rigDevice) map[string]any {
	list := func(l []map[string]any) []map[string]any { return append([]map[string]any{}, l...) }
	return map[string]any{"rev": d.Rev, "deviceName": d.Name, "grants": list(d.Grants), "alwaysAllowed": f.allowed, "alwaysStop": d.Stop, "always": list(d.Always), "paused": d.Paused}
}

func (f *fakeMultiesWorkspace) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	if f.down || r.Header.Get("Authorization") != "Bearer "+rigSecret {
		w.WriteHeader(503)
		return
	}
	switch r.URL.Path {
	case "/api/mnet/service/check":
		results := []map[string]any{}
		for _, id := range body["enrollmentIds"].([]any) {
			d := f.devices[id.(string)]
			if d == nil || d.Removed {
				results = append(results, map[string]any{"id": id, "allowed": false, "userId": nil, "userName": nil, "workspaceId": nil, "role": nil})
				continue
			}
			results = append(results, map[string]any{"id": id, "allowed": true, "userId": d.Owner, "userName": d.OwnerName, "workspaceId": "ws_1", "role": "member", "sharing": f.sharing(d)})
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	case "/api/mnet/service/device":
		f.ops = append(f.ops, body)
		d := f.devices[body["enrollmentId"].(string)]
		if d == nil || d.Removed {
			w.WriteHeader(403)
			return
		}
		switch body["op"] {
		case "grant":
			d.Grants = slices.DeleteFunc(d.Grants, func(g map[string]any) bool { return g["kind"] == body["kind"] && g["id"] == body["targetId"] })
			if body["level"] != "none" {
				d.Grants = append(d.Grants, map[string]any{"kind": body["kind"], "id": body["targetId"], "level": body["level"]})
			}
			d.Rev++
			go f.tell(d.ID, f.sharing(d))
		case "always":
			d.Always = nil
			for _, a := range body["always"].([]any) {
				e := a.(map[string]any)
				d.Always = append(d.Always, map[string]any{"kind": e["kind"], "id": e["targetId"], "level": e["level"], "until": e["until"]})
			}
			d.Paused = body["paused"].(bool)
			go f.tell(d.ID, f.sharing(d))
		}
		json.NewEncoder(w).Encode(f.view(d))
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeMultiesWorkspace) view(d *rigDevice) map[string]any {
	people, devices, grants := []map[string]any{}, []map[string]any{}, []map[string]any{}
	names := map[string]string{}
	for _, o := range f.devices {
		names[o.ID], names[o.Owner] = o.Name, o.OwnerName
		if o.ID != d.ID && o.Owner == d.Owner {
			devices = append(devices, map[string]any{"id": o.ID, "name": o.Name, "platform": o.Platform})
		} else if o.Owner != d.Owner {
			people = append(people, map[string]any{"id": o.Owner, "name": o.OwnerName})
		}
	}
	for _, g := range d.Grants {
		id, _ := g["id"].(string)
		grants = append(grants, map[string]any{"kind": g["kind"], "id": id, "name": names[id], "level": g["level"]})
	}
	return map[string]any{"device": map[string]any{"id": d.ID, "name": d.Name, "platform": d.Platform}, "grants": grants, "people": people, "devices": devices,
		"policy": map[string]any{"always_allowed": f.allowed}, "always_stop": d.Stop, "history": []any{}, "notices": []any{}}
}

// tell sends control what changed, as Multies does after every change.
func (f *fakeMultiesWorkspace) tell(id string, sharing map[string]any) {
	f.post("/api/multies/sharing", map[string]any{"enrollments": []any{map[string]any{"id": id, "sharing": sharing}}})
}

func (f *fakeMultiesWorkspace) post(path string, body any) {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, f.control+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+rigSecret)
	if res, err := http.DefaultClient.Do(req); err == nil {
		res.Body.Close()
	}
}

// change is something done in Multies itself.
func (f *fakeMultiesWorkspace) change(id string, do func(d *rigDevice)) {
	f.mu.Lock()
	d := f.devices[id]
	do(d)
	d.Rev++
	sharing := f.sharing(d)
	f.mu.Unlock()
	f.tell(id, sharing)
}

func (f *fakeMultiesWorkspace) reported(op string) (out []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.ops {
		if o["op"] == op {
			out = append(out, o)
		}
	}
	return out
}

// hostApp is the app on the shared device.
type hostApp struct {
	mu                        sync.Mutex
	asked, taps, ends, change int
	unattended                []string
	control                   []session.ControlStatus
	answer                    bool
	node                      *Node
	autoDecide                bool

	events []string // what it was told about the viewer and the end, in order
	inputs []string // what was injected
	still  []byte   // the screen: handed out once, as by a screen that does not change
	moving bool     // or every time
	served bool
	fails  bool          // the screen can no longer be captured
	hold   chan struct{} // a question waits for it

	video                   string // what StartVideo answers: "" for no encoder
	videoStarts, videoStops int
}

func (a *hostApp) with(f func()) { a.mu.Lock(); defer a.mu.Unlock(); f() }
func (a *hostApp) count(n *int) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return *n
}
func (a *hostApp) Capture() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fails {
		return nil, errors.New("no screen")
	}
	if a.still == nil || a.served && !a.moving {
		return nil, nil
	}
	a.served = true
	return a.still, nil
}
func (a *hostApp) ScreenWidth() int  { return 16 }
func (a *hostApp) ScreenHeight() int { return 16 }
func (a *hostApp) SetQuality(int)    {}
func (a *hostApp) StartVideo(string, int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.video != "" {
		a.videoStarts++
	}
	return a.video
}
func (a *hostApp) NextVideo(int) []byte { return nil } // an encoder that makes nothing
func (a *hostApp) SetVideoBitrate(int)  {}
func (a *hostApp) RequestKeyFrame()     {}
func (a *hostApp) StopVideo()           { a.with(func() { a.videoStops++ }) }
func (a *hostApp) Inject(event string) {
	a.with(func() { a.taps++; a.inputs = append(a.inputs, event) })
}
func (a *hostApp) AcceptSession(string) bool {
	a.mu.Lock()
	a.asked++
	hold := a.hold
	a.hold = nil
	a.mu.Unlock()
	if hold != nil {
		<-hold
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answer
}
func (a *hostApp) OnChat(string)         {}
func (a *hostApp) OnFile(string, int64)  {}
func (a *hostApp) OnSessionEnd()         { a.with(func() { a.ends++; a.events = append(a.events, "end") }) }
func (a *hostApp) ControlInputs() string { return "" }
func (a *hostApp) OnUnattended(json string) {
	a.with(func() { a.unattended = append(a.unattended, json) })
}
func (a *hostApp) OnViewerAway(json string) {
	a.with(func() { a.events = append(a.events, "away "+json) })
}
func (a *hostApp) OnViewerBack(json string) {
	a.with(func() { a.events = append(a.events, "back "+json) })
}
func (a *hostApp) OnViewerGone(json string) {
	a.with(func() { a.events = append(a.events, "gone "+json) })
}
func (a *hostApp) OnSharingChanged() { a.with(func() { a.change++ }) }
func (a *hostApp) OnControl(state string) {
	var st session.ControlStatus
	json.Unmarshal([]byte(state), &st)
	a.with(func() { a.control = append(a.control, st) })
	if a.autoDecide && st.State == "pending" {
		_ = a.node.DecideSessionControl(st.Session, st.Request, true)
	}
}

type viewerApp struct {
	mu     sync.Mutex
	frames int
	state  string
	codecs string // what it decodes, set before it dials
	closed chan struct{}
	once   sync.Once
}

func newViewerApp() *viewerApp            { return &viewerApp{closed: make(chan struct{})} }
func (v *viewerApp) pictures() int        { v.mu.Lock(); defer v.mu.Unlock(); return v.frames }
func (v *viewerApp) OnFrame([]byte)       { v.mu.Lock(); v.frames++; v.mu.Unlock() }
func (v *viewerApp) OnChat(string)        {}
func (v *viewerApp) VideoCodecs() string  { return v.codecs }
func (v *viewerApp) OnVideo([]byte, bool) {}
func (v *viewerApp) OnClosed()            { v.once.Do(func() { close(v.closed) }) }
func (v *viewerApp) OnControl(s string) {
	var st session.ControlStatus
	json.Unmarshal([]byte(s), &st)
	v.mu.Lock()
	v.state = st.State
	v.mu.Unlock()
}
func (v *viewerApp) control() string { v.mu.Lock(); defer v.mu.Unlock(); return v.state }

type rigNode struct {
	*Node
	dir string
	net *proofnet.Net
	ip  netip.Addr
}

type workspaceRig struct {
	t            *testing.T
	multies      *fakeMultiesWorkspace
	store        *control.Store
	host, viewer *rigNode
	app          *hostApp
	sharing      *Sharing
	arrivals     chan net.Conn
	direct       bool   // the devices may reach each other without the relay
	codecs       string // what the viewer's app decodes
}

const rigHost, rigViewer = "enr_host", "enr_viewer"

func newWorkspaceRig(t *testing.T) *workspaceRig { return newWorkspaceRigWith(t, false) }

func newWorkspaceRigWith(t *testing.T, direct bool) *workspaceRig {
	t.Helper()
	return newRig(t, direct, func(url string) string { return url })
}

// newRig makes a rig whose devices reach the server by the address through
// gives for it.
func newRig(t *testing.T, direct bool, through func(url string) string) *workspaceRig {
	t.Helper()
	servers := stun.DefaultServers
	stun.DefaultServers = nil
	t.Cleanup(func() { stun.DefaultServers = servers })
	r := &workspaceRig{t: t, direct: direct, arrivals: make(chan net.Conn), multies: newFakeMultiesWorkspace(t), app: &hostApp{answer: true}}
	var err error
	if r.store, err = control.Open(t.TempDir() + "/control.json"); err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServerWithOptions(r.store, relay.NewHub(), "http://fixture", "fixture", control.ServerOptions{MultiesURL: r.multies.srv.URL, MultiesSecret: rigSecret})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	r.multies.control = ts.URL
	mine := []map[string]any{{"kind": "mine", "id": "", "level": "control"}}
	r.multies.devices[rigHost] = &rigDevice{ID: rigHost, Owner: "usr_bidur", OwnerName: "Bidur", Name: "Bidur's Galaxy S23", Platform: "android", Rev: 1, Grants: slices.Clone(mine)}
	r.multies.devices[rigViewer] = &rigDevice{ID: rigViewer, Owner: "usr_sam", OwnerName: "Sam", Name: "Sam's phone", Platform: "android", Rev: 1, Grants: slices.Clone(mine)}
	device := through(ts.URL)
	r.host, r.viewer = r.join(device, rigHost), r.join(device, rigViewer)
	ctx, cancel := context.WithCancel(context.Background())
	rounds := make(chan struct{})
	go func() { defer close(rounds); server.RunMultiesRecheck(ctx, time.Hour) }()
	t.Cleanup(func() { cancel(); <-rounds })

	if r.sharing, err = NewSharing(r.host.dir); err != nil {
		t.Fatal(err)
	}
	r.app.node = r.host.Node
	port, err := r.host.net.ListenTCPAddrPort(netip.AddrPortFrom(r.host.ip, SessionPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { port.Close() })
	go func() {
		for {
			conn, err := port.Accept()
			if err != nil {
				return
			}
			select {
			case r.arrivals <- conn:
			case <-time.After(time.Second):
				conn.Close() // nobody shares
			}
		}
	}()
	ln := r.listen()
	if err := r.host.startSessionHostSharing(ln, r.host.d.Status().NodeName, r.app, helloWait, r.host.d.SessionPeers, r.app, r.app); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.host.StopSessionHost)
	return r
}

// listen is the session port for one run of a host. The port itself stays
// open: the userspace network keeps one taken for a minute after use.
func (r *workspaceRig) listen() net.Listener {
	return &sharedPort{arrivals: r.arrivals, addr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(r.host.ip, SessionPort)), closed: make(chan struct{})}
}

type sharedPort struct {
	arrivals chan net.Conn
	addr     net.Addr
	closed   chan struct{}
	once     sync.Once
}

func (p *sharedPort) Accept() (net.Conn, error) {
	select {
	case conn := <-p.arrivals:
		return conn, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}
func (p *sharedPort) Close() error   { p.once.Do(func() { close(p.closed) }); return nil }
func (p *sharedPort) Addr() net.Addr { return p.addr }

func (r *workspaceRig) join(url, enrollment string) *rigNode {
	r.t.Helper()
	dir := r.t.TempDir()
	st := &daemon.State{Server: url, NodeName: "phone"}
	if err := st.EnsureKey(dir); err != nil {
		r.t.Fatal(err)
	}
	dev := r.multies.devices[enrollment]
	done, err := r.store.EnrollMulties(control.MultiesEnrollment{WorkspaceID: "ws_1", WorkspaceName: "Fixture", EnrollmentID: dev.ID, OwnerID: dev.Owner, OwnerName: dev.OwnerName, DeviceName: dev.Name, Platform: dev.Platform, PubKey: st.PublicKey})
	if err != nil {
		r.t.Fatal(err)
	}
	st.Network, st.NodeID, st.NodeToken, st.Enrollment = done.Network.ID, done.Response.NodeID, done.Response.NodeToken, daemon.EnrollmentMulties
	if err := st.Save(dir); err != nil {
		r.t.Fatal(err)
	}
	ip := netip.MustParseAddr(done.Node.IPv4)
	tun, stack, err := proofnet.CreateNetTUN([]netip.Addr{ip}, nil, 1280)
	if err != nil {
		r.t.Fatal(err)
	}
	d, err := daemon.New(daemon.Config{StateDir: dir, TUN: tun, LocalDNS: true})
	if err != nil {
		r.t.Fatal(err)
	}
	n := &rigNode{Node: &Node{d: d}, dir: dir, net: stack, ip: ip}
	r.t.Cleanup(func() { n.Close(); d.Sharing().Close() })
	if !r.direct {
		d.SetLocalAddresses(nil) // the relay is the only way
	}
	if err := d.Up("", "", "", ""); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *workspaceRig) eventually(what string, limit time.Duration, ok func() bool) time.Duration {
	r.t.Helper()
	began := time.Now()
	for !ok() {
		if time.Since(began) > limit {
			r.t.Fatalf("after %s: %s", limit, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return time.Since(began)
}

// share gives Sam a level in Multies and waits until both engines know.
func (r *workspaceRig) share(level string) {
	r.t.Helper()
	r.multies.change(rigHost, func(d *rigDevice) {
		d.Grants = slices.DeleteFunc(d.Grants, func(g map[string]any) bool { return g["id"] == "usr_sam" })
		if level != "none" {
			d.Grants = append(d.Grants, map[string]any{"kind": "person", "id": "usr_sam", "level": level})
		}
	})
	r.eventually("the engines do not know of the change", 10*time.Second, func() bool {
		p := peerOf(r.viewer, rigHost)
		h := peerOf(r.host, rigViewer)
		if level == "none" || level == "see" {
			return p == nil && h == nil
		}
		return p != nil && p.YourAccess == level && h != nil && h.TheirAccess == level
	})
}

func peerOf(n *rigNode, device string) *daemon.SessionPeer {
	for _, p := range n.d.SessionPeers() {
		if p.DeviceID == device {
			return &p
		}
	}
	return nil
}

func (r *workspaceRig) connect(verified bool) (*SessionViewer, *viewerApp, error) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := r.viewer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
	if err != nil {
		return nil, nil, err
	}
	app := newViewerApp()
	v, err := r.viewer.connectAuthorizedSessionVerified(conn, r.viewer.d.Status().NodeName, app, 10*time.Second, r.viewer.d.SessionPeers, app, verified)
	return v, app, err
}

func (r *workspaceRig) must(v *SessionViewer, app *viewerApp, err error) (*SessionViewer, *viewerApp) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(v.Close)
	return v, app
}

const tap = `{"kind":"pointer","action":"click","button":"left","x":1,"y":1}`

// tapsUntilNone sends taps while work runs, and then says how long after work
// began the last one reached the app.
func (r *workspaceRig) tapsStop(v *SessionViewer, work func()) time.Duration {
	r.t.Helper()
	stop := make(chan struct{})
	var sending sync.WaitGroup
	sending.Add(1)
	go func() {
		defer sending.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				_ = v.SendInputJSON(tap)
			}
		}
	}()
	before := r.app.count(&r.app.taps)
	r.eventually("no tap arrives", 10*time.Second, func() bool { return r.app.count(&r.app.taps) > before+3 })
	began := time.Now()
	work()
	last, at := r.app.count(&r.app.taps), time.Now()
	for time.Since(at) < 600*time.Millisecond && time.Since(began) < 10*time.Second {
		if n := r.app.count(&r.app.taps); n != last {
			last, at = n, time.Now()
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(stop)
	sending.Wait()
	return at.Sub(began)
}

func TestAlwaysAllowEndToEnd(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("control")

	// Asked first, as ever, also with a confirmed user.
	v, app := r.must(r.connect(true))
	if r.app.count(&r.app.asked) != 1 || len(r.app.unattended) != 0 {
		t.Fatal("not asked")
	}
	v.Close()
	<-app.closed
	r.eventually("the start and end of an asked session are not reported", 10*time.Second, func() bool { return len(r.multies.reported("session_end")) == 1 })
	if s := r.multies.reported("session_start")[0]; s["viewerEnrollmentId"] != rigViewer || s["unattended"] != false || s["level"] != "view" || s["enrollmentId"] != rigHost {
		t.Fatalf("reported %v", s)
	}
	if e := r.multies.reported("session_end")[0]; e["endedBy"] != "viewer" {
		t.Fatalf("reported %v", e)
	}

	until := time.Now().Add(time.Hour).UnixMilli()
	if err := r.sharing.SetAlways("person", "usr_sam", "control", until); err != nil {
		t.Fatal(err)
	}
	r.eventually("the viewer is not told it needs no asking", 10*time.Second, func() bool {
		st := r.viewer.d.Status()
		return len(st.Peers) == 1 && st.Peers[0].AlwaysForMe == "control"
	})
	r.eventually("OnSharingChanged", 5*time.Second, func() bool { return r.app.count(&r.app.change) > 0 })

	// Not confirmed: asked.
	r.app.with(func() { r.app.answer = false })
	if _, _, err := r.connect(false); err == nil || r.app.count(&r.app.asked) != 2 {
		t.Fatalf("let in without a confirmed user: %v", err)
	}
	// Confirmed: let in, the app is told, and control starts allowed.
	v, app = r.must(r.connect(true))
	if r.app.count(&r.app.asked) != 2 {
		t.Fatal("asked although always allowed")
	}
	r.eventually("control does not start allowed", 5*time.Second, func() bool { return app.control() == "allowed" })
	var told map[string]any
	r.app.with(func() { json.Unmarshal([]byte(r.app.unattended[0]), &told) })
	if told["viewer"] != "Sam" || told["viewer_device"] != "Sam's phone" || told["level"] != "control" || told["until_ms"] != float64(until) || !strings.HasPrefix(fmt.Sprint(told["session"]), "ses_") || len(told) != 5 {
		t.Fatalf("OnUnattended %v", told)
	}

	// Lowered to view: the taps stop, the picture goes on.
	if took := r.tapsStop(v, func() {
		if err := r.sharing.SetGrant("person", "usr_sam", "view"); err != nil {
			t.Fatal(err)
		}
	}); took > 2*time.Second {
		t.Fatalf("taps went on for %s", took)
	}
	r.eventually("the viewer is not told control ended", 2*time.Second, func() bool { return app.control() == "revoked" })
	select {
	case <-app.closed:
		t.Fatal("viewing ended too")
	default:
	}
	if v.RequestControl() == nil {
		r.eventually("control is given again", 2*time.Second, func() bool { return app.control() == "declined" || app.control() == "revoked" })
	}

	// Stop: ended at once, paused, and the next one is asked about.
	began := time.Now()
	r.host.EndActiveSession(true)
	<-app.closed
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("Stop took %s", took)
	}
	r.host.viewRest = cooldown.Cooldown{} // the wait after the no is over
	if _, _, err := r.connect(true); err == nil || r.app.count(&r.app.asked) != 3 {
		t.Fatalf("after Stop: %v, asked %d times", err, r.app.count(&r.app.asked))
	}
	r.eventually("the end is not reported", 10*time.Second, func() bool { return len(r.multies.reported("session_end")) == 2 })
	if s, e := r.multies.reported("session_start")[1], r.multies.reported("session_end")[1]; s["unattended"] != true || s["level"] != "control" || s["sessionId"] != told["session"] || e["endedBy"] != "host" {
		t.Fatalf("reported %v / %v", s, e)
	}
	r.eventually("the pause is not told", 5*time.Second, func() bool {
		a := r.multies.reported("always")
		return a[len(a)-1]["paused"] == true
	})
	if err := r.sharing.ResumeAlways(); err != nil {
		t.Fatal(err)
	}
	v, app = r.must(r.connect(true))
	if r.app.count(&r.app.asked) != 3 || app == nil {
		t.Fatal("asked after resuming")
	}
	// Turned off at the device: what began by it ends.
	began = time.Now()
	if err := r.sharing.ClearAlways("person", "usr_sam"); err != nil {
		t.Fatal(err)
	}
	<-app.closed
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("ending took %s", took)
	}
	r.eventually("the end is not reported", 10*time.Second, func() bool { return len(r.multies.reported("session_end")) == 3 })
	if e := r.multies.reported("session_end")[2]; e["endedBy"] != "permission" {
		t.Fatalf("reported %v", e)
	}
	_ = v
}

// Every way to take access away ends a running session within two seconds,
// over the relay, and the next attempt gets nowhere.
func TestTakingAccessAwayEndsTheSession(t *testing.T) {
	for name, take := range map[string]func(r *workspaceRig){
		"grant removed in Multies": func(r *workspaceRig) {
			r.multies.change(rigHost, func(d *rigDevice) { d.Grants = d.Grants[:1] })
		},
		"lowered to see in Multies": func(r *workspaceRig) {
			r.multies.change(rigHost, func(d *rigDevice) { d.Grants[1]["level"] = "see" })
		},
		"taken away at the device, Multies out of reach": func(r *workspaceRig) {
			r.multies.mu.Lock()
			r.multies.down = true
			r.multies.mu.Unlock()
			if err := r.sharing.SetGrant("person", "usr_sam", "none"); err != nil {
				r.t.Fatal(err)
			}
		},
		"the viewer's device removed": func(r *workspaceRig) {
			r.multies.mu.Lock()
			r.multies.devices[rigViewer].Removed = true
			r.multies.mu.Unlock()
			r.multies.post("/api/multies/revoked", map[string]any{"enrollment_ids": []string{rigViewer}})
		},
		"the host's device removed": func(r *workspaceRig) {
			r.multies.mu.Lock()
			r.multies.devices[rigHost].Removed = true
			r.multies.mu.Unlock()
			r.multies.post("/api/multies/revoked", map[string]any{"enrollment_ids": []string{rigHost}})
		},
		"Stop": func(r *workspaceRig) { r.app.with(func() { r.app.answer = false }); r.host.EndActiveSession(false) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newWorkspaceRig(t)
			r.share("control")
			r.app.autoDecide = true
			v, app := r.must(r.connect(false))
			r.eventually("control", 5*time.Second, func() bool { return v.RequestControl() == nil || app.control() == "allowed" })
			r.eventually("control", 5*time.Second, func() bool { return app.control() == "allowed" })
			var ended time.Duration
			began := time.Now()
			taps := r.tapsStop(v, func() {
				began = time.Now()
				take(r)
				r.eventually("the session goes on", 2*time.Second, func() bool { return r.app.count(&r.app.ends) == 1 })
				ended = time.Since(began)
			})
			t.Logf("last tap after %s, session ended after %s", taps.Round(time.Millisecond), ended.Round(time.Millisecond))
			if taps > 2*time.Second {
				t.Fatalf("taps went on for %s", taps)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			conn, err := r.viewer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
			if err == nil && name != "Stop" {
				conn.Close()
				t.Fatal("the port is still open")
			}
		})
	}
}

// The same without the relay, where only the devices themselves can act.
func TestTakingAccessAwayEndsADirectSession(t *testing.T) {
	r := newWorkspaceRigWith(t, true)
	r.share("view")
	for end := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if p := r.host.d.PeerStatuses(); len(p) == 1 && p[0].Online && p[0].Endpoint != "" && !p[0].Relay {
			break
		}
		if time.Now().After(end) {
			t.Skip("this computer has no address the two engines can reach each other at")
		}
	}
	_, app := r.must(r.connect(false))
	began := time.Now()
	r.multies.change(rigHost, func(d *rigDevice) { d.Grants = d.Grants[:1] })
	r.eventually("the session goes on", 2*time.Second, func() bool { return r.app.count(&r.app.ends) == 1 })
	t.Logf("ended after %s without the relay", time.Since(began).Round(time.Millisecond))
	<-app.closed
}

// Multies going away changes nothing: no session is blocked or ended, no
// entry is lost, and nobody gets more.
func TestMultiesBeingDownChangesNothing(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("view")
	if err := r.sharing.SetAlways("person", "usr_sam", "view", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// The first packet between two devices can wait 5 seconds for WireGuard's
	// second handshake. That is not what is measured here.
	if conn, err := r.viewer.net.DialTCPAddrPort(netip.AddrPortFrom(r.host.ip, SessionPort)); err != nil {
		t.Fatal(err)
	} else {
		conn.Close()
	}
	r.multies.mu.Lock()
	r.multies.down = true
	r.multies.mu.Unlock()
	began := time.Now()
	v, app := r.must(r.connect(true))
	if r.app.count(&r.app.asked) != 0 || time.Since(began) > 5*time.Second {
		t.Fatalf("asked %d times, connected in %s", r.app.count(&r.app.asked), time.Since(began))
	}
	if err := r.sharing.SetGrant("person", "usr_sam", "control"); err == nil || err.Error() != "Can't reach Multies right now. Try again." {
		t.Fatalf("raised without Multies: %v", err)
	}
	if v.RequestControl() == nil {
		r.eventually("control beyond the grant", 3*time.Second, func() bool { return app.control() == "declined" || app.control() == "revoked" })
	}
	if n := r.app.count(&r.app.taps); n != 0 {
		t.Fatal("tapped")
	}
	select {
	case <-app.closed:
		t.Fatal("the session ended")
	case <-time.After(1500 * time.Millisecond):
	}
	v.Close()
	r.eventually("ended", 5*time.Second, func() bool { return r.app.count(&r.app.ends) == 1 })
	r.multies.mu.Lock()
	r.multies.down = false
	r.multies.mu.Unlock()
	r.eventually("reports were lost", 15*time.Second, func() bool {
		return len(r.multies.reported("session_start")) == 1 && len(r.multies.reported("session_end")) == 1
	})
}

// The old call never lets anyone in without asking, and only the session port
// is open to a viewer.
func TestOldHostCallAlwaysAsks(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("view")
	if err := r.sharing.SetAlways("person", "usr_sam", "view", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.host.StopSessionHost()
	ln := r.listen()
	r.app.with(func() { r.app.answer = false })
	if err := r.host.startSessionHostWithControlLookup(ln, r.host.d.Status().NodeName, r.app, 15*time.Second, r.host.d.SessionPeers, r.app); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.connect(true); err == nil || r.app.count(&r.app.asked) != 1 || len(r.app.unattended) != 0 {
		t.Fatalf("not asked: %v", err)
	}
	files, err := r.host.net.ListenTCPAddrPort(netip.AddrPortFrom(r.host.ip, 445))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if c, err := r.viewer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, 445)); err == nil {
		c.Close()
		t.Fatal("another service is open to a viewer")
	}
}

// What the app developers get, from this run. Run with -v to see it.
func TestSampleJSON(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("view")
	if err := r.sharing.SetAlways("person", "usr_sam", "view", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.must(r.connect(true))
	if err := r.sharing.Refresh(); err != nil {
		t.Fatal(err)
	}
	st, err := daemon.LoadState(r.host.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/map", "/api/sharing"} {
		req, _ := http.NewRequest(http.MethodGet, st.Server+path, nil)
		req.Header.Set("X-Node-ID", st.NodeID)
		req.Header.Set("X-Node-Token", st.NodeToken)
		req.Header.Set("X-Mnet-Caps", "access1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		b.ReadFrom(res.Body)
		res.Body.Close()
		t.Logf("GET %s\n%s", path, strings.ReplaceAll(b.String(), st.NodeToken, "<token>"))
	}
	t.Logf("Sharing.View()\n%s", r.sharing.View())
	r.app.with(func() { t.Logf("OnUnattended\n%s", r.app.unattended[0]) })
	t.Logf("viewer Status()\n%s", r.viewer.Status())
}
