package ffvideo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/h264"
	"fintex.au/mnet/internal/session"
)

const (
	// restartPercent is how far, in percent of the bitrate ffmpeg runs at, a
	// new bitrate must be to restart ffmpeg with it.
	restartPercent = 30
	// restartEvery is the least time between a start and a restart made for
	// a new bitrate. A change that comes sooner waits for it.
	restartEvery = 5 * time.Second
	// keyAgain is how long without a keyframe it takes for RequestKeyFrame
	// to restart ffmpeg. Within it, the keyframe every KeyInterval comes soon
	// enough. A start counts as a keyframe: its first unit is one.
	keyAgain = 2 * time.Second

	// queueUnits is how many units wait for NextVideo, two seconds' worth.
	// When it is full a unit is dropped, and then every unit until a key.
	queueUnits = 120
	// startWait is how long a new ffmpeg has for its first unit, a key. Some
	// hardware encoders take seconds to open.
	startWait = 10 * time.Second
	// trialWait bounds a trial encode, and probeWait ffmpeg -encoders.
	trialWait = 15 * time.Second
	probeWait = 10 * time.Second
	// waitDelay is how long a killed ffmpeg's error output may stay open, as
	// when a launcher's child holds it, before it is closed from this side.
	waitDelay = 500 * time.Millisecond
	// stderrKeep is how much of ffmpeg's error output is kept for messages.
	stderrKeep = 2048
	// defaultBitrate is for a StartVideo without a bitrate.
	defaultBitrate = 2_000_000
)

var errNotStarted = errors.New("ffvideo: video not started")

// Options say which ffmpeg to run and what it captures.
type Options struct {
	// FFmpeg is the ffmpeg program: a path, or a name looked up on PATH.
	// Empty means "ffmpeg".
	FFmpeg string
	// Platform is windows or linux. It chooses the captures and encoders.
	Platform string
	// Display is the X display that x11grab captures on linux; empty means
	// $DISPLAY. It is not used on windows.
	Display string
	// ScreenW and ScreenH are the screen's size in pixels: the primary
	// monitor's on windows, the X screen's on linux.
	ScreenW, ScreenH int
}

// Source is a session.VideoSource that runs ffmpeg to capture and encode the
// screen. Each start runs one ffmpeg process; a restart, for a new bitrate or
// a keyframe, starts a new one and keeps showing the old one's video until
// the new one's first key, then stops the old one.
//
// Its five methods take turns: each waits for the one in progress, so that
// StopVideo waits for a NextVideo, which returns within about its wait.
type Source struct {
	ffmpeg           string
	display          string
	screenW, screenH int
	width, height    int    // the video's size
	encoder          string // the first encoder in the platform's order that opened
	captures         []string
	capture          int // index in captures of the one to try first

	// Seams for tests.
	now       func() time.Time
	startWait time.Duration
	spawned   func(*proc)

	mu        sync.Mutex
	cur       *proc     // whose units NextVideo hands out
	next      *proc     // a restart's, until its first key
	held      *unit     // StartVideo's first key, for the first NextVideo
	retired   []*proc   // killed by a switch or a dropped restart, being reaped
	want      int       // the bitrate last asked for
	startedAt time.Time // the last start or restart
	keyAt     time.Time // the last key handed out, or the last start or restart
}

var _ session.VideoSource = (*Source)(nil)

// Available reports the first H.264 encoder in this platform's order that
// ffmpeg lists in ffmpeg -hide_banner -encoders. Being listed shows the
// encoder was built in, not that the computer has its hardware: New tries
// them.
func Available(ffmpeg string) (encoder string, ok bool) {
	return available(ffmpeg, runtime.GOOS)
}

func available(ffmpeg, platform string) (string, bool) {
	path, err := lookFFmpeg(ffmpeg)
	if err != nil {
		return "", false
	}
	listed, err := listEncoders(path)
	if err != nil {
		return "", false
	}
	if order := usableOrder(platform, listed); len(order) > 0 {
		return order[0], true
	}
	return "", false
}

