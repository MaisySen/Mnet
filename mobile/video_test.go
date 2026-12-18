package mobile

import (
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

func TestParseAppUnit(t *testing.T) {
	u, err := parseAppUnit([]byte{1, 1, 0, 0, 0, 1, 0x65})
	if err != nil || !u.Key || len(u.Data) != 5 || u.Still != nil {
		t.Fatalf("key video: %+v %v", u, err)
	}
	u, err = parseAppUnit([]byte{1, 0, 9})
	if err != nil || u.Key || len(u.Data) != 1 {
		t.Fatalf("delta video: %+v %v", u, err)
	}
	u, err = parseAppUnit([]byte{2, 0, 0xff, 0xd8})
	if err != nil || len(u.Still) != 2 || u.Data != nil {
		t.Fatalf("still: %+v %v", u, err)
	}
	for _, empty := range [][]byte{nil, {}} {
		u, err = parseAppUnit(empty)
		if err != nil || u.Data != nil || u.Still != nil || u.Key {
			t.Fatalf("empty: %+v %v", u, err)
		}
	}
	for _, bad := range [][]byte{{3, 0, 1}, {1}, {1, 0}, {2, 0}, {0, 0, 1}} {
		if _, err := parseAppUnit(bad); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

type videoHostFake struct {
	ownerCallbacks
	start  string
	unit   []byte
	waitMs int
}

func (f *videoHostFake) StartVideo(codec string, bitrate int) string { return f.start }
func (f *videoHostFake) NextVideo(waitMs int) []byte                 { f.waitMs = waitMs; return f.unit }

func TestAppCapturerStartVideoParsesSize(t *testing.T) {
	ok := func(s string) (int, int, error) {
		return (&appCapturer{cb: &videoHostFake{start: s}}).StartVideo("h264", 1000)
	}
	if w, h, err := ok("720x1600"); err != nil || w != 720 || h != 1600 {
		t.Fatalf("720x1600: %d %d %v", w, h, err)
	}
	for _, bad := range []string{"", "x", "0x10", "abcx1", "10x0", " 10x10", "+10x10", "10x-1", "10x10x1", "9000x10", "8192x8192"} {
		if _, _, err := ok(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	f := &videoHostFake{unit: []byte{1, 1, 7}}
	u, err := (&appCapturer{cb: f}).NextVideo(250 * time.Millisecond)
	if err != nil || !u.Key || f.waitMs != 250 {
		t.Fatalf("NextVideo: %+v %v wait %d", u, err, f.waitMs)
	}
	f.unit = []byte{9}
	if _, err := (&appCapturer{cb: f}).NextVideo(time.Millisecond); err == nil {
		t.Fatal("malformed unit accepted")
	}
}

type codecViewer struct {
	viewerChecks
	codecs string
}

func (c *codecViewer) VideoCodecs() string  { return c.codecs }
func (c *codecViewer) OnVideo([]byte, bool) {}

func TestViewerHelloListsAppCodecs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{{"h264", []string{"h264"}}, {" H264, ,vp9 ", []string{"h264", "vp9"}}, {"", nil}} {
		a, b := net.Pipe()
		var mu sync.Mutex
		var got []string
		done := make(chan struct{})
		go func() {
			defer close(done)
			m, err := session.Accept(b, "host", func(h session.Hello, _ net.Addr) (bool, string) {
				mu.Lock()
				got = h.Codecs
				mu.Unlock()
				return true, ""
			})
			if err == nil {
				defer m.Close()
				time.Sleep(50 * time.Millisecond)
			}
		}()
		n := &Node{}
		v, err := n.connectVerifiedSession(a, "viewer", &codecViewer{codecs: tc.in}, 5*time.Second,
			func(session.HelloReply, net.Addr) error { return nil }, nil, session.Hello{})
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		<-done
		v.Close()
		mu.Lock()
		same := reflect.DeepEqual(got, tc.want)
		mu.Unlock()
		if !same {
			t.Fatalf("%q: codecs %v, want %v", tc.in, got, tc.want)
		}
	}
}

type videoCountViewer struct {
	codecViewer
	n int
}

func (c *videoCountViewer) OnVideo([]byte, bool) { c.n++ }

func TestAuthorizedViewerVideoNeedsAccess(t *testing.T) {
	var current atomic.Bool
	current.Store(true)
	access := &activeSessionAccess{current: current.Load}
	cb := &videoCountViewer{}
	g := &authorizedViewerCallbacks{ViewerCallbacks: cb, access: access}
	g.OnVideo([]byte{1}, true)
	if cb.n != 1 {
		t.Fatalf("allowed video dropped: %d", cb.n)
	}
	current.Store(false)
	g.OnVideo([]byte{1}, true)
	if cb.n != 1 {
		t.Fatal("video forwarded after access denied")
	}
}

type guardVideoApp struct {
	ownerCallbacks
	mu        sync.Mutex
	starts    int
	stops     int
	keyReqs   int
	units     [][]byte
	inCall    chan struct{}
	releaseIn chan struct{}
}

func (a *guardVideoApp) StartVideo(string, int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.starts++
	return "16x16"
}
func (a *guardVideoApp) StopVideo() { a.mu.Lock(); a.stops++; a.mu.Unlock() }
func (a *guardVideoApp) RequestKeyFrame() {
	a.mu.Lock()
	a.keyReqs++
	a.mu.Unlock()
}
func (a *guardVideoApp) NextVideo(int) []byte {
	if a.inCall != nil {
		close(a.inCall)
		<-a.releaseIn
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.units) == 0 {
		return nil
	}
	u := a.units[0]
	a.units = a.units[1:]
	return u
}

func TestHostVideoNeedsAccess(t *testing.T) {
	var current atomic.Bool
	current.Store(true)
	access := &activeSessionAccess{current: current.Load}
	app := &guardVideoApp{units: [][]byte{{1, 1, 5}}}
	g := &authorizedHostCallbacks{HostCallbacks: app, access: access}
	if g.StartVideo("h264", 1) != "16x16" {
		t.Fatal("allowed start refused")
	}
	if _, err := parseAppUnit(g.NextVideo(10)); err != nil {
		t.Fatal(err)
	}
	// A call that outlives revocation must not deliver its unit.
	app.units = [][]byte{{1, 1, 6}}
	app.inCall, app.releaseIn = make(chan struct{}), make(chan struct{})
	done := make(chan []byte, 1)
	go func() { done <- g.NextVideo(10) }()
	<-app.inCall
	current.Store(false)
	close(app.releaseIn)
	if _, err := parseAppUnit(<-done); err == nil {
		t.Fatal("unit escaped after revocation")
	}
	app.mu.Lock()
	app.starts = 0
	app.mu.Unlock()
	if g.StartVideo("h264", 1) != "" || app.starts != 0 {
		t.Fatal("start reached the app after revocation")
	}
	if _, err := parseAppUnit(g.NextVideo(10)); err == nil {
		t.Fatal("next after revocation accepted")
	}
	g.StopVideo()
	if app.stops != 1 {
		t.Fatal("stop did not reach the app")
	}
}

func TestHostVideoPausedSendsNothingThenKeyframe(t *testing.T) {
	var current atomic.Bool
	current.Store(true)
	access := &activeSessionAccess{current: current.Load}
	app := &guardVideoApp{}
	s := &hostedSession{}
	c := &hostConn{session: s}
	s.live = c
	g := &authorizedHostCallbacks{HostCallbacks: app, access: access, conn: c}
	c.paused.Store(true)
	app.units = [][]byte{{1, 1, 1}}
	if u := g.NextVideo(10); u != nil || len(app.units) != 1 {
		t.Fatalf("paused sent %v", u)
	}
	c.paused.Store(false)
	app.units = [][]byte{{1, 0, 2}, {1, 1, 3}, {1, 0, 4}, {2, 0, 0xff, 0xd8}}
	if u := g.NextVideo(10); u != nil {
		t.Fatalf("delta after pause passed: %v", u)
	}
	if app.keyReqs != 1 {
		t.Fatalf("keyframe asked %d times", app.keyReqs)
	}
	if u := g.NextVideo(10); len(u) != 3 || u[1] != 1 {
		t.Fatalf("key unit not passed: %v", u)
	}
	if u := g.NextVideo(10); len(u) != 3 || u[1] != 0 {
		t.Fatalf("delta after key dropped: %v", u)
	}
	if u := g.NextVideo(10); len(u) != 4 || u[0] != 2 {
		t.Fatalf("still dropped: %v", u)
	}
	if app.keyReqs != 1 {
		t.Fatalf("keyframe asked %d times", app.keyReqs)
	}
}

// keyVideoSource is a screen that makes a unit every 20 ms and counts the
// keyframes asked of it.
type keyVideoSource struct {
	asks atomic.Int32
	stop chan struct{}
	once sync.Once
}

func (k *keyVideoSource) Capture() ([]byte, bool, error) { return nil, false, nil }
func (k *keyVideoSource) Geometry() (int, int)           { return 64, 64 }
func (k *keyVideoSource) StartVideo(string, int) (int, int, error) {
	return 64, 64, nil
}
func (k *keyVideoSource) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	select {
	case <-k.stop:
		return session.VideoUnit{}, net.ErrClosed
	case <-time.After(20 * time.Millisecond):
	}
	return session.VideoUnit{Data: []byte{0, 0, 0, 1, 0x65}, Key: true}, nil
}
func (k *keyVideoSource) SetBitrate(int)   {}
func (k *keyVideoSource) RequestKeyFrame() { k.asks.Add(1) }
func (k *keyVideoSource) StopVideo()       { k.once.Do(func() { close(k.stop) }) }

func TestSessionViewerRequestKeyFrameReachesTheSession(t *testing.T) {
	src := &keyVideoSource{stop: make(chan struct{})}
	a, b := net.Pipe()
	hosted := make(chan *session.Host, 1)
	go func() {
		m, err := session.Accept(b, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- session.ServeHostWithOptions(m, src, nil, 30, session.HostOptions{})
	}()
	m, _, err := session.DialHello(a, "viewer", nil, session.Hello{Codecs: []string{"h264"}})
	if err != nil {
		t.Fatal(err)
	}
	units := make(chan struct{}, 1)
	pv := session.ConnectViewerWithOptions(m, session.ViewerOptions{OnVideo: func(session.ScreenFrame) {
		select {
		case units <- struct{}{}:
		default:
		}
	}})
	h := <-hosted
	if h == nil {
		t.Fatal("host did not start")
	}
	t.Cleanup(func() { h.Stop(); m.Close() })
	var current atomic.Bool
	current.Store(true)
	v := &SessionViewer{viewer: pv, mux: m, access: &activeSessionAccess{current: current.Load}}
	select {
	case <-units:
	case <-time.After(5 * time.Second):
		t.Fatal("no video")
	}
	if err := v.RequestKeyFrame(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); src.asks.Load() == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if n := src.asks.Load(); n != 1 {
		t.Fatalf("source asked %d times, want 1", n)
	}
	current.Store(false)
	if err := v.RequestKeyFrame(); err == nil {
		t.Fatal("request sent after access denied")
	}
	current.Store(true)
	v.closing.Store(true)
	if err := v.RequestKeyFrame(); err == nil {
		t.Fatal("request sent after close")
	}
}
