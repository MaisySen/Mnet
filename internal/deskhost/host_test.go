package deskhost

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/session"
)

// No test here makes a real capturer, injector or encoder: every device is a
// fake, and so nothing reaches this computer's screen, mouse or keyboard.

var (
	viewerKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	secondKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
)

func viewerPeer() daemon.SessionPeer {
	return daemon.SessionPeer{Name: "viewer", IPv4: "127.0.0.1", PublicKey: viewerKey}
}

func secondPeer() daemon.SessionPeer {
	return daemon.SessionPeer{Name: "second", IPv4: "127.0.0.2", PublicKey: secondKey}
}

func workspacePeer(level string) daemon.SessionPeer {
	p := viewerPeer()
	p.Workspace, p.DeviceID, p.OwnerID, p.OwnerName, p.TheirAccess = true, "device-1", "owner-1", "Sam", level
	return p
}

// leakCheck fails the test when it leaves goroutines behind. Call it first,
// so that its check runs after every other cleanup.
func leakCheck(t *testing.T) {
	t.Helper()
	base := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > base {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				n := runtime.Stack(buf, true)
				t.Errorf("%d goroutines left, %d before:\n%s", runtime.NumGoroutine(), base, buf[:n])
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// peerList is the daemon's evidence, as a test changes it.
type peerList struct {
	mu    sync.Mutex
	peers []daemon.SessionPeer
	err   error
	// hang, when set, holds every call until it closes.
	hang             chan struct{}
	calls, most, now int // calls made, most at once, under way
}

func newPeers(peers ...daemon.SessionPeer) *peerList { return &peerList{peers: peers} }

func (p *peerList) set(peers ...daemon.SessionPeer) {
	p.mu.Lock()
	p.peers = peers
	p.mu.Unlock()
}

func (p *peerList) fail(err error) {
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
}

func (p *peerList) hangOn(c chan struct{}) {
	p.mu.Lock()
	p.hang = c
	p.mu.Unlock()
}

func (p *peerList) mostAtOnce() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.most
}

func (p *peerList) get() ([]daemon.SessionPeer, error) {
	p.mu.Lock()
	p.calls++
	p.now++
	p.most = max(p.most, p.now)
	hang := p.hang
	p.mu.Unlock()
	if hang != nil {
		<-hang
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now--
	return append([]daemon.SessionPeer(nil), p.peers...), p.err
}

type question struct {
	peer    string
	timeout time.Duration
}

// fakeApprover answers through channels. Its open questions return no when
// the test ends.
type fakeApprover struct {
	views, controls       chan question
	viewYes, controlYes   chan bool
	released              chan struct{}
	states                chan string
	mu                    sync.Mutex
	told                  []string
	beforeViewAnswer      func()
	beforeControlQuestion func()
	beforeControlAnswer   func()
	onTell                func(string)
}

func newApprover(t *testing.T) *fakeApprover {
	a := &fakeApprover{
		views: make(chan question, 16), controls: make(chan question, 16),
		viewYes: make(chan bool), controlYes: make(chan bool),
		released: make(chan struct{}), states: make(chan string, 1024),
	}
	t.Cleanup(func() { close(a.released) })
	return a
}

func (a *fakeApprover) AskView(peer string, timeout time.Duration) bool {
	a.views <- question{peer, timeout}
	select {
	case yes := <-a.viewYes:
		if a.beforeViewAnswer != nil {
			a.beforeViewAnswer()
		}
		return yes
	case <-a.released:
		return false
	}
}

func (a *fakeApprover) AskControl(peer string, timeout time.Duration) bool {
	if a.beforeControlQuestion != nil {
		a.beforeControlQuestion()
	}
	a.controls <- question{peer, timeout}
	select {
	case yes := <-a.controlYes:
		if a.beforeControlAnswer != nil {
			a.beforeControlAnswer()
		}
		return yes
	case <-a.released:
		return false
	}
}

func (a *fakeApprover) Tell(state string) {
	a.mu.Lock()
	a.told = append(a.told, state)
	a.mu.Unlock()
	select {
	case a.states <- state:
	default:
	}
	if a.onTell != nil {
		a.onTell(state)
	}
}

func (a *fakeApprover) lastTold() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.told) == 0 {
		return ""
	}
	return a.told[len(a.told)-1]
}

func (a *fakeApprover) toldStates() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.told...)
}

func (a *fakeApprover) count(state string) int {
	n := 0
	for _, s := range a.toldStates() {
		if s == state {
			n++
		}
	}
	return n
}

// waitState waits until state is told, from what was told since the last wait.
func (a *fakeApprover) waitState(t *testing.T, state string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-a.states:
			if s == state {
				return
			}
		case <-timeout:
			t.Fatalf("never told %q; told %v", state, a.toldStates())
		}
	}
}

func (a *fakeApprover) nextView(t *testing.T) question {
	t.Helper()
	select {
	case q := <-a.views:
		return q
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was asked about viewing")
		return question{}
	}
}

func (a *fakeApprover) nextControl(t *testing.T) question {
	t.Helper()
	select {
	case q := <-a.controls:
		return q
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was asked about control")
		return question{}
	}
}

func (a *fakeApprover) noQuestion(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case q := <-a.views:
		t.Fatalf("asked about viewing: %+v", q)
	case q := <-a.controls:
		t.Fatalf("asked about control: %+v", q)
	case <-time.After(wait):
	}
}

