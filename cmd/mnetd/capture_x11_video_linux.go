//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
)

// H.264 video of an X11 desktop, for viewers that can play it, from an ffmpeg
// program on the PATH. Whatever keeps it from working, the session goes on
// with this host's own pictures.

var errVideoProbing = errors.New("still finding out whether ffmpeg can make video")

// hostCapturer returns what opens a session's capture for a host whose
// sessions end with ctx, and what stops its video and waits until no ffmpeg
// is left. MNET_VIDEO=off keeps every session in pictures. A recording is
// made of pictures, so a host that records has no use for video either.
func hostCapturer(ctx context.Context, recording bool) (open func(string) (session.Capturer, error), stop func()) {
	if recording || onWayland() || os.Getenv("MNET_VIDEO") == "off" {
		return newCapturer, func() {}
	}
	v := newX11Video(ctx)
	go v.prepare()
	return v.capturer, v.Close
}

// x11Video is what the sessions of one host share: the answer to whether
// ffmpeg can make video here, asked once and in the background since it can
// take 30 s, and the ffmpegs that run, one for each session with video.
type x11Video struct {
	ctx    context.Context // ends the probe and every ffmpeg
	cancel context.CancelFunc
	logf   func(string, ...any)
	said   sync.Once // the one line about why there is no video

	mu      sync.Mutex
	probed  chan struct{} // made when the probe begins, closed when it is over
	running map[*ffvideo.Source]bool

	// Set before probed closes.
	found *ffvideo.Source
	err   error
}

func newX11Video(ctx context.Context) *x11Video {
	v := &x11Video{logf: log.Printf, running: map[*ffvideo.Source]bool{}}
	v.ctx, v.cancel = context.WithCancel(ctx)
	return v
}

// prepare begins the probe before the first session, so that the first one
// can have video already. Without a desktop yet, the first session that wants
// video begins it.
func (v *x11Video) prepare() {
	c, err := newX11Capturer()
	if err != nil {
		return
	}
	x := c.(*x11Host)
	_ = x.Close()
	v.begin(x.w, x.h)
}

// begin begins the probe unless it was begun, and returns the channel that
// closes when it is over.
func (v *x11Video) begin(w, h int) <-chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.probed == nil {
		probed := make(chan struct{})
		v.probed = probed
		go func() {
			defer close(probed)
			v.found, v.err = ffvideo.NewContext(v.ctx, ffvideo.Options{Platform: "linux", Display: os.Getenv("DISPLAY"), ScreenW: w, ScreenH: h})
			v.explain(v.err)
		}()
	}
	return v.probed
}

// explain says once in the life of the host why the screen goes as pictures.
func (v *x11Video) explain(err error) {
	if err == nil || v.ctx.Err() != nil {
		return
	}
	v.said.Do(func() { v.logf("mnetd: session host: no H.264 video, the screen goes as pictures: %s", oneLine(err)) })
}

func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", "; ") }

// start starts an ffmpeg of its own for a session on a screen of w by h.
func (v *x11Video) start(w, h int, codec string, bitrate int) (src *ffvideo.Source, videoW, videoH int, err error) {
	select {
	case <-v.begin(w, h):
	default:
		return nil, 0, 0, errVideoProbing // never waited for: pictures now rather than video later
	}
	if v.err != nil {
		return nil, 0, 0, v.err
	}
	if src, err = v.found.ForScreen(w, h); err == nil {
		// Before the start, which Close must be able to wait for.
		v.mu.Lock()
		v.running[src] = true
		v.mu.Unlock()
		if videoW, videoH, err = src.StartVideo(codec, bitrate); err == nil {
			return src, videoW, videoH, nil
		}
		v.stopped(src)
	}
	v.explain(err)
	return nil, 0, 0, err
}

func (v *x11Video) stopped(src *ffvideo.Source) {
	v.mu.Lock()
	delete(v.running, src)
	v.mu.Unlock()
}

// Close ends the probe and all video, and waits until every ffmpeg is gone.
func (v *x11Video) Close() {
	v.cancel()
	v.mu.Lock()
	probed := v.probed
	var running []*ffvideo.Source
	for src := range v.running {
		running = append(running, src)
	}
	v.mu.Unlock()
	if probed != nil {
		<-probed
	}
	for _, src := range running {
		src.StopVideo() // killed already by the context: this waits for it
	}
}