// New finds ffmpeg and the encoder to use: the first in the platform's order
// that ffmpeg lists and that opens in a short trial encode. It fails when
// there is no ffmpeg or no such encoder, and the screen then goes as
// pictures.
func New(opts Options) (*Source, error) {
	order := encoderOrder(opts.Platform)
	if order == nil {
		return nil, fmt.Errorf("ffvideo: no ffmpeg capture for %q (windows or linux)", opts.Platform)
	}
	w, h := videoSize(opts.ScreenW, opts.ScreenH)
	if w == 0 || opts.ScreenW > maxScreen || opts.ScreenH > maxScreen {
		return nil, fmt.Errorf("ffvideo: screen size %dx%d", opts.ScreenW, opts.ScreenH)
	}
	display := opts.Display
	if opts.Platform == "linux" && display == "" {
		display = os.Getenv("DISPLAY")
		if display == "" {
			return nil, errors.New("ffvideo: no X display to capture")
		}
	}
	path, err := lookFFmpeg(opts.FFmpeg)
	if err != nil {
		return nil, fmt.Errorf("ffvideo: ffmpeg not found; install it for H.264 video, the screen goes as pictures without it: %w", err)
	}
	listed, err := listEncoders(path)
	if err != nil {
		return nil, err
	}
	candidates := usableOrder(opts.Platform, listed)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("ffvideo: ffmpeg lists none of the H.264 encoders %s", strings.Join(order, ", "))
	}
	var errs []error
	for _, enc := range candidates {
		if err := trial(path, enc, opts.ScreenW, opts.ScreenH); err != nil {
			errs = append(errs, err)
			continue
		}
		return &Source{
			ffmpeg:    path,
			display:   display,
			screenW:   opts.ScreenW,
			screenH:   opts.ScreenH,
			width:     w,
			height:    h,
			encoder:   enc,
			captures:  captureOrder(opts.Platform),
			now:       time.Now,
			startWait: startWait,
		}, nil
	}
	return nil, fmt.Errorf("ffvideo: no H.264 encoder that ffmpeg lists would open: %w", errors.Join(errs...))
}

func lookFFmpeg(name string) (string, error) {
	if name == "" {
		name = "ffmpeg"
	}
	return exec.LookPath(name)
}

// listEncoders runs ffmpeg -encoders and reads the video encoders' names.
func listEncoders(ffmpeg string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffvideo: ffmpeg -encoders: %w", err)
	}
	return parseEncoders(string(out)), nil
}

// trial encodes a few black pictures with encoder to show that it opens.
func trial(ffmpeg, encoder string, w, h int) error {
	ctx, cancel := context.WithTimeout(context.Background(), trialWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, trialArgs(encoder, w, h, defaultBitrate)...)
	errOut := &tail{}
	cmd.Stderr = errOut
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %v%s", encoder, err, errOut.suffix())
	}
	return nil
}

// StartVideo starts ffmpeg at bitrate and returns the video's size. It
// releases whatever ran before, then tries the captures in order, from the
// last one that worked, until one sends its first key, which the first
// NextVideo returns. It waits for that key up to 10 s for each capture, as
// some hardware encoders take seconds to open; a viewer waits for the first
// key anyway. It fails for a codec other than h264, or when no capture
// works, and the screen then goes as pictures.
func (s *Source) StartVideo(codec string, bitrate int) (width, height int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	if !strings.EqualFold(codec, "h264") {
		return 0, 0, fmt.Errorf("ffvideo: codec %q, only h264", codec)
	}
	if bitrate <= 0 {
		bitrate = defaultBitrate
	}
	var errs []error
	for i := s.capture; i < len(s.captures); i++ {
		p, err := s.spawn(s.captures[i], bitrate)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		first, err := p.firstKey(s.startWait)
		if err != nil {
			p.stop()
			errs = append(errs, err)
			continue
		}
		s.capture = i // for good: a capture that failed before this one is not tried again
		s.cur, s.held, s.want = p, &first, bitrate
		now := s.now()
		s.startedAt, s.keyAt = now, now
		return s.width, s.height, nil
	}
	return 0, 0, errors.Join(errs...)
}

