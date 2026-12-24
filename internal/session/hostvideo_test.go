package session

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeVideo is a phone's encoder for tests. It makes a keyframe, then a unit
// every frame, each carrying its own number and when it was made, and sized
// by the bitrate it was last given (2 KB at the start rate, keyframes twice
// that). It makes no goroutine: units come from the time since the last one.
// It is also a Capturer, so a host that falls back to pictures uses the same
// object.
type fakeVideo struct {
	img           []byte
	width, height int  // what StartVideo returns
	failStart     bool // StartVideo fails
	keyOnAsk      bool // no keyframe until one is asked for
	failAfter     int  // NextVideo fails once this many units were made; 0 never
	stillAt       int  // unit number that is a still JPEG instead of video; 0 none
	firstKeyBytes int  // size of the first keyframe; 0 sizes it as the others
	keyBytes      int  // size of later keyframes; 0 follows the bitrate
	bigAt         int  // unit number made too large for any frame; 0 none
	ignoreAsks    int  // this many RequestKeyFrame calls make no keyframe
	keyEvery      int  // every this many units is a keyframe, as an encoder's interval makes; 0 none
	// strict, when set, fails its test on any call after StopVideo and on a
	// StopVideo that comes while NextVideo runs.
	strict *testing.T
	// onStop, when set, is called at the beginning of StopVideo.
	onStop func()

	mu        sync.Mutex
	stop      chan struct{}
	bitrate   int
	bitrates  []int       // StartVideo's, then each SetBitrate
	bitrateAt []time.Time // when each of bitrates was given
	askAt     []time.Time // when each RequestKeyFrame came
	inNext    int
	started   int
	stops     int
	keyAsks   int
	captures  int
	calls     int
	made      int
	wantKey   bool
	next      time.Time
}

const (
	fakeVideoFPS       = 30
	fakeVideoUnitBytes = 2048
)

var errFakeVideoStopped = errors.New("fake video: stopped")

func newFakeVideo(t *testing.T) *fakeVideo {
	return &fakeVideo{img: fixtureJPEG(t, 0), width: 720, height: 1280, stop: make(chan struct{})}
}

func (f *fakeVideo) Capture() ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.captures++
	return f.img, true, nil
}

func (f *fakeVideo) Geometry() (int, int) { return 320, 240 }

func (f *fakeVideo) StartVideo(codec string, bitrate int) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	if f.failStart || codec != "h264" {
		return 0, 0, errors.New("fake video: no encoder")
	}
	f.bitrate = bitrate
	f.bitrates = append(f.bitrates, bitrate)
	f.bitrateAt = append(f.bitrateAt, time.Now())
	return f.width, f.height, nil
}

// afterStop fails a strict fake's test when the host calls it after StopVideo.
// It is called with f.mu held.
func (f *fakeVideo) afterStop(call string) {
	if f.strict != nil && f.stops > 0 {
		f.strict.Errorf("%s after StopVideo", call)
	}
}

func (f *fakeVideo) NextVideo(wait time.Duration) (VideoUnit, error) {
	f.mu.Lock()
	f.afterStop("NextVideo")
	f.inNext++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inNext--
		f.mu.Unlock()
	}()
	return f.nextUnit(wait)
}