// capturer opens the platform's capture, with video when it is an X11 one.
func (v *x11Video) capturer(stateDir string) (session.Capturer, error) {
	c, err := newCapturer(stateDir)
	if err != nil {
		return nil, err
	}
	x, ok := c.(*x11Host)
	if !ok {
		return c, nil
	}
	return &x11VideoCapturer{x11Host: x, x11SessionVideo: &x11SessionVideo{host: v, w: x.w, h: x.h}}, nil
}

// x11VideoCapturer is the X11 capture of one session, with video.
type x11VideoCapturer struct {
	*x11Host
	*x11SessionVideo
}

var (
	_ session.VideoSource      = (*x11VideoCapturer)(nil)
	_ session.DeltaCapturer    = (*x11VideoCapturer)(nil)
	_ session.TuneableCapturer = (*x11VideoCapturer)(nil)
)

// x11SessionVideo is one session's video of a screen of w by h.
type x11SessionVideo struct {
	host *x11Video
	w, h int
	src  *ffvideo.Source // from a StartVideo that worked until StopVideo
	size atomic.Uint64   // the video's width and height in 32 bits each, 0 without video
}

func (s *x11SessionVideo) StartVideo(codec string, bitrate int) (int, int, error) {
	src, w, h, err := s.host.start(s.w, s.h, codec, bitrate)
	if err != nil {
		return 0, 0, err
	}
	s.src = src
	s.size.Store(uint64(w)<<32 | uint64(h))
	s.host.logf("mnetd: session host: the screen goes as H.264 video, %dx%d", w, h)
	return w, h, nil
}

func (s *x11SessionVideo) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	u, err := s.src.NextVideo(wait)
	if err != nil && s.host.ctx.Err() == nil {
		s.host.logf("mnetd: session host: the video ended: %s", oneLine(err)) // and the session with it
	}
	return u, err
}

func (s *x11SessionVideo) SetBitrate(bitrate int) { s.src.SetBitrate(bitrate) }
func (s *x11SessionVideo) RequestKeyFrame()       { s.src.RequestKeyFrame() }

func (s *x11SessionVideo) StopVideo() {
	if s.src == nil {
		return
	}
	s.src.StopVideo()
	s.host.stopped(s.src)
	s.src = nil
	// Last: until the session is told, its viewer still points at the video.
	s.size.Store(0)
}

// VideoSize is the size of the video the viewer is shown, 0 by 0 while the
// screen goes as pictures. Input asks for it from other goroutines.
func (s *x11SessionVideo) VideoSize() (int, int) {
	size := s.size.Load()
	return int(size >> 32), int(uint32(size))
}

// SetVideoSize has an injector ask size, for every event, how large the video
// is that its viewer sees.
func (x *x11Host) SetVideoSize(size func() (int, int)) {
	x.inputMu.Lock()
	defer x.inputMu.Unlock()
	x.videoSize = size
}

func (x *x11Host) shownVideo() (int, int) {
	if x.videoSize == nil {
		return 0, 0
	}
	return x.videoSize()
}

// x11VideoTarget maps a position in a video of videoW by videoH to a pixel of
// the screen it shows, its first pixel to the screen's first and its last to
// the last, so that both edges can be reached. The rules at the edge are
// those of pictures. A press made on a picture of another size is refused too.
func x11VideoTarget(ev session.InputEvent, videoW, videoH, screenW, screenH int) (int16, int16, error) {
	if otherPicture(ev, videoW, videoH) {
		return 0, 0, fmt.Errorf("pointer press on a %dx%d picture, not the %dx%d video", ev.FW, ev.FH, videoW, videoH)
	}
	x, y, err := x11PointerInside(ev, videoW, videoH)
	if err != nil {
		return 0, 0, err
	}
	return stretch(x, videoW, screenW), stretch(y, videoH, screenH), nil
}

// otherPicture reports whether ev is a press that its viewer made on a
// picture that is not w by h. A viewer that does not say is believed.
func otherPicture(ev session.InputEvent, w, h int) bool {
	return pointerPress(ev) && (ev.FW != 0 || ev.FH != 0) && (ev.FW != w || ev.FH != h)
}

// stretch maps 0 to from-1 onto 0 to to-1, ends on ends, to the nearest.
func stretch(p, from, to int) int16 {
	if from < 2 {
		return 0
	}
	return int16(min((2*p*(to-1)+from-1)/(2*(from-1)), math.MaxInt16))
}
