package main

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// rateFixtureVideo is a screen with an encoder that keeps the bitrates it is
// asked for.
type rateFixtureVideo struct {
	listenerFixtureScreen
	mu    sync.Mutex
	rates []int
	units int
}

func newRateFixtureVideo(t *testing.T) *rateFixtureVideo {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	return &rateFixtureVideo{listenerFixtureScreen: listenerFixtureScreen{b.Bytes()}}
}

func (v *rateFixtureVideo) StartVideo(string, int) (int, int, error) { return 16, 16, nil }
func (v *rateFixtureVideo) NextVideo(time.Duration) (session.VideoUnit, error) {
	time.Sleep(5 * time.Millisecond)
	v.units++
	return session.VideoUnit{Data: []byte{0, 0, 0, 1, 0x65, 0x88}, Key: v.units == 1}, nil
}
func (v *rateFixtureVideo) RequestKeyFrame() {}
func (v *rateFixtureVideo) StopVideo()       {}
func (v *rateFixtureVideo) SetBitrate(bitrate int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rates = append(v.rates, bitrate)
}

func (v *rateFixtureVideo) last() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.rates) == 0 {
		return 0
	}
	return v.rates[len(v.rates)-1]
}

// startRate keeps the bitrate video starts at.
type startRate struct {
	*rateFixtureVideo
	at chan int
}

func (v startRate) StartVideo(codec string, bitrate int) (int, int, error) {
	v.at <- bitrate
	return v.rateFixtureVideo.StartVideo(codec, bitrate)
}

func dialVideoViewer(t *testing.T, addr net.Addr, opts session.ViewerOptions) (*session.Mux, *session.Viewer) {
	t.Helper()
	conn := dialListenerFixture(t, addr, "127.0.0.1")
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	m, _, err := session.DialHello(conn, "viewer", nil, session.Hello{Codecs: []string{"h264"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Time{})
	t.Cleanup(func() { m.Close() })
	return m, session.ConnectViewerWithOptions(m, opts)
}

const relayedBits = session.RelayedScreenBytesPerSecond * 8

// The desktop host set no limit, so video would have run at full rate through
// the relay that every device shares.
func TestRelayedLinuxSessionIsHeldToTheRelayRate(t *testing.T) {
	relayed := daemon.PeerStatus{IPv4: "127.0.0.1", Endpoint: "relay:key", Relay: true}
	direct := daemon.PeerStatus{IPv4: "127.0.0.1", Endpoint: "192.0.2.7:51820"}
	unknown := daemon.PeerStatus{IPv4: "127.0.0.1"}
	other := daemon.PeerStatus{IPv4: "100.64.0.8", Endpoint: "192.0.2.8:51820"}
	for _, c := range []struct {
		name  string
		paths func() []daemon.PeerStatus
		held  bool
	}{
		{"relayed", func() []daemon.PeerStatus { return []daemon.PeerStatus{other, relayed} }, true},
		{"no path yet", func() []daemon.PeerStatus { return []daemon.PeerStatus{other, unknown} }, true},
		{"not in the map", func() []daemon.PeerStatus { return []daemon.PeerStatus{other} }, true},
		{"nobody to ask", nil, true},
		{"direct", func() []daemon.PeerStatus { return []daemon.PeerStatus{other, direct} }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			video := startRate{newRateFixtureVideo(t), make(chan int, 1)}
			_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
				h.paths = c.paths
				h.capturer = func(context.Context, string) (session.Capturer, error) { return video, nil }
			})
			dialVideoViewer(t, addr, session.ViewerOptions{})
			select {
			case got := <-video.at:
				if held := got <= relayedBits; held != c.held {
					t.Fatalf("video starts at %d bit/s, held to the relay's %d: %v, want %v", got, relayedBits, held, c.held)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no video")
			}
		})
	}

	t.Run("direct, then relayed", func(t *testing.T) {
		var lost atomic.Bool
		video := startRate{newRateFixtureVideo(t), make(chan int, 1)}
		_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
			h.paths = func() []daemon.PeerStatus {
				if lost.Load() {
					return []daemon.PeerStatus{relayed}
				}
				return []daemon.PeerStatus{direct}
			}
			h.capturer = func(context.Context, string) (session.Capturer, error) { return video, nil }
		})
		dialVideoViewer(t, addr, session.ViewerOptions{})
		if got := <-video.at; got <= relayedBits {
			t.Fatalf("a direct session starts at %d bit/s", got)
		}
		lost.Store(true)
		for deadline := time.Now().Add(session.PathCheckEvery + 3*time.Second); video.last() == 0 || video.last() > relayedBits; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("still at %d bit/s after the path moved to the relay", video.last())
			}
		}
	})
}