func (f *fakeVideo) nextUnit(wait time.Duration) (VideoUnit, error) {
	f.mu.Lock()
	f.calls++
	if f.stops > 0 {
		f.mu.Unlock()
		return VideoUnit{}, errFakeVideoStopped
	}
	if f.failAfter > 0 && f.made >= f.failAfter {
		f.mu.Unlock()
		return VideoUnit{}, errors.New("fake video: encoder failed")
	}
	now := time.Now()
	if f.next.IsZero() {
		f.next = now
	}
	due := f.next.Sub(now)
	f.mu.Unlock()
	if due > 0 {
		sleep := due
		if sleep > wait {
			sleep = wait
		}
		timer := time.NewTimer(sleep)
		select {
		case <-f.stop:
			timer.Stop()
			return VideoUnit{}, errFakeVideoStopped
		case <-timer.C:
		}
		if due > wait {
			return VideoUnit{}, nil
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stops > 0 {
		return VideoUnit{}, errFakeVideoStopped
	}
	now = time.Now()
	// An encoder nobody reads does not pile up units for later.
	if f.next = f.next.Add(time.Second / fakeVideoFPS); f.next.Before(now) {
		f.next = now
	}
	f.made++
	if f.made == f.stillAt {
		return VideoUnit{Still: f.img}, nil
	}
	key := f.wantKey || (f.made == 1 && !f.keyOnAsk) || (f.keyEvery > 0 && f.made%f.keyEvery == 0)
	f.wantKey = false
	size := int(int64(fakeVideoUnitBytes) * int64(f.bitrate) / videoStartBitrate)
	if key {
		size *= 2
	}
	if size < 32 {
		size = 32
	}
	switch {
	case f.made == f.bigAt:
		size = maxPayload
	case key && f.made == 1 && f.firstKeyBytes > 0:
		size = f.firstKeyBytes
	case key && f.made > 1 && f.keyBytes > 0:
		size = f.keyBytes
	}
	data := make([]byte, size)
	copy(data, []byte{0, 0, 0, 1, 0x41})
	if key {
		data[4] = 0x65
	}
	binary.BigEndian.PutUint32(data[5:9], uint32(f.made))
	binary.BigEndian.PutUint64(data[9:17], uint64(now.UnixNano()))
	return VideoUnit{Data: data, Key: key}, nil
}

func (f *fakeVideo) SetBitrate(bitrate int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.afterStop("SetBitrate")
	f.bitrate = bitrate
	f.bitrates = append(f.bitrates, bitrate)
	f.bitrateAt = append(f.bitrateAt, time.Now())
}

func (f *fakeVideo) RequestKeyFrame() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.afterStop("RequestKeyFrame")
	f.keyAsks++
	f.askAt = append(f.askAt, time.Now())
	if f.keyAsks > f.ignoreAsks {
		f.wantKey = true
	}
}

func (f *fakeVideo) StopVideo() {
	if f.onStop != nil {
		f.onStop()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.afterStop("StopVideo")
	if f.strict != nil && f.inNext > 0 {
		f.strict.Error("StopVideo while NextVideo runs")
	}
	if f.stops++; f.stops == 1 {
		close(f.stop)
	}
}

type fakeVideoCounts struct {
	started, stops, keyAsks, captures, calls, made int
	bitrates                                       []int
	bitrateAt, askAt                               []time.Time
}

func (f *fakeVideo) counts() fakeVideoCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeVideoCounts{f.started, f.stops, f.keyAsks, f.captures, f.calls, f.made,
		append([]int(nil), f.bitrates...), append([]time.Time(nil), f.bitrateAt...), append([]time.Time(nil), f.askAt...)}
}

// fakeUnit reads back the number and making time fakeVideo put in a unit.
func fakeUnit(data []byte) (n uint32, made time.Time, ok bool) {
	if len(data) < 17 || !bytes.Equal(data[:4], []byte{0, 0, 0, 1}) {
		return 0, time.Time{}, false
	}
	return binary.BigEndian.Uint32(data[5:9]), time.Unix(0, int64(binary.BigEndian.Uint64(data[9:17]))), true
}

type videoSession struct {
	host   *Host
	viewer *Viewer
	mux    *Mux // the viewer's
}

// startVideoSession joins a host serving src to a viewer whose hello lists
// codecs. Cleanup stops both.
func startVideoSession(t *testing.T, hostConn, viewerConn net.Conn, src Capturer, opts HostOptions, codecs []string, vo ViewerOptions) videoSession {
	t.Helper()
	hosted := make(chan *Host, 1)
	go func() {
		m, err := Accept(hostConn, "phone", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- ServeHostWithOptions(m, src, nil, fakeVideoFPS, opts)
	}()
	m, _, err := DialHello(viewerConn, "viewer", nil, Hello{Codecs: codecs})
	if err != nil {
		t.Fatal(err)
	}
	v := ConnectViewerWithOptions(m, vo)
	h := <-hosted
	if h == nil {
		m.Close()
		t.Fatal("host did not start")
	}
	t.Cleanup(func() {
		h.Stop()
		m.Close()
	})
	return videoSession{host: h, viewer: v, mux: m}
}

func waitGeometry(t *testing.T, v *Viewer) ScreenOpen {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if g := v.Geometry(); g != nil {
			return *g
		}
	}
	t.Fatal("the screen never opened")
	return ScreenOpen{}
}

func nextFrame(t *testing.T, ch chan ScreenFrame, what string) ScreenFrame {
	t.Helper()
	select {
	case fr := <-ch:
		return fr
	case <-time.After(5 * time.Second):
		t.Fatalf("no %s", what)
		return ScreenFrame{}
	}
}

// sink returns a callback that keeps what it is given, without blocking.
func sink(n int) (chan ScreenFrame, func(ScreenFrame)) {
	ch := make(chan ScreenFrame, n)
	return ch, func(fr ScreenFrame) {
		select {
		case ch <- fr:
		default:
		}
	}
}

// stoppedFor checks that a stopped host no longer asks its source for units.
func stoppedFor(t *testing.T, src *fakeVideo) {
	t.Helper()
	calls := src.counts().calls
	time.Sleep(150 * time.Millisecond)
	if after := src.counts().calls; after != calls {
		t.Fatalf("the host asked for %d units after Stop", after-calls)
	}
}

func TestVideoNegotiatedForAViewerThatOffersIt(t *testing.T) {
	src := newFakeVideo(t)
	units, onVideo := sink(64)
	var pictures atomic.Int32
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{
		OnVideo: onVideo,
		OnFrame: func(ScreenFrame) { pictures.Add(1) },
	})
	g := waitGeometry(t, s.viewer)
	if g.Codec != "h264" || g.Width != 720 || g.Height != 1280 || !g.V2 || g.Deltas || g.FPS != fakeVideoFPS {
		t.Fatalf("geometry %+v, want h264 720x1280 version 2 at %d", g, fakeVideoFPS)
	}
	last := uint32(0)
	for i := 0; i < 10; i++ {
		fr := nextFrame(t, units, "video unit")
		if i == 0 && (!fr.Key || fr.Seq != 1) {
			t.Fatalf("first unit seq %d key %v, want a keyframe at 1", fr.Seq, fr.Key)
		}
		if fr.Seq <= last {
			t.Fatalf("seq %d after %d", fr.Seq, last)
		}
		last = fr.Seq
		if _, _, ok := fakeUnit(fr.Video); !ok {
			t.Fatalf("unit %d changed on the way", fr.Seq)
		}
	}
	c := src.counts()
	if c.started != 1 || len(c.bitrates) == 0 || c.bitrates[0] != videoStartBitrate {
		t.Fatalf("started %d times at %v, want once at %d", c.started, c.bitrates, videoStartBitrate)
	}
	if c.captures != 0 || pictures.Load() != 0 {
		t.Fatalf("%d pictures captured and %d shown alongside video", c.captures, pictures.Load())
	}
	s.host.Stop()
	if c := src.counts(); c.stops != 1 {
		t.Fatalf("StopVideo called %d times, want 1", c.stops)
	}
	stoppedFor(t, src)
}