var (
	jpegOnce sync.Once
	jpegData []byte
)

func testJPEG() []byte {
	jpegOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 64, 48))
		for y := range 48 {
			for x := range 64 {
				img.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 5), 90, 255})
			}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			panic(err)
		}
		jpegData = b.Bytes()
	})
	return jpegData
}

// fakeCapturer says changed as winscreen does: when the screen is not the one
// it returned last, to whomever that was. The screen changes with every
// capture unless it is still. It fails after Close as a real one does.
type fakeCapturer struct {
	mu     sync.Mutex
	err    error
	closed bool
	calls  int
	still  bool
	taken  bool
}

func (c *fakeCapturer) Capture() ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.closed {
		return nil, false, errors.New("fake capturer closed")
	}
	if c.err != nil {
		return nil, false, c.err
	}
	changed := !c.taken || !c.still
	c.taken = true
	return testJPEG(), changed, nil
}

func (c *fakeCapturer) Geometry() (int, int) { return 64, 48 }

func (c *fakeCapturer) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func (c *fakeCapturer) setErr(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
}

func (c *fakeCapturer) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *fakeCapturer) captures() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// recordedInput is what an injector was given, shared by the two kinds.
type recordedInput struct {
	mu         sync.Mutex
	events     []session.InputEvent
	closed     bool
	afterClose int
}

func (r *recordedInput) record(ev session.InputEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		r.afterClose++
		return errors.New("fake injector closed")
	}
	r.events = append(r.events, ev)
	return nil
}

func (r *recordedInput) got() []session.InputEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]session.InputEvent(nil), r.events...)
}

func (r *recordedInput) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	return nil
}

func (r *recordedInput) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// fakeInjector lets go of what it holds itself, as winscreen's does.
type fakeInjector struct {
	recordedInput
	releases int
	refuse   error           // what ReleaseAll fails with
	down     map[string]bool // what is held
}

func (i *fakeInjector) Inject(ev session.InputEvent) error {
	if err := i.record(ev); err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	switch ev.Action {
	case "down":
		if i.down == nil {
			i.down = map[string]bool{}
		}
		i.down[ev.Button+ev.Text+ev.Key] = true
	case "up":
		delete(i.down, ev.Button+ev.Text+ev.Key)
	}
	return nil
}

func (i *fakeInjector) ReleaseAll() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.releases++
	if i.refuse != nil {
		return i.refuse
	}
	i.down = nil
	return nil
}

func (i *fakeInjector) setRefuse(err error) {
	i.mu.Lock()
	i.refuse = err
	i.mu.Unlock()
}

func (i *fakeInjector) holds() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.down)
}

func (i *fakeInjector) released() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.releases
}

// plainInjector knows nothing of what is held: the host has to let go for it.
type plainInjector struct{ recordedInput }

func (i *plainInjector) Inject(ev session.InputEvent) error { return i.record(ev) }

// fakeVideo makes a unit about every 10 ms: a key first, after a keyframe
// request three deltas and then a key, and deltas otherwise.
type fakeVideo struct {
	mu                         sync.Mutex
	running                    bool
	starts, stops, nexts, asks int
	seq, keyIn                 int

	startErr, err error         // StartVideo's, and NextVideo's once set
	block         chan struct{} // holds StartVideo until it closes
	blocked       bool
	width         int  // 64 when 0
	noKey         bool // the units are deltas only
	bitrates      []int
}

func (v *fakeVideo) set(f func()) { v.mu.Lock(); f(); v.mu.Unlock() }

func (v *fakeVideo) StartVideo(codec string, bitrate int) (int, int, error) {
	return v.StartVideoContext(context.Background(), codec, bitrate)
}

func (v *fakeVideo) StartVideoContext(ctx context.Context, codec string, bitrate int) (int, int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if codec != "h264" {
		return 0, 0, fmt.Errorf("codec %q", codec)
	}
	v.starts++
	v.bitrates = append(v.bitrates, bitrate)
	if v.block != nil {
		block := v.block
		v.blocked = true
		v.mu.Unlock()
		var ended error
		select {
		case <-block:
		case <-ctx.Done():
			ended = ctx.Err()
		}
		v.mu.Lock()
		if ended != nil {
			return 0, 0, ended
		}
	}
	if v.startErr != nil {
		return 0, 0, v.startErr
	}
	v.running, v.seq, v.keyIn = true, 0, 0
	return max(v.width, 64), 48, nil
}

func (v *fakeVideo) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	time.Sleep(min(wait, 10*time.Millisecond))
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err != nil {
		return session.VideoUnit{}, v.err
	}
	if !v.running {
		return session.VideoUnit{}, errors.New("fake video not running")
	}
	v.nexts++
	v.seq++
	key := v.seq == 1 && !v.noKey
	if v.keyIn > 0 {
		if v.keyIn--; v.keyIn == 0 {
			key = true
		}
	}
	data := []byte{0, 0, 0, 1, 0x41, byte(v.seq), byte(v.seq >> 8)}
	if key {
		data[4] = 0x65
	}
	return session.VideoUnit{Data: data, Key: key}, nil
}

func (v *fakeVideo) SetBitrate(int) {}

func (v *fakeVideo) RequestKeyFrame() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.asks++
	if v.keyIn == 0 {
		v.keyIn = 4
	}
}

func (v *fakeVideo) StopVideo() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stops++
	v.running = false
}

