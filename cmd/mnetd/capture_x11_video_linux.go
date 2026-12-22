//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"regexp"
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
func hostCapturer(ctx context.Context, recording bool) (open func(context.Context, string) (session.Capturer, error), stop func()) {
	v := hostVideo(ctx, recording)
	if v == nil {
		return func(_ context.Context, stateDir string) (session.Capturer, error) { return newCapturer(stateDir) }, func() {}
	}
	go v.prepare()
	return v.capturer, v.Close
}

// hostVideo is the video of a host, or nil for one whose sessions all stay in
// pictures.
func hostVideo(ctx context.Context, recording bool) *x11Video {
	if recording || onWayland() || os.Getenv("MNET_VIDEO") == "off" {
		return nil
	}
	return newX11Video(ctx)
}

// probeAgain is how old a failed probe is before a session begins another:
// ffmpeg may be installed by then, or a computer that was starting up be less
// busy.
const probeAgain = 5 * time.Minute

// x11Probe is one look at whether ffmpeg can make video here.
type x11Probe struct {
	over chan struct{} // closed when it is over, and the rest set
	// found makes every session's Source, unless err says why there is none.
	found *ffvideo.Source
	err   error
	at    time.Time
}

// x11Video is what the sessions of one host share: the answer to whether
// ffmpeg can make video here, found in the background since it can take 30 s,
// and the ffmpegs that run, one for each session with video.
type x11Video struct {
	ctx    context.Context // ends the probe and every ffmpeg
	cancel context.CancelFunc
	logf   func(string, ...any)
	now    func() time.Time

	mu      sync.Mutex
	probe   *x11Probe // the last one begun
	running map[*ffvideo.Source]bool
	said    map[string]bool // the reasons for no video that the log has
}

func newX11Video(ctx context.Context) *x11Video {
	v := &x11Video{logf: log.Printf, now: time.Now, running: map[*ffvideo.Source]bool{}, said: map[string]bool{}}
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

// begin returns the host's probe, which may still run. It begins one when
// there is none, or when the last one failed probeAgain ago or earlier: never
// two at once.
func (v *x11Video) begin(w, h int) *x11Probe {
	v.mu.Lock()
	defer v.mu.Unlock()
	if last := v.probe; last != nil {
		select {
		case <-last.over:
			if last.err == nil || v.ctx.Err() != nil || v.now().Sub(last.at) < probeAgain {
				return last
			}
		default:
			return last
		}
	}
	p := &x11Probe{over: make(chan struct{})}
	v.probe = p
	go func() {
		defer close(p.over)
		p.found, p.err = ffvideo.NewContext(v.ctx, ffvideo.Options{Platform: "linux", Display: os.Getenv("DISPLAY"), ScreenW: w, ScreenH: h})
		p.at = v.now()
		if p.err != nil && v.ctx.Err() == nil {
			v.explain(p.err)
		}
	}()
	return p
}

// varying is what differs between two runs of ffmpeg that fail for the same
// reason: addresses, process numbers and times.
var varying = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9]+`)

// explain says why the screen goes as pictures, each reason once in the life
// of the host.
func (v *x11Video) explain(err error) {
	why := oneLine(err)
	reason := varying.ReplaceAllString(why, "#")
	v.mu.Lock()
	said := v.said[reason]
	v.said[reason] = true
	v.mu.Unlock()
	if !said {
		v.logf("mnetd: session host: no H.264 video, the screen goes as pictures: %s", why)
	}
}

func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", "; ") }

// start starts an ffmpeg of its own for a session on a screen of w by h. It
// ends with ctx, which is the session's.
func (v *x11Video) start(ctx context.Context, w, h int, codec string, bitrate int) (src *ffvideo.Source, videoW, videoH int, err error) {
	p := v.begin(w, h)
	select {
	case <-p.over:
	default:
		return nil, 0, 0, errVideoProbing // never waited for: pictures now rather than video later
	}
	if p.err != nil {
		return nil, 0, 0, p.err
	}
	if src, err = p.found.ForScreen(ctx, w, h); err == nil {
		// Before the start, which Close must be able to wait for.
		v.mu.Lock()
		v.running[src] = true
		v.mu.Unlock()
		if videoW, videoH, err = src.StartVideo(codec, bitrate); err == nil {
			return src, videoW, videoH, nil
		}
		v.stopped(src)
	}
	if ctx.Err() == nil && v.ctx.Err() == nil {
		v.explain(err)
	}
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
	probe := v.probe
	var running []*ffvideo.Source
	for src := range v.running {
		running = append(running, src)
	}
	v.mu.Unlock()
	if probe != nil {
		<-probe.over
	}
	for _, src := range running {
		src.StopVideo() // killed already by the context: this waits for it
	}
}

// capturer opens the platform's capture, with video when it is an X11 one.
func (v *x11Video) capturer(ctx context.Context, stateDir string) (session.Capturer, error) {
	c, err := newCapturer(stateDir)
	if err != nil {
		return nil, err
	}
	x, ok := c.(*x11Host)
	if !ok {
		return c, nil
	}
	return &x11VideoCapturer{x11Host: x, x11SessionVideo: &x11SessionVideo{host: v, ctx: ctx, w: x.w, h: x.h}}, nil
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
	ctx  context.Context // ends with the session
	w, h int
	src  *ffvideo.Source // from a StartVideo that worked until StopVideo
	size atomic.Uint64   // the video's width and height in 32 bits each, 0 without video
}

func (s *x11SessionVideo) StartVideo(codec string, bitrate int) (int, int, error) {
	src, w, h, err := s.host.start(s.ctx, s.w, s.h, codec, bitrate)
	if err != nil {
		return 0, 0, err
	}
	s.src = src
	s.size.Store(uint64(w)<<32 | uint64(h))
	s.host.logf("mnetd: session host: the screen goes as H.264 video, %dx%d (%s, %s)", w, h, src.Capture(), src.Encoder())
	return w, h, nil
}

func (s *x11SessionVideo) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	u, err := s.src.NextVideo(wait)
	if err != nil && s.ctx.Err() == nil && s.host.ctx.Err() == nil {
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