// A viewer that cannot decode asks for a keyframe: it reaches the source, and
// a second request close behind the first is held until the gap has passed,
// not lost.
func TestVideoViewerKeyRequestReachesSource(t *testing.T) {
	src := newFakeVideo(t)
	units, onVideo := sink(64)
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
	nextFrame(t, units, "video unit")
	waitAsks := func(want int, what string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if src.counts().keyAsks >= want {
				break
			}
		}
		if got := src.counts().keyAsks; got != want {
			t.Fatalf("%s: source asked %d times, want %d", what, got, want)
		}
	}
	if err := s.viewer.RequestKeyFrame(); err != nil {
		t.Fatal(err)
	}
	waitAsks(1, "first request")
	time.Sleep(100 * time.Millisecond)
	if err := s.viewer.RequestKeyFrame(); err != nil {
		t.Fatal(err)
	}
	waitAsks(2, "the held request")
	c := src.counts()
	if gap := c.askAt[1].Sub(c.askAt[0]); gap < 450*time.Millisecond {
		t.Fatalf("the held request reached the source %v after the first, want at least 500 ms", gap)
	}
	time.Sleep(900 * time.Millisecond)
	if got := src.counts().keyAsks; got != 2 {
		t.Fatalf("one held request made %d asks", got)
	}
	if err := s.viewer.RequestKeyFrame(); err != nil {
		t.Fatal(err)
	}
	waitAsks(3, "request after the quiet period")
}

// A host that sends pictures reads the request as noise and carries on, and
// the viewer says it has no video to ask for.
func TestKeyRequestIgnoredByJPEGHost(t *testing.T) {
	src := newFakeVideo(t)
	frames, onFrame := sink(64)
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, nil, ViewerOptions{OnFrame: onFrame})
	nextFrame(t, frames, "picture")
	if err := s.viewer.RequestKeyFrame(); err == nil {
		t.Fatal("a picture screen accepted a keyframe request")
	}
	// Send the byte itself on a version 2 ack channel, as a viewer that
	// believed it had video would.
	st, err := s.mux.open(PriInteractive, screenAckOpen{Kind: screenAckKind}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.release()
	for i := 0; i < 3; i++ {
		if err := s.mux.sendWithWait(st.ID, msgData, PriInteractive, encodeScreenKeyRequest(), false); err != nil {
			t.Fatal(err)
		}
	}
	for len(frames) > 0 {
		<-frames
	}
	nextFrame(t, frames, "picture after the request")
	if c := src.counts(); c.keyAsks != 0 {
		t.Fatalf("a picture host asked its source for %d keyframes", c.keyAsks)
	}
}

func TestVideoNotOfferedGetsJPEG(t *testing.T) {
	for _, tc := range []struct {
		name   string
		codecs []string
		opts   HostOptions
		v2     bool
	}{
		{"viewer lists no codec", nil, HostOptions{}, true},
		{"viewer lists another codec", []string{"vp8"}, HostOptions{}, true},
		{"host asks for no video", []string{"h264"}, HostOptions{NoVideo: true}, true},
		{"older screen", []string{"h264"}, HostOptions{LegacyScreen: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := newFakeVideo(t)
			frames, onFrame := sink(8)
			var units atomic.Int32
			hostConn, viewerConn := net.Pipe()
			s := startVideoSession(t, hostConn, viewerConn, src, tc.opts, tc.codecs, ViewerOptions{
				OnFrame: onFrame,
				OnVideo: func(ScreenFrame) { units.Add(1) },
			})
			fr := nextFrame(t, frames, "picture")
			if !fr.Full || !bytes.Equal(fr.Image, src.img) {
				t.Fatalf("picture %+v is not the capturer's JPEG", fr.Seq)
			}
			if g := waitGeometry(t, s.viewer); g.Codec != "jpeg" || g.Width != 320 || g.Height != 240 || g.V2 != tc.v2 {
				t.Fatalf("geometry %+v, want jpeg 320x240", g)
			}
			s.host.Stop()
			if c := src.counts(); c.started != 0 || c.stops != 0 || units.Load() != 0 {
				t.Fatalf("StartVideo %d, StopVideo %d, units %d: want none", c.started, c.stops, units.Load())
			}
		})
	}
}

func TestVideoFallsBackToJPEGWhenEncoderFails(t *testing.T) {
	src := newFakeVideo(t)
	src.failStart = true
	frames, onFrame := sink(8)
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnFrame: onFrame, OnVideo: func(ScreenFrame) {}})
	for i := 0; i < 3; i++ {
		if fr := nextFrame(t, frames, "picture"); !fr.Full || !bytes.Equal(fr.Image, src.img) {
			t.Fatal("picture is not the capturer's JPEG")
		}
	}
	if g := waitGeometry(t, s.viewer); g.Codec != "jpeg" || g.Width != 320 || g.Height != 240 || !g.V2 {
		t.Fatalf("geometry %+v, want jpeg 320x240 version 2", g)
	}
	s.host.Stop()
	c := src.counts()
	if c.started != 1 || c.captures < 3 {
		t.Fatalf("StartVideo %d times, %d captures", c.started, c.captures)
	}
	if c.stops != 0 {
		t.Fatalf("StopVideo called %d times for an encoder that never started", c.stops)
	}
}