func (v *fakeVideo) counts() (starts, stops, nexts, asks int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.starts, v.stops, v.nexts, v.asks
}

// fakeClock hands out timers that fire only when the test says so.
type fakeClock struct {
	timers chan *fakeTimer
	at     atomic.Int64
}

func (c *fakeClock) now() time.Duration      { return time.Duration(c.at.Load()) }
func (c *fakeClock) advance(d time.Duration) { c.at.Add(int64(d)) }

type fakeTimer struct {
	d time.Duration
	c chan time.Time
}

func newClock() *fakeClock { return &fakeClock{timers: make(chan *fakeTimer, 16)} }

func (c *fakeClock) timer(d time.Duration) (<-chan time.Time, func() bool) {
	ft := &fakeTimer{d: d, c: make(chan time.Time, 1)}
	c.timers <- ft
	return ft.c, func() bool { return true }
}

func (c *fakeClock) next(t *testing.T) *fakeTimer {
	t.Helper()
	select {
	case ft := <-c.timers:
		return ft
	case <-time.After(5 * time.Second):
		t.Fatal("no timer was started")
		return nil
	}
}

// rig is a host serving on a loopback listener, with its fakes.
type rig struct {
	t      *testing.T
	srv    *server
	addr   string
	peers  *peerList
	ap     *fakeApprover
	cap    *fakeCapturer
	cancel context.CancelFunc
	done   chan error
	result error
	ended  bool

	session *atomic.Pointer[viewerSession] // of controlled
}

func defaultOptions(peers *peerList, ap *fakeApprover, cap *fakeCapturer, inj session.Injector) Options {
	return Options{MeshIP: "127.0.0.1", NodeName: "desk", Peers: peers.get, Capturer: cap, Injector: inj, Approver: ap,
		ConfirmedFor: func() time.Duration { return 0 }}
}

func startHost(t *testing.T, opts Options, tweak func(*server)) *rig {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(opts)
	if tweak != nil {
		tweak(srv)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{t: t, srv: srv, addr: ln.Addr().String(), cancel: cancel, done: make(chan error, 1)}
	if c, ok := opts.Capturer.(*fakeCapturer); ok {
		r.cap = c
	}
	if a, ok := opts.Approver.(*fakeApprover); ok {
		r.ap = a
	}
	go func() { r.done <- srv.serve(ctx, ln) }()
	t.Cleanup(func() { r.stop() })
	return r
}

// stop ends Serve and returns what it returned.
func (r *rig) stop() error {
	r.t.Helper()
	if r.ended {
		return r.result
	}
	r.cancel()
	select {
	case r.result = <-r.done:
	case <-time.After(10 * time.Second):
		r.t.Fatal("Serve did not return after its context ended")
	}
	r.ended = true
	return r.result
}

// viewer is one connected viewer, as session connect makes it.
type viewer struct {
	m      *session.Mux
	v      *session.Viewer
	ctl    *session.ViewerControl
	frames chan session.ScreenFrame
	video  chan session.ScreenFrame

	// The clock that sendJSON tells the time of its events by. Without one it
	// says no time, as viewers up to 0.11 do.
	clock *fakeClock
}

type dialed struct {
	vw  *viewer
	err error
}

func (r *rig) dial(name, local string, codecs ...string) <-chan dialed {
	out := make(chan dialed, 1)
	go func() {
		d := net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(local)}}
		conn, err := d.Dial("tcp4", r.addr)
		if err != nil {
			out <- dialed{err: err}
			return
		}
		conn.SetDeadline(time.Now().Add(80 * time.Second))
		m, _, err := session.DialHello(conn, name, nil, session.Hello{ControlV1: true, RequireAttendedView: true, Codecs: codecs})
		if err != nil {
			out <- dialed{err: err}
			return
		}
		conn.SetDeadline(time.Time{})
		vw := &viewer{m: m, ctl: session.NewViewerControl(nil), frames: make(chan session.ScreenFrame, 4096), video: make(chan session.ScreenFrame, 4096)}
		vw.v = session.ConnectViewerWithOptions(m, session.ViewerOptions{
			Control: vw.ctl,
			OnFrame: func(fr session.ScreenFrame) {
				select {
				case vw.frames <- fr:
				default:
				}
			},
			OnVideo: func(fr session.ScreenFrame) {
				select {
				case vw.video <- fr:
				default:
				}
			},
		})
		out <- dialed{vw: vw}
	}()
	return out
}

func (r *rig) await(t *testing.T, c <-chan dialed) dialed {
	t.Helper()
	select {
	case d := <-c:
		if d.vw != nil {
			t.Cleanup(func() { d.vw.m.Close() })
		}
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("the viewer never heard back")
		return dialed{}
	}
}

// admit connects the viewer and allows viewing.
func (r *rig) admit(t *testing.T, name, local string, codecs ...string) *viewer {
	t.Helper()
	c := r.dial(name, local, codecs...)
	q := r.ap.nextView(t)
	if q.timeout != 45*time.Second {
		t.Fatalf("viewing asked with timeout %v, want 45s", q.timeout)
	}
	r.ap.viewYes <- true
	d := r.await(t, c)
	if d.err != nil {
		t.Fatalf("viewer not admitted: %v", d.err)
	}
	r.ap.waitState(t, StateViewing)
	return d.vw
}