// The attended host passes the same limit on.
func TestAttendedSessionIsHeldToItsScreenRate(t *testing.T) {
	for _, rate := range []func() int{nil, func() int { return 0 }, func() int { return session.RelayedScreenBytesPerSecond }} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		hosted := make(chan *session.Mux, 1)
		go func() {
			m, _ := listenHeadlessSession(ln, "host", 3*time.Second, func(session.Hello, net.Addr) (bool, string) { return true, "" })
			hosted <- m
		}()
		client, _ := dialVideoViewer(t, ln.Addr(), session.ViewerOptions{})
		video := startRate{newRateFixtureVideo(t), make(chan int, 1)}
		ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
		_, done := serveAttendedSession(context.Background(), <-hosted, "peer", false, ui, video, nil, func() bool { return true }, rate)
		held := rate != nil && rate() > 0
		if got := <-video.at; (got <= relayedBits) != held {
			t.Errorf("attended video starts at %d bit/s, want held to the relay: %v", got, held)
		}
		client.Close()
		<-done
	}
}

// sizedVideo is a screen whose video has a size, as the X11 one has.
type sizedVideo struct{ *rateFixtureVideo }

func (sizedVideo) VideoSize() (int, int) { return 48, 27 }

// sizedInput keeps what it is told about the video's size.
type sizedInput struct {
	attendedFixtureInput
	size chan func() (int, int)
}

func (i *sizedInput) SetVideoSize(size func() (int, int)) { i.size <- size }

// Without this a viewer's click on a video lands where it would on a picture.
func TestSessionInputFollowsTheVideoSize(t *testing.T) {
	check := func(t *testing.T, in *sizedInput) {
		t.Helper()
		select {
		case size := <-in.size:
			if w, h := size(); w != 48 || h != 27 {
				t.Errorf("the input was told of a video of %dx%d", w, h)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the input was not told of the video's size")
		}
	}
	t.Run("headless", func(t *testing.T) {
		in := &sizedInput{size: make(chan func() (int, int), 1)}
		_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
			h.capturer = func(context.Context, string) (session.Capturer, error) {
				return sizedVideo{newRateFixtureVideo(t)}, nil
			}
			h.injector = func() (session.Injector, error) { return in, nil }
		})
		dialVideoViewer(t, addr, session.ViewerOptions{})
		check(t, in)
	})
	t.Run("attended", func(t *testing.T) {
		in := &sizedInput{size: make(chan func() (int, int), 1)}
		client, server := attendedPair(t, true)
		vc := session.NewViewerControl(nil)
		session.ConnectViewerWithOptions(client, session.ViewerOptions{Control: vc})
		ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
		_, done := serveAttendedSession(context.Background(), server, "peer", true, ui, sizedVideo{newRateFixtureVideo(t)}, func() (session.Injector, error) { return in, nil }, func() bool { return true }, nil)
		defer func() { client.Close(); <-done }()
		takePrompt(t, ui, "active")
		waitAttended(t, vc, "available")
		if err := vc.Request(); err != nil {
			t.Fatal(err)
		}
		takePrompt(t, ui, "control").answer <- "allow"
		waitAttended(t, vc, "allowed")
		check(t, in)
	})
}