func TestVideoWithAnImpossibleSizeFallsBackToJPEG(t *testing.T) {
	for _, size := range [][2]int{{0, 1280}, {720, -1}, {9000, 1280}} {
		src := newFakeVideo(t)
		src.width, src.height = size[0], size[1]
		frames, onFrame := sink(8)
		hostConn, viewerConn := net.Pipe()
		s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnFrame: onFrame, OnVideo: func(ScreenFrame) {}})
		nextFrame(t, frames, "picture")
		if g := waitGeometry(t, s.viewer); g.Codec != "jpeg" || g.Width != 320 || g.Height != 240 {
			t.Fatalf("video %v: geometry %+v, want jpeg 320x240", size, g)
		}
		if c := src.counts(); c.stops != 1 {
			t.Fatalf("video %v: StopVideo %d times before Stop, want 1", size, c.stops)
		}
		s.host.Stop()
		if c := src.counts(); c.stops != 1 {
			t.Fatalf("video %v: StopVideo %d times after Stop, want 1", size, c.stops)
		}
	}
}

func TestVideoHostAsksForKeyframeAtStart(t *testing.T) {
	t.Run("source starts with one", func(t *testing.T) {
		src := newFakeVideo(t)
		units, onVideo := sink(8)
		hostConn, viewerConn := net.Pipe()
		startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
		fr := nextFrame(t, units, "video unit")
		if n, _, _ := fakeUnit(fr.Video); !fr.Key || fr.Seq != 1 || n != 1 {
			t.Fatalf("first unit sent: seq %d key %v source unit %d", fr.Seq, fr.Key, n)
		}
		if c := src.counts(); c.keyAsks != 0 {
			t.Fatalf("asked for %d keyframes when the first unit was one", c.keyAsks)
		}
	})
	t.Run("source starts without one", func(t *testing.T) {
		src := newFakeVideo(t)
		src.keyOnAsk = true
		units, onVideo := sink(8)
		hostConn, viewerConn := net.Pipe()
		startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
		fr := nextFrame(t, units, "video unit")
		// The viewer would skip a unit before the keyframe itself, so seq 1
		// shows the host sent nothing before it.
		n, _, _ := fakeUnit(fr.Video)
		if !fr.Key || fr.Seq != 1 || n < 2 {
			t.Fatalf("first unit sent: seq %d key %v source unit %d, want the keyframe after a dropped unit at seq 1", fr.Seq, fr.Key, n)
		}
		if c := src.counts(); c.keyAsks != 1 {
			t.Fatalf("asked for %d keyframes, want 1", c.keyAsks)
		}
	})
}

// A link a third as fast as the encoder: the host must not keep a backlog
// behind it. It drops to a keyframe and halves the bitrate, and the viewer
// soon sees a recent screen again.
//
// What went before the drop is on the wire and arrives anyway: by the time the
// oldest unit is 400 ms late, about 50 KB is queued, and the link takes until
// about 2.7 s to carry it. So the last second of a 4 s run is measured. Without
// drop mode, units there are over 2 s old and getting older.
func TestVideoDropsToKeyframeWhenAcksStall(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	src := newFakeVideo(t) // 2 KB at 30 a second: 60 KB/s at the start rate
	type arrival struct {
		at  time.Time
		age time.Duration
		n   uint32
		key bool
	}
	var mu sync.Mutex
	var got []arrival
	hostConn, viewerConn := slowLink(20_000, 256<<10)
	start := time.Now()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		now := time.Now()
		n, made, ok := fakeUnit(fr.Video)
		if !ok {
			t.Errorf("unit %d changed on the way", fr.Seq)
			return
		}
		mu.Lock()
		got = append(got, arrival{now, now.Sub(made), n, fr.Key})
		mu.Unlock()
	}})
	const run = 4 * time.Second
	time.Sleep(run - time.Since(start))
	s.host.Stop()
	mu.Lock()
	defer mu.Unlock()
	c := src.counts()
	var recent []time.Duration
	for i, a := range got {
		if i == 0 && !a.key {
			t.Fatalf("first unit delivered (source unit %d) is not a keyframe", a.n)
		}
		if i > 0 && !a.key && a.n != got[i-1].n+1 {
			t.Fatalf("source unit %d delivered after %d: a gap must end at a keyframe", a.n, got[i-1].n)
		}
		if !a.at.Before(start.Add(run - time.Second)) {
			recent = append(recent, a.age)
		}
	}
	t.Logf("%d of %d units delivered, %d in the last second, oldest %v; %d keyframes asked; bitrates %v",
		len(got), c.made, len(recent), maxAge(recent), c.keyAsks, c.bitrates)
	if len(recent) < 3 {
		t.Fatalf("only %d units in the last second", len(recent))
	}
	if top := maxAge(recent); top > 1500*time.Millisecond {
		t.Fatalf("units up to %v old reached the viewer; the host built a backlog", top)
	}
	if c.keyAsks == 0 {
		t.Fatal("the host never asked for a keyframe")
	}
	lowered := false
	for _, b := range c.bitrates[1:] {
		lowered = lowered || b < videoStartBitrate
	}
	if !lowered {
		t.Fatalf("bitrate never lowered: %v", c.bitrates)
	}
}

func TestVideoBitrateRespectsRelayCap(t *testing.T) {
	src := newFakeVideo(t)
	units, onVideo := sink(256)
	hostConn, viewerConn := net.Pipe()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{ScreenBytesPerSecond: func() int { return RelayedScreenBytesPerSecond }}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
	nextFrame(t, units, "video unit")
	time.Sleep(1500 * time.Millisecond)
	c := src.counts()
	if len(c.bitrates) == 0 || c.bitrates[0] > 850_000 {
		t.Fatalf("started at %v, want at most 850000", c.bitrates)
	}
	for _, b := range c.bitrates {
		if b > 850_000 {
			t.Fatalf("bitrate %d over the relay cap: %v", b, c.bitrates)
		}
	}
}