func refusedReason(t *testing.T, err error) string {
	t.Helper()
	var refused *session.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want a refusal", err)
	}
	return refused.Reason
}

func waitControlState(t *testing.T, vw *viewer, state string) {
	t.Helper()
	waitFor(t, "control "+state, func() bool { return vw.ctl.Snapshot().State == state })
}

// grantControl asks for control as the viewer and allows it at the host.
func (r *rig) grantControl(t *testing.T, vw *viewer) {
	t.Helper()
	waitFor(t, "a control channel to ask on", func() bool {
		switch vw.ctl.Snapshot().State {
		case "available", "declined", "revoked":
			return true
		}
		return false
	})
	if err := vw.ctl.Request(); err != nil {
		t.Fatal(err)
	}
	q := r.ap.nextControl(t)
	if q.timeout != 30*time.Second {
		t.Fatalf("control asked with timeout %v, want 30s", q.timeout)
	}
	r.ap.controlYes <- true
	waitControlState(t, vw, "allowed")
	r.ap.waitState(t, StateControlling)
}

// sendRaw writes an input event without the viewer's control binding, as a
// viewer that ignores the protocol would.
func sendRaw(t *testing.T, vw *viewer, ev session.InputEvent) {
	t.Helper()
	if err := vw.m.SendJSON(session.StreamInput, session.PriInteractive, ev); err != nil {
		t.Fatal(err)
	}
}

func noInput(t *testing.T, in *recordedInput, wait time.Duration) {
	t.Helper()
	time.Sleep(wait)
	if got := in.got(); len(got) > 0 {
		t.Fatalf("input reached the injector: %+v", got)
	}
}

func nextFrame(t *testing.T, vw *viewer) session.ScreenFrame {
	t.Helper()
	select {
	case fr := <-vw.frames:
		return fr
	case <-time.After(5 * time.Second):
		t.Fatal("no picture came")
		return session.ScreenFrame{}
	}
}

func nextUnit(t *testing.T, vw *viewer) session.ScreenFrame {
	t.Helper()
	select {
	case fr := <-vw.video:
		return fr
	case <-time.After(5 * time.Second):
		t.Fatal("no video came")
		return session.ScreenFrame{}
	}
}

func drain(c chan session.ScreenFrame) {
	for {
		select {
		case <-c:
		default:
			return
		}
	}
}

func isOpen(m *session.Mux) bool {
	select {
	case <-m.Closed():
		return false
	default:
		return true
	}
}

func TestOnlyACurrentMatchedPeerIsAdmitted(t *testing.T) {
	refusedWithoutAsking := []struct {
		name  string
		claim string
		peers []daemon.SessionPeer
		err   error
		want  string
	}{
		{"unknown name", "stranger", []daemon.SessionPeer{viewerPeer()}, nil, "identity check failed"},
		{"name from another address", "viewer", []daemon.SessionPeer{{Name: "viewer", IPv4: "100.64.0.9", PublicKey: viewerKey}}, nil, "identity check failed"},
		{"name used twice", "viewer", []daemon.SessionPeer{viewerPeer(), {Name: "VIEWER", IPv4: "100.64.0.9", PublicKey: secondKey}}, nil, "identity check failed"},
		{"address used twice", "viewer", []daemon.SessionPeer{viewerPeer(), {Name: "other", IPv4: "127.0.0.1", PublicKey: secondKey}}, nil, "identity check failed"},
		{"key not a key", "viewer", []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: "not-a-key"}}, nil, "identity check failed"},
		{"peer list unavailable", "viewer", []daemon.SessionPeer{viewerPeer()}, errors.New("local API down"), "identity check failed"},
		{"workspace grants nothing", "viewer", []daemon.SessionPeer{workspacePeer("")}, nil, "not allowed"},
	}
	for _, tc := range refusedWithoutAsking {
		t.Run(tc.name, func(t *testing.T) {
			leakCheck(t)
			peers := newPeers(tc.peers...)
			peers.fail(tc.err)
			ap := newApprover(t)
			r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), nil)
			d := r.await(t, r.dial(tc.claim, "127.0.0.1"))
			if reason := refusedReason(t, d.err); reason != tc.want {
				t.Fatalf("refused for %q, want %q", reason, tc.want)
			}
			ap.noQuestion(t, 100*time.Millisecond)
			if told := ap.toldStates(); len(told) > 0 {
				t.Fatalf("told %v about a viewer nobody was asked about", told)
			}
		})
	}

	t.Run("access ends while asked", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), nil)
		c := r.dial("viewer", "127.0.0.1")
		ap.nextView(t)
		peers.set()
		d := r.await(t, c)
		refusedReason(t, d.err)
		ap.waitState(t, StateEnded)
	})

	t.Run("key changes before the answer", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		changed := viewerPeer()
		changed.PublicKey = secondKey
		ap.beforeViewAnswer = func() { peers.set(changed) }
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), nil)
		c := r.dial("viewer", "127.0.0.1")
		ap.nextView(t)
		ap.viewYes <- true
		refusedReason(t, r.await(t, c).err)
	})

	t.Run("current matched peer", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(secondPeer(), workspacePeer("view"))
		ap := newApprover(t)
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), nil)
		c := r.dial("Viewer", "127.0.0.1")
		q := ap.nextView(t)
		if q.peer != "viewer (Sam)" {
			t.Fatalf("asked about %q, want the map's name and its owner", q.peer)
		}
		ap.viewYes <- true
		d := r.await(t, c)
		if d.err != nil {
			t.Fatal(d.err)
		}
		if fr := nextFrame(t, d.vw); !fr.Full {
			t.Fatalf("first picture not full: %+v", fr)
		}
		if got := ap.toldStates(); len(got) < 2 || got[0] != StateAskingView || got[1] != StateViewing {
			t.Fatalf("told %v, want asking-view then viewing", got)
		}
	})
}