// NextVideo returns the next unit, or an empty one when none comes within
// about wait. It fails once ffmpeg has ended by itself, or before a start.
// First it makes a restart that was put off: a bitrate change that came too
// soon, or a keyframe that dropped units call for.
func (s *Source) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return session.VideoUnit{}, errNotStarted
	}
	if s.cur.ended() {
		s.dropNext()
		return session.VideoUnit{}, s.cur.endErr()
	}
	if s.held != nil {
		u := *s.held
		s.held = nil
		return session.VideoUnit{Data: u.data, Key: u.key}, nil
	}
	if s.cur.overflow.Swap(false) {
		s.keyLocked()
	}
	s.bitrateLocked()

	timer := time.NewTimer(max(wait, time.Millisecond))
	defer timer.Stop()
	for {
		var nextUnits <-chan unit
		var nextDone <-chan struct{}
		if n := s.next; n != nil {
			if time.Since(n.started) >= s.startWait {
				s.dropNext() // it never sent its first key
				continue
			}
			nextUnits, nextDone = n.units, n.done
		}
		select {
		case u := <-nextUnits:
			if u.key {
				return s.switchNext(u), nil
			}
		case <-nextDone:
			s.dropNext() // the restart failed: the running ffmpeg goes on
		case u := <-s.cur.units:
			if u.key {
				s.keyAt = s.now()
			}
			return session.VideoUnit{Data: u.data, Key: u.key}, nil
		case <-s.cur.done:
			s.dropNext()
			return session.VideoUnit{}, s.cur.endErr()
		case <-timer.C:
			return session.VideoUnit{}, nil
		}
	}
}

// SetBitrate restarts ffmpeg at bitrate if it is 30% or more from the one
// ffmpeg runs at, and the last start was 5 s ago or more. Otherwise the
// bitrate waits: NextVideo makes the restart once the 5 s have passed, if
// the bitrate asked for last is still that far off.
func (s *Source) SetBitrate(bitrate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || bitrate <= 0 {
		return
	}
	s.want = bitrate
	s.bitrateLocked()
}

// RequestKeyFrame restarts ffmpeg, which begins with a keyframe, if no key
// came in the last 2 s. Otherwise the next keyframe is less than KeyInterval
// away.
func (s *Source) RequestKeyFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil {
		s.keyLocked()
	}
}

// StopVideo stops ffmpeg and waits until every process it started is gone.
// It does nothing when no video runs.
func (s *Source) StopVideo() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *Source) stopLocked() {
	s.held = nil
	for _, p := range []*proc{s.next, s.cur} {
		if p != nil {
			p.stop()
		}
	}
	s.next, s.cur = nil, nil
	for _, p := range s.retired {
		<-p.done
	}
	s.retired = nil
}

func (s *Source) bitrateLocked() {
	if s.next != nil || s.cur.ended() || !farApart(s.want, s.cur.bitrate) {
		return
	}
	if s.now().Sub(s.startedAt) >= restartEvery {
		s.restartLocked()
	}
}

func (s *Source) keyLocked() {
	if s.next != nil || s.cur.ended() {
		return
	}
	if s.now().Sub(s.keyAt) >= keyAgain {
		s.restartLocked()
	}
}

// restartLocked starts a new ffmpeg at the bitrate asked for last. The
// running one goes on until the new one's first key. A restart that does not
// start is not tried again before its time comes round again.
func (s *Source) restartLocked() {
	now := s.now()
	s.startedAt, s.keyAt = now, now
	if p, err := s.spawn(s.captures[s.capture], s.want); err == nil {
		s.next = p
	}
}

// switchNext makes the restart's ffmpeg the running one from its first key
// on, and stops the old one. Units the old one made after that are never
// handed out.
func (s *Source) switchNext(first unit) session.VideoUnit {
	old := s.cur
	s.cur, s.next = s.next, nil
	s.keyAt = s.now()
	s.retire(old)
	return session.VideoUnit{Data: first.data, Key: true}
}

func (s *Source) dropNext() {
	if s.next != nil {
		s.retire(s.next)
		s.next = nil
	}
}

// retire kills a process and leaves it to be reaped in the background, so
// that NextVideo does not wait for it; StopVideo does.
func (s *Source) retire(p *proc) {
	p.halt()
	kept := s.retired[:0]
	for _, r := range s.retired {
		if !r.ended() {
			kept = append(kept, r)
		}
	}
	s.retired = append(kept, p)
}

// farApart reports whether want is restartPercent or more away from have.
func farApart(want, have int) bool {
	d := int64(want) - int64(have)
	if d < 0 {
		d = -d
	}
	return d*100 >= int64(restartPercent)*int64(have)
}

// unit is one access unit from the splitter.
type unit struct {
	data []byte
	key  bool
}