// A session that moves to the relay keeps video within its allowance from the
// next unit on.
func TestVideoBitrateFollowsTheRelayCapWhenThePathChanges(t *testing.T) {
	src := newFakeVideo(t)
	units, onVideo := sink(256)
	var rate atomic.Int64
	hostConn, viewerConn := net.Pipe()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{ScreenBytesPerSecond: func() int { return int(rate.Load()) }}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
	nextFrame(t, units, "video unit")
	if c := src.counts(); len(c.bitrates) == 0 || c.bitrates[0] != videoStartBitrate {
		t.Fatalf("direct path started at %v, want %d", c.bitrates, videoStartBitrate)
	}
	rate.Store(RelayedScreenBytesPerSecond)
	capped := -1
	for deadline := time.Now().Add(2 * time.Second); capped < 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for i, b := range src.counts().bitrates {
			if i > 0 && b <= 850_000 {
				capped = i
				break
			}
		}
	}
	if capped < 0 {
		t.Fatalf("bitrate never came down to the relay cap: %v", src.counts().bitrates)
	}
	time.Sleep(500 * time.Millisecond)
	for _, b := range src.counts().bitrates[capped:] {
		if b > 850_000 {
			t.Fatalf("bitrate %d over the relay cap after the move: %v", b, src.counts().bitrates)
		}
	}
}

// A session whose path becomes direct in the middle of the video, as when a
// hole is punched, goes on without a break, and its bitrate leaves the relay's
// cap.
func TestVideoLeavesTheRelayCapWhenThePathBecomesDirect(t *testing.T) {
	src := newFakeVideo(t)
	units, onVideo := sink(1024)
	var rate atomic.Int64
	rate.Store(RelayedScreenBytesPerSecond)
	hostConn, viewerConn := net.Pipe()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{ScreenBytesPerSecond: func() int { return int(rate.Load()) }}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
	nextFrame(t, units, "video unit")
	time.Sleep(500 * time.Millisecond)
	relayed := src.counts()
	for _, b := range relayed.bitrates {
		if b > 850_000 {
			t.Fatalf("bitrate %d over the relay cap: %v", b, relayed.bitrates)
		}
	}
	rate.Store(0)
	top := 0
	for deadline := time.Now().Add(5 * time.Second); top <= 850_000 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, b := range src.counts().bitrates {
			top = max(top, b)
		}
	}
	c := src.counts()
	if top <= 850_000 {
		t.Fatalf("bitrate never left the relay cap: %v", c.bitrates)
	}
	if c.keyAsks != relayed.keyAsks {
		t.Fatalf("the video broke off: %d keyframes asked for", c.keyAsks-relayed.keyAsks)
	}
}

// A keyframe larger than the relay's saved allowance spends it, which starts
// drop mode. The keyframe the host then asks for must fit what has been saved
// again, or every keyframe would start another drop and nothing but keyframes
// would get through.
func TestVideoRelayAllowanceDropsToAKeyframeThatFits(t *testing.T) {
	src := newFakeVideo(t)
	src.firstKeyBytes = 48 << 10 // over the 40 KB a 20 KB/s allowance saves
	src.keyBytes = 8 << 10
	var mu sync.Mutex
	var keys []bool
	hostConn, viewerConn := net.Pipe()
	start := time.Now()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{ScreenBytesPerSecond: func() int { return 20_000 }}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		mu.Lock()
		keys = append(keys, fr.Key)
		mu.Unlock()
	}})
	time.Sleep(3*time.Second - time.Since(start))
	mu.Lock()
	defer mu.Unlock()
	c := src.counts()
	seen, after := 0, 0
	for _, key := range keys {
		if key {
			seen++
		} else if seen >= 2 {
			after++
		}
	}
	t.Logf("%d units delivered, %d keyframes, %d units after the second; %d keyframes asked", len(keys), seen, after, c.keyAsks)
	if seen < 2 || after < 10 {
		t.Fatalf("%d keyframes and %d units after the second: video did not go on after the drop", seen, after)
	}
	if c.keyAsks < 1 || c.keyAsks > 2 {
		t.Fatalf("asked for %d keyframes, want 1 or 2", c.keyAsks)
	}
}

// A keyframe that comes while a still is still on its way is dropped with the
// rest. The host must ask for another once the link has caught up, not wait
// for one it already used up.
func TestVideoAsksAgainWhenTheKeyframeCameTooSoon(t *testing.T) {
	src := newFakeVideo(t)
	src.keyOnAsk = true
	src.stillAt = 2                // between the keyframe asked for and its arrival
	src.img = fixtureJPEG(t, 4096) // about 0.8 s on the link: the keyframe comes well before its ack
	units, onVideo := sink(64)
	hostConn, viewerConn := slowLink(5_000, 64<<10) // the still takes a while
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: onVideo, OnFrame: func(ScreenFrame) {}})
	fr := nextFrame(t, units, "video unit")
	if !fr.Key {
		t.Fatal("video started without a keyframe")
	}
	if c := src.counts(); c.keyAsks != 2 {
		t.Fatalf("asked for %d keyframes, want 2: one used up while the still was on its way, one after", c.keyAsks)
	}
}