func TestViewApprovalTimesOutAt45s(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	clock := newClock()
	r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), func(s *server) { s.timer, s.now = clock.timer, clock.now })

	c := r.dial("viewer", "127.0.0.1")
	if q := ap.nextView(t); q.timeout != 45*time.Second {
		t.Fatalf("AskView timeout %v, want 45s", q.timeout)
	}
	timer := clock.next(t)
	if timer.d != 45*time.Second {
		t.Fatalf("the host waits %v for the answer, want 45s", timer.d)
	}
	select {
	case d := <-c:
		t.Fatalf("decided before the 45 s passed: %+v", d)
	case <-time.After(200 * time.Millisecond):
	}
	timer.c <- time.Now()
	refusedReason(t, r.await(t, c).err)
	ap.waitState(t, StateEnded)

	// A yes that comes after the time is up admits nobody.
	ap.viewYes <- true
	ap.noQuestion(t, 100*time.Millisecond)

	// The question is closed: after a rest, the next viewer is asked.
	clock.advance(5 * time.Second)
	c = r.dial("viewer", "127.0.0.1")
	ap.nextView(t)
	clock.next(t)
	ap.viewYes <- true
	if d := r.await(t, c); d.err != nil {
		t.Fatalf("next viewer: %v", d.err)
	}
}

func TestControlNeedsItsOwnApproval(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	inj, clock := &fakeInjector{}, newClock()
	r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), func(s *server) { s.now = clock.now })
	vw := r.admit(t, "viewer", "127.0.0.1")

	// Viewing allows no input, whatever the viewer sends.
	waitControlState(t, vw, "available")
	sendRaw(t, vw, session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
	st := vw.ctl.Snapshot()
	sendRaw(t, vw, session.InputEvent{ControlSession: st.Session, ControlRequest: strings.Repeat("ab", 16), Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
	ap.noQuestion(t, 100*time.Millisecond)
	noInput(t, &inj.recordedInput, 200*time.Millisecond)

	// A request asks, separately, for 30 s; while it is open, no input.
	if err := vw.ctl.Request(); err != nil {
		t.Fatal(err)
	}
	if q := ap.nextControl(t); q.timeout != 30*time.Second || q.peer != "viewer" {
		t.Fatalf("control asked as %+v", q)
	}
	ap.waitState(t, StateAskingControl)
	st = vw.ctl.Snapshot()
	sendRaw(t, vw, session.InputEvent{ControlSession: st.Session, ControlRequest: st.Request, Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
	noInput(t, &inj.recordedInput, 200*time.Millisecond)

	// No keeps viewing going and gives no input.
	ap.controlYes <- false
	waitControlState(t, vw, "declined")
	ap.waitState(t, StateViewing)
	if err := vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5}); err == nil {
		t.Fatal("the viewer could send input after a no")
	}
	sendRaw(t, vw, session.InputEvent{ControlSession: st.Session, ControlRequest: st.Request, Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
	noInput(t, &inj.recordedInput, 200*time.Millisecond)
	drain(vw.frames)
	nextFrame(t, vw)

	// After a rest, a new request asks again; yes gives the mouse and keyboard.
	clock.advance(5 * time.Second)
	r.grantControl(t, vw)
	click := session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 7, Y: 9}
	typed := session.InputEvent{Kind: "key", Text: "hi"}
	if err := vw.v.SendInput(click); err != nil {
		t.Fatal(err)
	}
	if err := vw.v.SendInput(typed); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "input", func() bool { return len(inj.got()) == 2 })
	got := inj.got()
	if got[0].Action != "click" || got[0].X != 7 || got[0].Y != 9 || got[1].Text != "hi" {
		t.Fatalf("injected %+v", got)
	}
	if n := ap.count(StateAskingView); n != 1 {
		t.Fatalf("viewing asked %d times", n)
	}
}

func TestRevokedPeerEndsSessionAndReleasesInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		peer  daemon.SessionPeer
		after []daemon.SessionPeer // the evidence once access ends
	}{
		{"peer removed", viewerPeer(), nil},
		{"workspace access withdrawn", workspacePeer("control"), []daemon.SessionPeer{workspacePeer("")}},
		{"key replaced", viewerPeer(), []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: secondKey}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leakCheck(t)
			peers := newPeers(tc.peer)
			ap := newApprover(t)
			inj := &fakeInjector{}
			r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
			vw := r.admit(t, "viewer", "127.0.0.1")
			r.grantControl(t, vw)
			vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 3, Y: 4})
			vw.v.SendInput(session.InputEvent{Kind: "key", Action: "down", Text: "a"})
			waitFor(t, "held input", func() bool { return len(inj.got()) == 2 })
			released := inj.released()

			revoked := time.Now()
			peers.set(tc.after...)
			select {
			case <-vw.m.Closed():
			case <-time.After(5 * time.Second):
				t.Fatal("the session went on after its access ended")
			}
			took := time.Since(revoked)
			t.Logf("ended %v after access ended", took)
			if took > time.Second {
				t.Errorf("ended %v after access ended; the check runs every 125 ms", took)
			}
			waitFor(t, "release", func() bool { return inj.released() > released })
			ap.waitState(t, StateEnded)
			if inj.isClosed() {
				t.Fatal("the session closed the computer's injector; the next session needs it")
			}
			if n := len(inj.got()); n != 2 {
				t.Fatalf("%d events injected, want the 2 before the end", n)
			}
		})
	}

	t.Run("injector without ReleaseAll", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		inj := &plainInjector{}
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		r.grantControl(t, vw)
		vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "down", Button: "right", X: 3, Y: 4})
		vw.v.SendInput(session.InputEvent{Kind: "key", Action: "down", Text: "a"})
		vw.v.SendInput(session.InputEvent{Kind: "key", Action: "down", Text: "b"})
		vw.v.SendInput(session.InputEvent{Kind: "key", Action: "up", Text: "b"})
		waitFor(t, "held input", func() bool { return len(inj.got()) == 4 })
		peers.set()
		<-vw.m.Closed()
		waitFor(t, "release", func() bool { return len(inj.got()) == 6 })
		ups := map[string]bool{}
		for _, ev := range inj.got()[4:] {
			if ev.Action != "up" {
				t.Fatalf("release sent %+v", ev)
			}
			ups[ev.Kind+":"+ev.Button+ev.Text] = true
		}
		if !ups["pointer:right"] || !ups["key:a"] {
			t.Fatalf("released %v, want the right button and a", ups)
		}
	})
}