// proc is one ffmpeg process. Its reader goroutine cuts the output into
// units, queues them, and when the output ends waits for the process and
// closes done.
type proc struct {
	cmd      *exec.Cmd
	out      io.ReadCloser
	capture  string
	bitrate  int
	started  time.Time // for startWait, in real time
	units    chan unit
	done     chan struct{} // closed once the process is reaped and the reader is over
	overflow atomic.Bool   // a unit was dropped: a key is needed
	errOut   *tail
	killOnce sync.Once

	// Set by the reader before done closes.
	readErr error
	waitErr error
}

// spawn starts ffmpeg on a capture at bitrate.
func (s *Source) spawn(capture string, bitrate int) (*proc, error) {
	args := captureArgs(capture, s.encoder, s.screenW, s.screenH, bitrate, s.display)
	if args == nil {
		return nil, fmt.Errorf("ffvideo: no arguments for %s with %s", capture, s.encoder)
	}
	cmd := exec.Command(s.ffmpeg, args...)
	p := &proc{
		cmd:     cmd,
		capture: capture,
		bitrate: bitrate,
		units:   make(chan unit, queueUnits),
		done:    make(chan struct{}),
		errOut:  &tail{},
	}
	cmd.Stderr = p.errOut
	cmd.WaitDelay = waitDelay
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffvideo: start ffmpeg (%s): %w", capture, err)
	}
	p.out, p.started = out, time.Now()
	go p.read()
	if s.spawned != nil {
		s.spawned(p)
	}
	return p, nil
}

// read queues the units of ffmpeg's output. It never blocks on the queue:
// when it is full, a key replaces what waits there, and any other unit is
// dropped together with every one after it until a key, since they could not
// be decoded.
func (p *proc) read() {
	sp := h264.NewSplitter(p.out)
	gap := false
	for {
		data, key, err := sp.Next()
		if err != nil {
			p.readErr = err
			break
		}
		if gap && !key {
			continue
		}
		select {
		case p.units <- unit{data, key}:
			gap = false
			continue
		default:
		}
		if !key {
			gap = true
			p.overflow.Store(true)
			continue
		}
		for len(p.units) > 0 {
			select {
			case <-p.units:
			default:
			}
		}
		p.units <- unit{data, key} // the only sender: there is room now
		gap = false
	}
	// An output that ended or that the splitter refused: ffmpeg must not be
	// left running into a pipe nobody reads.
	p.kill()
	p.waitErr = p.cmd.Wait()
	close(p.done)
}

func (p *proc) kill() {
	p.killOnce.Do(func() { _ = p.cmd.Process.Kill() })
}

// halt kills ffmpeg and closes its output, which ends the reader even when
// something else holds the output open, such as the child of a launcher that
// stands in for ffmpeg. That child's next write then fails, and it ends too.
func (p *proc) halt() {
	p.kill()
	_ = p.out.Close()
}

// stop halts ffmpeg and waits until it is reaped: at most waitDelay after it
// ended.
func (p *proc) stop() {
	p.halt()
	<-p.done
}

func (p *proc) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// firstKey waits for the process's first key.
func (p *proc) firstKey(wait time.Duration) (unit, error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case u := <-p.units:
			if u.key {
				return u, nil
			}
		case <-p.done:
			return unit{}, p.endErr()
		case <-t.C:
			return unit{}, fmt.Errorf("ffvideo: ffmpeg (%s) sent no picture within %v", p.capture, wait)
		}
	}
}

// endErr says why a process ended by itself. It is called after done.
func (p *proc) endErr() error {
	why := p.waitErr
	if p.readErr != nil && p.readErr != io.EOF {
		why = p.readErr
	}
	if why == nil {
		why = errors.New("its output closed")
	}
	return fmt.Errorf("ffvideo: ffmpeg (%s) ended: %v%s", p.capture, why, p.errOut.suffix())
}

// tail keeps the end of what is written to it.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, b...)
	if len(t.b) > stderrKeep {
		t.b = append(t.b[:0], t.b[len(t.b)-stderrKeep:]...)
	}
	return len(b), nil
}

// suffix is ": " and the kept lines joined by "; ", or "" when nothing came.
func (t *tail) suffix() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var lines []string
	for _, l := range bytes.Split(t.b, []byte("\n")) {
		if l = bytes.TrimSpace(l); len(l) > 0 {
			lines = append(lines, string(l))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, "; ")
}