// A unit too large for any frame cannot be sent, and the ones after it cannot
// be decoded without it: the host drops to a keyframe and halves the bitrate.
func TestVideoDropsAUnitTooLargeForAFrame(t *testing.T) {
	src := newFakeVideo(t)
	src.bigAt = 5
	var mu sync.Mutex
	var got []ScreenFrame
	hostConn, viewerConn := net.Pipe()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		mu.Lock()
		got = append(got, fr)
		mu.Unlock()
	}})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 8 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d units delivered", n)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	var order []uint32
	for _, fr := range got {
		n, _, _ := fakeUnit(fr.Video)
		order = append(order, n)
	}
	for i, n := range order {
		if n == 5 {
			t.Fatalf("the oversized unit was delivered: %v", order)
		}
		if i > 0 && n != order[i-1]+1 && !got[i].Key {
			t.Fatalf("units %v: a gap must end at a keyframe", order)
		}
	}
	if order[3] != 4 || order[4] <= 5 || !got[4].Key {
		t.Fatalf("units %v: want 1-4, then a keyframe after 5", order)
	}
	c := src.counts()
	if c.keyAsks != 1 {
		t.Fatalf("asked for %d keyframes, want 1", c.keyAsks)
	}
	halved := false
	for _, b := range c.bitrates[1:] {
		halved = halved || b <= videoStartBitrate*108/100/2
	}
	if !halved {
		t.Fatalf("bitrate not halved: %v", c.bitrates)
	}
}

func TestVideoSourceErrorEndsScreen(t *testing.T) {
	src := newFakeVideo(t)
	src.failAfter = 5
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(ScreenFrame) {}})
	select {
	case <-s.mux.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("an encoder failure left the viewer connected to a frozen screen")
	}
	select {
	case <-s.host.Mux.Closed():
	case <-time.After(time.Second):
		t.Fatal("host transport remained open")
	}
	s.host.Stop()
	if c := src.counts(); c.stops != 1 {
		t.Fatalf("StopVideo called %d times, want 1", c.stops)
	}
	stoppedFor(t, src)
}

// closedWatch notes when the host closes its connection.
type closedWatch struct {
	net.Conn
	closed atomic.Bool
}

func (c *closedWatch) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// Once the source has stopped, a position would be taken for one in a picture:
// the connection it could come on is closed before that.
func TestVideoFailureClosesTheConnectionBeforeTheSource(t *testing.T) {
	src := newFakeVideo(t)
	src.failAfter = 5
	hostConn, viewerConn := net.Pipe()
	watch := &closedWatch{Conn: hostConn}
	first := make(chan bool, 1)
	src.onStop = func() { first <- watch.closed.Load() }
	startVideoSession(t, watch, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(ScreenFrame) {}})
	select {
	case closed := <-first:
		if !closed {
			t.Error("the video stopped while the viewer could still send input")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the video never stopped")
	}
}

// A still (the screen-off notice) goes as a picture. A recorder attached once
// video runs records the stills: the recording is a sequence of JPEGs.
func TestVideoSendsStillsAsPicturesAndRecordsThem(t *testing.T) {
	src := newFakeVideo(t)
	src.stillAt = 10
	rec, err := NewRecorder(filepath.Join(t.TempDir(), "screen.mjpeg"))
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	stills, onFrame := sink(4)
	units, onVideo := sink(64)
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnFrame: onFrame, OnVideo: onVideo})
	s.host.SetRecorder(rec)
	still := nextFrame(t, stills, "still")
	if !still.Full || !bytes.Equal(still.Image, src.img) || still.Seq != 10 {
		t.Fatalf("still seq %d full %v, want the JPEG at seq 10", still.Seq, still.Full)
	}
	for i := 0; i < 5; i++ {
		nextFrame(t, units, "video unit")
	}
	s.host.Stop()
	if n := rec.Frames(); n != 1 {
		t.Fatalf("recorded %d frames, want only the still", n)
	}
}

// The recording is a sequence of JPEGs, so a host that records from the start
// keeps to pictures.
func TestVideoHostWithARecorderStaysJPEG(t *testing.T) {
	src := newFakeVideo(t)
	rec, err := NewRecorder(filepath.Join(t.TempDir(), "screen.mjpeg"))
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	frames, onFrame := sink(8)
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{Recorder: rec}, []string{"h264"}, ViewerOptions{OnFrame: onFrame, OnVideo: func(ScreenFrame) {}})
	nextFrame(t, frames, "picture")
	if g := waitGeometry(t, s.viewer); g.Codec != "jpeg" {
		t.Fatalf("geometry %+v, want jpeg while recording", g)
	}
	s.host.Stop()
	if c := src.counts(); c.started != 0 {
		t.Fatalf("StartVideo called %d times for a recorded session", c.started)
	}
	if rec.Frames() == 0 {
		t.Fatal("nothing recorded")
	}
}

// delayPipe is one direction of a link that takes delay to cross, behind a
// path that carries rate bytes a second (0 for no limit). Writes never wait.
type delayPipe struct {
	mu     sync.Mutex
	cond   *sync.Cond
	chunks []delayChunk
	delay  time.Duration
	rate   int
	closed bool
}

type delayChunk struct {
	b  []byte
	at time.Time
}

func newDelayPipe(delay time.Duration, rate int) *delayPipe {
	p := &delayPipe{delay: delay, rate: rate}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *delayPipe) write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	p.chunks = append(p.chunks, delayChunk{append([]byte(nil), b...), time.Now()})
	p.cond.Broadcast()
	return len(b), nil
}