func TestOneSessionAtATime(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer(), secondPeer())
	ap := newApprover(t)
	cap, inj := &fakeCapturer{}, &fakeInjector{}
	r := startHost(t, defaultOptions(peers, ap, cap, inj), nil)
	first := r.admit(t, "viewer", "127.0.0.1")

	d := r.await(t, r.dial("second", "127.0.0.2"))
	if reason := refusedReason(t, d.err); !strings.Contains(reason, "another viewer") {
		t.Fatalf("second viewer refused for %q", reason)
	}
	ap.noQuestion(t, 100*time.Millisecond)
	if !isOpen(first.m) {
		t.Fatal("the second viewer ended the first one's session")
	}
	nextFrame(t, first)

	// Once the first session is over, the next viewer is asked, and the
	// computer's capturer and injector serve it.
	first.m.Close()
	ap.waitState(t, StateEnded)
	if cap.isClosed() || inj.isClosed() {
		t.Fatal("a session closed the computer's devices")
	}
	second := r.admit(t, "second", "127.0.0.2")
	nextFrame(t, second)
	r.grantControl(t, second)
	second.v.SendInput(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1})
	waitFor(t, "input", func() bool { return len(inj.got()) == 1 })

	if err := r.stop(); err != nil {
		t.Fatalf("Serve returned %v", err)
	}
	waitFor(t, "the session to end with Serve", func() bool { return !isOpen(second.m) })
	if !cap.isClosed() || !inj.isClosed() {
		t.Fatal("Serve returned without closing the devices it was given")
	}
	if inj.afterClose != 0 {
		t.Fatal("input reached the injector after it was closed")
	}
}

func TestHostWithoutVideoSourceSendsJPEG(t *testing.T) {
	leakCheck(t)
	if _, video := newMedia(t.Context(), &fakeCapturer{}, nil, &videoOwner{}, nil).screen().(session.VideoSource); video {
		t.Fatal("a screen without a video source can encode video")
	}
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{}), nil)
	vw := r.admit(t, "viewer", "127.0.0.1", "h264")
	fr := nextFrame(t, vw)
	geo := vw.v.Geometry()
	if geo == nil || geo.Codec != "jpeg" || !geo.V2 || geo.Width != 64 || geo.Height != 48 {
		t.Fatalf("screen opened as %+v, want version 2 JPEG at 64x48", geo)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(fr.Image)); err != nil || cfg.Width != 64 {
		t.Fatalf("picture is not the capturer's JPEG: %v", err)
	}
	select {
	case u := <-vw.video:
		t.Fatalf("video came: %+v", u)
	default:
	}
}

func TestVideoWhenViewerOffersH264(t *testing.T) {
	t.Run("offers h264", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		video := &fakeVideo{}
		opts := defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{})
		opts.Video = video
		r := startHost(t, opts, nil)
		vw := r.admit(t, "viewer", "127.0.0.1", "h264")
		first := nextUnit(t, vw)
		if !first.Key {
			t.Fatal("video did not begin with a key")
		}
		if geo := vw.v.Geometry(); geo == nil || geo.Codec != "h264" || geo.Width != 64 || geo.Height != 48 {
			t.Fatalf("screen opened as %+v", geo)
		}
		nextUnit(t, vw)
		vw.m.Close()
		ap.waitState(t, StateEnded)
		if starts, stops, _, _ := video.counts(); starts != 1 || stops != 1 {
			t.Fatalf("%d starts and %d stops, want one each", starts, stops)
		}
	})

	t.Run("viewer without h264", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		video := &fakeVideo{}
		opts := defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{})
		opts.Video = video
		r := startHost(t, opts, nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		nextFrame(t, vw)
		if geo := vw.v.Geometry(); geo == nil || geo.Codec != "jpeg" {
			t.Fatalf("screen opened as %+v", geo)
		}
		if starts, _, _, _ := video.counts(); starts != 0 {
			t.Fatal("the encoder started for a viewer that cannot decode it")
		}
	})
}

