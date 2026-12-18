package mobile

import (
	"fmt"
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
	nexts     int
	rates     int
	events    []string // start, stop, in the order they reached the app
	size      string   // what StartVideo answers; "" for 16x16
	refuse    bool     // StartVideo answers ""
	units     [][]byte
	inCall    chan struct{}
	releaseIn chan struct{}
	// stopIn, when set, is closed by the next StopVideo, which then waits for
	// stopRelease before it counts.
	stopIn, stopRelease chan struct{}
}

func (a *guardVideoApp) StartVideo(string, int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.starts++
	a.events = append(a.events, "start")
	switch {
	case a.refuse:
		return ""
	case a.size != "":
		return a.size
	}
	return "16x16"
}
func (a *guardVideoApp) StopVideo() {
	a.mu.Lock()
	in := a.stopIn
	a.stopIn = nil
	a.mu.Unlock()
	if in != nil {
		close(in)
		<-a.stopRelease
	}
	a.mu.Lock()
	a.stops++
	a.events = append(a.events, "stop")
	a.mu.Unlock()
}
func (a *guardVideoApp) RequestKeyFrame() {
	a.mu.Lock()
	a.keyReqs++
	a.mu.Unlock()
}
func (a *guardVideoApp) SetVideoBitrate(int) { a.mu.Lock(); a.rates++; a.mu.Unlock() }
func (a *guardVideoApp) NextVideo(int) []byte {
	if a.inCall != nil {
		close(a.inCall)
		<-a.releaseIn
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nexts++
	if len(a.units) == 0 {
		return nil
	}
	u := a.units[0]
	a.units = a.units[1:]
	return u
}

// counts reads the app's tallies under its lock.
func (a *guardVideoApp) counts() (starts, stops, keyReqs, nexts, rates int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.starts, a.stops, a.keyReqs, a.nexts, a.rates
}

func (a *guardVideoApp) give(units ...[]byte) {
	a.mu.Lock()
	a.units = append(a.units, units...)
	a.mu.Unlock()
}

func everyoneAllowed() *activeSessionAccess {
	return &activeSessionAccess{current: func() bool { return true }}
}

// hostedVideo is a guard for one connection of a session, as connect makes it.
func hostedVideo(app HostCallbacks, run *videoOwner) (*authorizedHostCallbacks, *hostConn) {
	s := &hostedSession{}
	c := &hostConn{session: s}
	s.live = c
	return &authorizedHostCallbacks{HostCallbacks: app, access: everyoneAllowed(), conn: c, video: run}, c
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
	// The delta before the keyframe is dropped and the keyframe comes in the
	// same call: one dropped unit does not cost the engine a wait.
	if u := g.NextVideo(1000); len(u) != 3 || u[1] != 1 || u[2] != 3 {
		t.Fatalf("after the pause %v, want the keyframe", u)
	}
	if app.keyReqs != 1 {
		t.Fatalf("keyframe asked %d times", app.keyReqs)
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

// A paused viewer asks nothing of the encoder, and the engine's loop must not
// spin on it either: each call waits out its time, and ends early when the
// viewer is back.
func TestHostVideoPausedWaitsInsteadOfSpinning(t *testing.T) {
	app := &guardVideoApp{}
	g, c := hostedVideo(app, nil)
	c.paused.Store(true)
	calls := 0
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); calls++ {
		if u := g.NextVideo(50); u != nil {
			t.Fatalf("paused sent %v", u)
		}
	}
	if calls > 8 {
		t.Fatalf("%d calls in 300 ms while paused, want about 6", calls)
	}
	if _, _, _, nexts, _ := app.counts(); nexts != 0 {
		t.Fatalf("the encoder was asked %d times while paused", nexts)
	}
	took := make(chan time.Duration, 1)
	go func() {
		began := time.Now()
		g.NextVideo(5000)
		took <- time.Since(began)
	}()
	time.Sleep(50 * time.Millisecond)
	c.paused.Store(false)
	select {
	case d := <-took:
		if d > time.Second {
			t.Fatalf("the viewer came back and the wait went on for %v", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the viewer came back and the wait went on")
	}
}

// The app has one encoder, and a start releases whatever ran before it. So
// once a newer connection has started video, an older one's late calls (its
// StopVideo above all, which would release the newer encoder and end that
// screen) never reach the app.
func TestOnlyTheNewestConnectionReachesTheEncoder(t *testing.T) {
	app := &guardVideoApp{}
	run := &videoOwner{}
	older, _ := hostedVideo(app, run)
	newer, _ := hostedVideo(app, run)
	if older.StartVideo("h264", 1) != "16x16" {
		t.Fatal("start refused")
	}
	app.give([]byte{1, 1, 5})
	if _, err := parseAppUnit(older.NextVideo(10)); err != nil {
		t.Fatal(err)
	}
	if newer.StartVideo("h264", 1) != "16x16" {
		t.Fatal("the newer start refused")
	}
	app.give([]byte{1, 1, 6})
	_, _, keys, nexts, rates := app.counts()
	older.SetVideoBitrate(1)
	older.RequestKeyFrame()
	if _, err := parseAppUnit(older.NextVideo(10)); err == nil {
		t.Fatal("the older connection's screen went on after a newer one took the encoder")
	}
	older.StopVideo()
	if _, stops, k, n, r := app.counts(); stops != 0 || k != keys || n != nexts || r != rates {
		t.Fatalf("an older connection reached the newer encoder: %d stops, %d keyframes, %d units, %d bitrates", stops, k-keys, n-nexts, r-rates)
	}
	if u, err := parseAppUnit(newer.NextVideo(10)); err != nil || !u.Key {
		t.Fatalf("the newer connection lost its unit: %+v %v", u, err)
	}
	newer.SetVideoBitrate(1)
	newer.RequestKeyFrame()
	newer.StopVideo()
	newer.StopVideo()
	if _, stops, k, _, r := app.counts(); stops != 1 || k != keys+1 || r != rates+1 {
		t.Fatalf("the newest connection: %d stops, %d keyframes, %d bitrates", stops, k-keys, r-rates)
	}
	// A start that fails leaves nobody's encoder running: nothing after it reaches the app.
	app.refuse = true
	third, _ := hostedVideo(app, run)
	if third.StartVideo("h264", 1) != "" {
		t.Fatal("a refused start answered a size")
	}
	newer.StopVideo()
	third.StopVideo()
	if _, stops, _, _, _ := app.counts(); stops != 1 {
		t.Fatalf("%d stops after a refused start, want still 1", stops)
	}
}

// The owner check and the call are one step: a stop already in the app ends
// before a newer start reaches it, so the stop never lands on the new encoder.
func TestALateStopNeverLandsOnANewerStart(t *testing.T) {
	stopIn := make(chan struct{})
	app := &guardVideoApp{stopIn: stopIn, stopRelease: make(chan struct{})}
	run := &videoOwner{}
	older, _ := hostedVideo(app, run)
	newer, _ := hostedVideo(app, run)
	older.StartVideo("h264", 1)
	go older.StopVideo()
	<-stopIn
	started := make(chan string, 1)
	go func() { started <- newer.StartVideo("h264", 1) }()
	select {
	case <-started:
		t.Fatal("a start reached the app while a stop was still in it")
	case <-time.After(100 * time.Millisecond):
	}
	close(app.stopRelease)
	if size := <-started; size != "16x16" {
		t.Fatalf("the newer start answered %q", size)
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	if got := fmt.Sprint(app.events); got != "[start stop start]" {
		t.Fatalf("the app saw %s", got)
	}
}

// An encoder the app started at a size nobody can use is released at once,
// through the same owner rule; one that did not start is not stopped.
func TestAnEncoderStartedAtAnUnusableSizeIsStopped(t *testing.T) {
	app := &guardVideoApp{size: "9000x16"}
	g, _ := hostedVideo(app, &videoOwner{})
	if _, _, err := (&appCapturer{cb: g}).StartVideo("h264", 1); err == nil {
		t.Fatal("an unusable size accepted")
	}
	if _, stops, _, _, _ := app.counts(); stops != 1 {
		t.Fatalf("the encoder was stopped %d times, want 1", stops)
	}
	app.refuse = true
	if _, _, err := (&appCapturer{cb: g}).StartVideo("h264", 1); err == nil {
		t.Fatal("a refused start accepted")
	}
	if _, stops, _, _, _ := app.counts(); stops != 1 {
		t.Fatalf("an encoder that never started was stopped: %d stops", stops)
	}
}

// An encoder that starts and makes no keyframe within videoFirstKey ends the
// screen, and the session's later connections get pictures. A keyframe made at
// once is enough however long the link takes to carry it, and so is a still
// (the screen is off, so video waits); the viewer's time away does not count.
func TestHostVideoWithoutAFirstKeyframeEndsTheScreen(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	// run calls NextVideo as the engine does, until the screen ends or for up to
	// d, and says when it ended (0: it did not).
	run := func(g *authorizedHostCallbacks, d time.Duration) time.Duration {
		began := time.Now()
		for time.Since(began) < d {
			if _, err := parseAppUnit(g.NextVideo(20)); err != nil {
				return time.Since(began)
			}
			time.Sleep(10 * time.Millisecond)
		}
		return 0
	}
	t.Run("nothing comes", func(t *testing.T) {
		t.Parallel()
		app := &guardVideoApp{}
		g, c := hostedVideo(app, &videoOwner{})
		g.StartVideo("h264", 1)
		app.give([]byte{1, 0, 1}, []byte{1, 0, 2}) // deltas are no start
		ended := run(g, videoFirstKey+2*time.Second)
		if ended == 0 || ended < videoFirstKey-50*time.Millisecond {
			t.Fatalf("the screen ended after %v, want after %v", ended, videoFirstKey)
		}
		if !c.session.noVideo.Load() {
			t.Fatal("the session was not marked for pictures")
		}
		if c.broken.Load() {
			t.Fatal("the connection was marked broken: its viewer could not come back")
		}
	})
	t.Run("a keyframe at once", func(t *testing.T) {
		t.Parallel()
		app := &guardVideoApp{}
		g, c := hostedVideo(app, &videoOwner{})
		g.StartVideo("h264", 1)
		app.give([]byte{1, 1, 1})
		if ended := run(g, videoFirstKey+time.Second); ended != 0 || c.session.noVideo.Load() {
			t.Fatalf("a keyframe made at once, then a quiet screen, ended it after %v", ended)
		}
	})
	t.Run("a still at once", func(t *testing.T) {
		t.Parallel()
		app := &guardVideoApp{}
		g, c := hostedVideo(app, &videoOwner{})
		g.StartVideo("h264", 1)
		app.give([]byte{2, 0, 0xff, 0xd8})
		if ended := run(g, videoFirstKey+time.Second); ended != 0 || c.session.noVideo.Load() {
			t.Fatalf("the screen-off notice, then nothing, ended it after %v", ended)
		}
	})
	t.Run("time away does not count", func(t *testing.T) {
		t.Parallel()
		app := &guardVideoApp{}
		g, c := hostedVideo(app, &videoOwner{})
		g.StartVideo("h264", 1)
		c.paused.Store(true)
		if ended := run(g, videoFirstKey+500*time.Millisecond); ended != 0 {
			t.Fatalf("the screen ended after %v while its viewer was away", ended)
		}
		c.paused.Store(false)
		back := time.Now()
		ended := run(g, videoFirstKey+2*time.Second)
		if ended == 0 || ended < videoFirstKey-50*time.Millisecond {
			t.Fatalf("after the viewer came back the screen ended after %v, want after %v", ended, videoFirstKey)
		}
		if took := time.Since(back); took > videoFirstKey+time.Second {
			t.Fatalf("ended %v after the viewer came back", took)
		}
		if !c.session.noVideo.Load() {
			t.Fatal("the session was not marked for pictures")
		}
	})
}