func (p *delayPipe) read(b []byte) (int, error) {
	p.mu.Lock()
	for !p.closed && len(p.chunks) == 0 {
		p.cond.Wait()
	}
	if p.closed {
		p.mu.Unlock()
		return 0, io.EOF
	}
	due := p.chunks[0].at.Add(p.delay)
	p.mu.Unlock()
	time.Sleep(time.Until(due))
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, io.EOF
	}
	n := len(b)
	if p.rate > 0 && n > 4096 {
		n = 4096
	}
	n = copy(b[:n], p.chunks[0].b)
	if p.chunks[0].b = p.chunks[0].b[n:]; len(p.chunks[0].b) == 0 {
		p.chunks = p.chunks[1:]
	}
	p.mu.Unlock()
	if p.rate > 0 {
		time.Sleep(time.Duration(n) * time.Second / time.Duration(p.rate))
	}
	return n, nil
}

func (p *delayPipe) close() {
	p.mu.Lock()
	p.closed = true
	p.cond.Broadcast()
	p.mu.Unlock()
}

type delayConn struct {
	in, out *delayPipe
	slowConn
}

func (c *delayConn) Read(b []byte) (int, error)  { return c.in.read(b) }
func (c *delayConn) Write(b []byte) (int, error) { return c.out.write(b) }
func (c *delayConn) Close() error                { c.in.close(); c.out.close(); return nil }

// distantLink joins a host and a viewer far apart: oneWay each way, and host
// to viewer carries rate bytes a second.
func distantLink(oneWay time.Duration, rate int) (host, viewer net.Conn) {
	down, up := newDelayPipe(oneWay, rate), newDelayPipe(oneWay, 0)
	h := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 1), Port: 5909}
	v := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 2), Port: 40000}
	return &delayConn{in: up, out: down, slowConn: slowConn{local: h, remote: v}},
		&delayConn{in: down, out: up, slowConn: slowConn{local: v, remote: h}}
}

// Far from the viewer, the first keyframe is unacknowledged for longer than
// 400 ms however clear the link: 300 ms each way plus about 600 ms to send it.
// That is no backlog, and must not freeze and halve every session's start.
func TestVideoStartOnADistantLinkDoesNotDrop(t *testing.T) {
	src := newFakeVideo(t)
	src.firstKeyBytes = 60 << 10 // about 600 ms at 100 KB/s
	var mu sync.Mutex
	var got []uint32
	hostConn, viewerConn := distantLink(300*time.Millisecond, 100_000)
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		n, _, _ := fakeUnit(fr.Video)
		mu.Lock()
		got = append(got, n)
		mu.Unlock()
	}})
	time.Sleep(3 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	c := src.counts()
	t.Logf("%d units delivered; %d keyframes asked; bitrates %v", len(got), c.keyAsks, c.bitrates)
	if len(got) < 20 {
		t.Fatalf("only %d units delivered", len(got))
	}
	for i, n := range got {
		if n != uint32(i+1) {
			t.Fatalf("units %v: the host dropped some at the start", got)
		}
	}
	if c.keyAsks != 0 {
		t.Fatalf("asked for %d keyframes on a clear link", c.keyAsks)
	}
	for _, b := range c.bitrates {
		if b < videoStartBitrate {
			t.Fatalf("bitrate lowered on a clear link: %v", c.bitrates)
		}
	}
}

// An encoder can miss a request. If no keyframe comes within a second, the
// host asks again, and video goes on.
func TestVideoAsksAgainWhenNoKeyframeComes(t *testing.T) {
	src := newFakeVideo(t)
	src.bigAt = 5 // a drop to a keyframe
	src.ignoreAsks = 1
	var mu sync.Mutex
	var got []ScreenFrame
	var resumed time.Time
	hostConn, viewerConn := net.Pipe()
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		mu.Lock()
		if len(got) == 4 {
			resumed = time.Now()
		}
		got = append(got, fr)
		mu.Unlock()
	}})
	for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("video did not go on after an ignored keyframe request: %d units, %d asks", n, src.counts().keyAsks)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	c := src.counts()
	if !got[4].Key || c.keyAsks != 2 {
		t.Fatalf("resumed with key %v after %d asks, want a keyframe after 2", got[4].Key, c.keyAsks)
	}
	if gap := c.askAt[1].Sub(c.askAt[0]); gap < 900*time.Millisecond || gap > 1500*time.Millisecond {
		t.Fatalf("asked again after %v, want about a second", gap)
	}
	if resumed.Before(c.askAt[1]) {
		t.Fatal("video resumed before the second request")
	}
}

// A drop halves the bitrate once. The acknowledgements of what was sent before
// it still tell of the old queue and must not cut the rate again while the
// link drains.
func TestVideoCutsOnceForADrop(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	src := newFakeVideo(t)
	resumed := make(chan struct{})
	var once sync.Once
	hostConn, viewerConn := slowLink(20_000, 256<<10)
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		if n, _, _ := fakeUnit(fr.Video); fr.Key && n > 1 {
			once.Do(func() { close(resumed) })
		}
	}})
	select {
	case <-resumed:
	case <-time.After(5 * time.Second):
		t.Fatalf("no keyframe after a drop; bitrates %v", src.counts().bitrates)
	}
	c := src.counts()
	halved := -1
	for i := 1; i < len(c.bitrates); i++ {
		if c.bitrates[i]*100 <= c.bitrates[i-1]*55 {
			halved = i
			break
		}
	}
	if halved < 0 || len(c.askAt) == 0 {
		t.Fatalf("no halving and request: bitrates %v, %d asks", c.bitrates, len(c.askAt))
	}
	for i := halved + 1; i < len(c.bitrates) && c.bitrateAt[i].Before(c.askAt[0]); i++ {
		if c.bitrates[i] < c.bitrates[halved] {
			t.Fatalf("bitrates %v: cut again to %d while the link drained", c.bitrates, c.bitrates[i])
		}
	}
	t.Logf("bitrates %v, halved at %d", c.bitrates, halved)
}