func TestWorkspaceViewLevelGetsNoControl(t *testing.T) {
	t.Run("view access", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(workspacePeer("view"))
		ap := newApprover(t)
		inj := &fakeInjector{}
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		nextFrame(t, vw)
		if err := vw.ctl.Request(); err == nil {
			t.Fatal("a viewer with view access could ask for control")
		}
		if st := vw.ctl.Snapshot().State; st != "unavailable" {
			t.Fatalf("control is %q for a viewer with view access", st)
		}
		sendRaw(t, vw, session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
		sendRaw(t, vw, session.InputEvent{Kind: "key", Text: "x"})
		ap.noQuestion(t, 100*time.Millisecond)
		noInput(t, &inj.recordedInput, 200*time.Millisecond)
		if !isOpen(vw.m) {
			t.Fatal("viewing ended")
		}
	})

	t.Run("lowered to view while controlling", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(workspacePeer("control"))
		ap := newApprover(t)
		inj := &fakeInjector{}
		r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		r.grantControl(t, vw)
		allowed := vw.ctl.Snapshot()
		vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 3, Y: 4})
		waitFor(t, "held button", func() bool { return len(inj.got()) == 1 })
		released := inj.released()

		peers.set(workspacePeer("view"))
		waitControlState(t, vw, "revoked")
		waitFor(t, "release", func() bool { return inj.released() > released })
		ap.waitState(t, StateViewing)
		sendRaw(t, vw, session.InputEvent{ControlSession: allowed.Session, ControlRequest: allowed.Request, Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
		time.Sleep(200 * time.Millisecond)
		if n := len(inj.got()); n != 1 {
			t.Fatalf("%d events injected after control was taken away", n-1)
		}
		if !isOpen(vw.m) {
			t.Fatal("viewing ended with control")
		}
		drain(vw.frames)
		nextFrame(t, vw)
	})
}

func TestSecureDesktopPausesSession(t *testing.T) {
	errSecure := errors.New("the secure desktop is in front")

	t.Run("pictures", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		cap, inj := &fakeCapturer{}, &fakeInjector{}
		opts := defaultOptions(peers, ap, cap, inj)
		opts.PauseErrors = []error{errSecure}
		r := startHost(t, opts, nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		r.grantControl(t, vw)
		vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 3, Y: 4})
		waitFor(t, "held button", func() bool { return len(inj.got()) == 1 })
		released := inj.released()

		cap.setErr(fmt.Errorf("capture: %w", errSecure))
		ap.waitState(t, StateSecureDesktop)
		waitFor(t, "release", func() bool { return inj.released() > released })
		time.Sleep(100 * time.Millisecond)
		drain(vw.frames)
		since := cap.captures()
		vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 5, Y: 5})
		select {
		case fr := <-vw.frames:
			t.Fatalf("a picture came during the secure desktop: %d", fr.Seq)
		case <-time.After(400 * time.Millisecond):
		}
		if cap.captures() <= since+1 {
			t.Fatal("the host stopped looking at the screen")
		}
		if n := len(inj.got()); n != 1 {
			t.Fatal("input reached the injector during the secure desktop")
		}
		if n := ap.count(StateSecureDesktop); n != 1 {
			t.Fatalf("told of the secure desktop %d times in one episode", n)
		}
		if !isOpen(vw.m) {
			t.Fatal("the secure desktop ended the session")
		}

		cap.setErr(nil)
		ap.waitState(t, StateSharing)
		nextFrame(t, vw)
		vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 6, Y: 6})
		waitFor(t, "input after the secure desktop", func() bool { return len(inj.got()) == 2 })
		if got := inj.got()[1]; got.X != 6 {
			t.Fatalf("injected %+v; input from the pause was kept", got)
		}
	})

	t.Run("video", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		ap := newApprover(t)
		cap, video := &fakeCapturer{}, &fakeVideo{}
		opts := defaultOptions(peers, ap, cap, &fakeInjector{})
		opts.Video, opts.PauseErrors = video, []error{errSecure}
		r := startHost(t, opts, nil)
		vw := r.admit(t, "viewer", "127.0.0.1", "h264")
		nextUnit(t, vw)

		cap.setErr(errSecure)
		ap.waitState(t, StateSecureDesktop)
		time.Sleep(150 * time.Millisecond)
		drain(vw.video)
		select {
		case u := <-vw.video:
			t.Fatalf("video came during the secure desktop: %+v", u)
		case <-time.After(400 * time.Millisecond):
		}
		_, _, _, asked := video.counts()

		cap.setErr(nil)
		ap.waitState(t, StateSharing)
		if u := nextUnit(t, vw); !u.Key {
			t.Fatal("video after the secure desktop did not begin with a key")
		}
		if _, _, _, now := video.counts(); now <= asked {
			t.Fatal("no keyframe was asked for after the secure desktop")
		}
		if !isOpen(vw.m) {
			t.Fatal("the secure desktop ended the session")
		}
	})
}

func TestLateStopVideoLeavesNewerSessionAlone(t *testing.T) {
	video := &fakeVideo{}
	owner := &videoOwner{}
	older := newMedia(t.Context(), &fakeCapturer{}, video, owner, nil).screen().(session.VideoSource)
	newer := newMedia(t.Context(), &fakeCapturer{}, video, owner, nil).screen().(session.VideoSource)
	if _, _, err := older.StartVideo("h264", 1_000_000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := newer.StartVideo("h264", 1_000_000); err != nil {
		t.Fatal(err)
	}
	_, _, nexts, asks := video.counts()

	// The older session's calls come late, after the newer one started.
	if _, err := older.NextVideo(10 * time.Millisecond); err == nil {
		t.Fatal("an older session took a unit of the newer one's video")
	}
	older.RequestKeyFrame()
	older.SetBitrate(2_000_000)
	older.StopVideo()
	if _, stops, n, a := video.counts(); stops != 0 || n != nexts || a != asks {
		t.Fatalf("the older session reached the encoder: %d stops, %d units, %d keyframe requests", stops, n-nexts, a-asks)
	}
	if u, err := newer.NextVideo(50 * time.Millisecond); err != nil || len(u.Data) == 0 {
		t.Fatalf("the newer session's video: %+v, %v", u, err)
	}
	newer.StopVideo()
	newer.StopVideo()
	if _, stops, _, _ := video.counts(); stops != 1 {
		t.Fatalf("%d stops, want 1", stops)
	}
}

func TestServeEndsWhenContextEndsDuringApproval(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	cap, inj := &fakeCapturer{}, &fakeInjector{}
	r := startHost(t, defaultOptions(peers, ap, cap, inj), nil)
	c := r.dial("viewer", "127.0.0.1")
	ap.nextView(t)
	stopped := time.Now()
	if err := r.stop(); err != nil {
		t.Fatalf("Serve returned %v", err)
	}
	if took := time.Since(stopped); took > 2*time.Second {
		t.Fatalf("Serve took %v to return with a question open", took)
	}
	if d := r.await(t, c); d.err == nil {
		t.Fatal("a viewer was admitted while the host stopped")
	}
	ap.waitState(t, StateEnded)
	if !cap.isClosed() || !inj.isClosed() {
		t.Fatal("Serve returned without closing the devices it was given")
	}
}

func TestCaptureFailureEndsServe(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	cap := &fakeCapturer{}
	r := startHost(t, defaultOptions(peers, ap, cap, &fakeInjector{}), nil)
	vw := r.admit(t, "viewer", "127.0.0.1")
	nextFrame(t, vw)
	broken := errors.New("the screen changed size")
	cap.setErr(broken)
	select {
	case <-vw.m.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("the session went on without pictures")
	}
	select {
	case err := <-r.done:
		r.ended, r.result = true, err
	case <-time.After(5 * time.Second):
		t.Fatal("Serve went on with a capturer that failed")
	}
	if !errors.Is(r.result, broken) {
		t.Fatalf("Serve returned %v, want the capture failure", r.result)
	}
	if !cap.isClosed() {
		t.Fatal("Serve did not close the failed capturer")
	}
}

func TestCanListenTriesTheMeshIPPort(t *testing.T) {
	defer func(old func(string, string) (net.Listener, error)) { listen = old }(listen)
	var address string
	var ln net.Listener
	listen = func(n, a string) (l net.Listener, err error) {
		address = n + " " + a
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
		return ln, err
	}
	if err := CanListen("100.64.0.7"); err != nil || address != "tcp4 100.64.0.7:"+strconv.Itoa(netmap.SessionPort) {
		t.Fatalf("tried %s: %v", address, err)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("the listener is left open: %v", err)
	}
	refused := errors.New("refused")
	listen = func(string, string) (net.Listener, error) { return nil, refused }
	if err := CanListen("100.64.0.7"); !errors.Is(err, refused) {
		t.Errorf("got %v", err)
	}
}

func TestServeListensOnMeshIPPort(t *testing.T) {
	leakCheck(t)
	var mu sync.Mutex
	var network, address string
	defer func(old func(string, string) (net.Listener, error)) { listen = old }(listen)
	listen = func(n, a string) (net.Listener, error) {
		mu.Lock()
		network, address = n, a
		mu.Unlock()
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	peers := newPeers(viewerPeer())
	ap := newApprover(t)
	opts := defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{})
	opts.MeshIP = "100.64.0.7"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "listen", func() bool { mu.Lock(); defer mu.Unlock(); return address != "" })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve returned %v", err)
	}
	if want := net.JoinHostPort("100.64.0.7", fmt.Sprint(netmap.SessionPort)); network != "tcp4" || address != want {
		t.Fatalf("listened on %s %s, want tcp4 %s", network, address, want)
	}

	for _, bad := range []func(*Options){
		func(o *Options) { o.MeshIP = "" },
		func(o *Options) { o.MeshIP = "fd7a::1" },
		func(o *Options) { o.MeshIP = "0.0.0.0" },
		func(o *Options) { o.NodeName = "" },
		func(o *Options) { o.Peers = nil },
		func(o *Options) { o.Capturer = nil },
		func(o *Options) { o.Approver = nil },
	} {
		cap, inj := &fakeCapturer{}, &fakeInjector{}
		o := defaultOptions(peers, ap, cap, inj)
		bad(&o)
		if err := Serve(context.Background(), o); err == nil {
			t.Fatalf("Serve took %+v", o)
		}
		if !inj.isClosed() {
			t.Fatal("Serve refused its options without closing the injector it was given")
		}
	}
}