// Stop must not race the loop into a released encoder: under a stream of
// bitrate changes, nothing reaches the source after StopVideo, and StopVideo
// never comes while NextVideo runs.
func TestVideoSourceIsNotCalledAfterStopVideo(t *testing.T) {
	for i := 0; i < 16; i++ {
		src := newFakeVideo(t)
		src.strict = t
		var asked atomic.Int64
		units, onVideo := sink(64)
		hostConn, viewerConn := net.Pipe()
		s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{ScreenBytesPerSecond: func() int {
			return 150_000 - int(asked.Add(1))*20 // a cap that falls on every unit
		}}, []string{"h264"}, ViewerOptions{OnVideo: onVideo})
		nextFrame(t, units, "video unit")
		time.Sleep(time.Duration(i*7%40) * time.Millisecond)
		s.host.Stop()
		s.mux.Close()
		if t.Failed() {
			t.Fatalf("round %d", i)
		}
	}
}

func TestScreenStatsCarryCodecBitrateAndDropped(t *testing.T) {
	var got []ScreenStats
	h := &Host{Mux: &Mux{}, onStats: func(s ScreenStats) { got = append(got, s) }}
	stats := ScreenStats{V2: true, Codec: "h264", Bitrate: 850_000, Dropped: 3, Frames: 10, Bytes: 10_000}
	h.report(&stats, 5*time.Second)
	if stats.Codec != "h264" || stats.Bitrate != 850_000 || stats.Dropped != 0 || stats.Frames != 0 {
		t.Fatalf("next period starts as %+v", stats)
	}
	stats.Dropped = 4 // a period in which every unit was dropped is still news
	h.report(&stats, 5*time.Second)
	if len(got) != 2 || got[0].Dropped != 3 || got[1].Dropped != 4 || got[1].Codec != "h264" || got[1].Bitrate != 850_000 {
		t.Fatalf("reports %+v", got)
	}
	line := got[0].String()
	for _, want := range []string{"h264", "850 kbit/s asked", "dropped 3"} {
		if !strings.Contains(line, want) {
			t.Fatalf("%q lacks %q", line, want)
		}
	}
}

// idleVideo is an encoder with nothing to give that says so at once, as a
// phone's does while its viewer is away.
type idleVideo struct {
	calls atomic.Int64
}

func (s *idleVideo) Capture() ([]byte, bool, error)           { return nil, false, nil }
func (s *idleVideo) Geometry() (int, int)                     { return 320, 240 }
func (s *idleVideo) StartVideo(string, int) (int, int, error) { return 720, 1280, nil }
func (s *idleVideo) NextVideo(time.Duration) (VideoUnit, error) {
	s.calls.Add(1)
	return VideoUnit{}, nil
}
func (s *idleVideo) SetBitrate(int)   {}
func (s *idleVideo) RequestKeyFrame() {}
func (s *idleVideo) StopVideo()       {}

// A source that answers at once with nothing must not make the loop spin: it
// is asked about once each videoWait, not millions of times a second.
func TestVideoLoopWaitsOutASourceWithNothingToGive(t *testing.T) {
	src := &idleVideo{}
	hostConn, viewerConn := net.Pipe()
	s := startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(ScreenFrame) {}})
	if g := waitGeometry(t, s.viewer); g.Codec != "h264" {
		t.Fatalf("geometry %+v, want h264", g)
	}
	before := src.calls.Load()
	time.Sleep(time.Second)
	n := src.calls.Load() - before
	t.Logf("%d calls in a second", n)
	if most := int64(time.Second/videoWait) + 3; n > most {
		t.Fatalf("asked %d times in a second, want at most %d", n, most)
	}
	if n < 4 {
		t.Fatalf("asked only %d times in a second: the loop stopped asking", n)
	}
	// Stop is not held up by the wait.
	stopped := make(chan struct{})
	go func() { s.host.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop waited on an idle loop")
	}
}

// An encoder's periodic keyframe is larger than the units around it and takes
// longer to cross, and the units sent behind it wait for it. That is no queue:
// on a link that carries the stream with room to spare, periodic keyframes
// must not lower the bitrate.
func TestVideoPeriodicKeyframesOnASteadyLinkKeepTheBitrate(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	src := newFakeVideo(t)
	src.keyEvery = fakeVideoFPS / 2 // twice a second, so a run sees several
	src.keyBytes = 40 << 10         // about 200 ms on the link: more than the 150 ms that counts as queueing
	var mu sync.Mutex
	var got int
	var keys int
	hostConn, viewerConn := distantLink(50*time.Millisecond, 200_000)
	startVideoSession(t, hostConn, viewerConn, src, HostOptions{}, []string{"h264"}, ViewerOptions{OnVideo: func(fr ScreenFrame) {
		mu.Lock()
		got++
		if fr.Key {
			keys++
		}
		mu.Unlock()
	}})
	time.Sleep(3 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	c := src.counts()
	t.Logf("%d units delivered, %d keyframes; %d asked; bitrates %v", got, keys, c.keyAsks, c.bitrates)
	if keys < 4 {
		t.Fatalf("only %d keyframes delivered: the link did not carry the stream", keys)
	}
	if c.keyAsks != 0 {
		t.Fatalf("asked for %d keyframes: the host dropped on a link with room", c.keyAsks)
	}
	for _, b := range c.bitrates {
		if b < videoStartBitrate {
			t.Fatalf("periodic keyframes lowered the bitrate: %v", c.bitrates)
		}
	}
}
