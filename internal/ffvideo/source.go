package ffvideo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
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
	// restartTries is how many restarts in a row may fail while the old
	// ffmpeg runs before restarts stop the old one first: the encoder may
	// allow only one session at a time.
	restartTries = 2

	// queueUnits is how many units wait for NextVideo, two seconds' worth.
	// When it is full a unit is dropped, and then every unit until a key.
	queueUnits = 120
	// lagUnits is how many units may wait when a key comes: more, and they
	// are dropped for the key, so that the video is never more than about a
	// keyframe interval behind the screen.
	lagUnits = 4
	// startWait is how long a new ffmpeg has for its first unit, a key. Some
	// hardware encoders take seconds to open.
	startWait = 10 * time.Second
	// startTotal bounds a whole StartVideo, every capture it tries included.
	startTotal = 12 * time.Second
	// fallbackFor is how long a later capture that took over from a failed
	// one is kept before StartVideo tries the first again: what made it fail,
	// a UAC prompt or a display change, may have passed. That retry has
	// retryWait at most, so that a first capture that hangs leaves the one
	// that took over most of startTotal.
	fallbackFor = time.Minute
	retryWait   = 4 * time.Second
	// oneAtATimeFor is how long restarts stop the old ffmpeg first, once
	// restarts made beside it failed. Failures under a passing load must not
	// cost every later restart a gap.
	oneAtATimeFor = 5 * time.Minute

	// One at a time, each restart stops the video for as long as the encoder
	// takes to open, which can be seconds. A cut is worth that: the link does
	// not carry the video. A raise only makes a picture that moves sharper, so
	// it waits until the bitrate asked for has stood still for raiseSteady: it
	// climbs every second while the link is clear, so it has then come to the
	// top, or to where the link shows a queue. The first raise goes halfway, by
	// ratio, and the second the rest, raiseEvery or more after the last start:
	// time for the link to show that it does not carry the first. There is no
	// third until a cut.
	raiseSteady = 5 * time.Second
	raiseEvery  = 15 * time.Second
	raisesMost  = 2
	// raisePercent of the bitrate asked for is what a raise goes to. The first
	// sign of a queue takes the bitrate asked for down to 70 percent, and that
	// alone should not cost another restart.
	raisePercent = 80
	// After a cut, no raise comes for holdAfterCut: a link that swings would
	// have the video stop at every swing. For cutRemembered a raise goes no
	// higher than cutPercent of the bitrate that was too much. The bitrate
	// asked for does not know: it climbs to the top beside an encoder that
	// makes little. Cuts less than holdAfterCut apart are one event: the
	// bitrate before the first of them is what was too much, since the link may
	// have dropped for a moment and carry most of it again.
	//
	// A cut within raiseUndone of a raise undoes it and doubles that time, up to
	// cutRememberedMost, so that a link that never carries more is tried ever
	// more rarely. That is the same minute: a raise a little above what the link
	// carries fills it slowly, and was seen to be cut only after 19 s, so
	// raiseEvery is too short to tell. A raise that has held for a minute was
	// right, and a later cut is news of the link.
	holdAfterCut      = time.Minute
	cutRemembered     = 5 * time.Minute
	cutRememberedMost = 80 * time.Minute
	raiseUndone       = holdAfterCut
	cutPercent        = 70
	// keyAgainOne is keyAgain one at a time: the keyframe that comes by itself
	// is sooner there than a restart's.
	keyAgainOne = 2 * KeyInterval
	// trialWait bounds one trial encode and trialTotal all of NewContext's; the last
	// trialReserve of it is kept for the last encoder, libx264, so that
	// hardware encoders that hang cannot leave it untried. probeWait bounds
	// ffmpeg -encoders.
	trialWait    = 15 * time.Second
	trialTotal   = 30 * time.Second
	trialReserve = 8 * time.Second
	probeWait    = 10 * time.Second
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
	// Prefer names the encoder to try before the others, such as the one that
	// worked last time. One that ffmpeg does not list is ignored.
	Prefer string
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
// screen. Each start runs one ffmpeg process. A restart, for a new bitrate or
// a keyframe, starts a new one and keeps showing the old one's video until
// the new one's first key, then stops the old one; where two cannot run at
// once, it stops the old one first.
//
// Its five methods take turns: each waits for the one in progress, so that
// StopVideo waits for a NextVideo, which returns within about its wait.
type Source struct {
	ffmpeg           string
	ctx              context.Context // ends every ffmpeg
	rateOption       string          // rateFPSMode or rateVsync, whichever ffmpeg knows
	display          string
	screenW, screenH int
	width, height    int    // the video's size
	encoder          string // the first encoder in the platform's order that opened
	captures         []string

	// Seams for tests.
	now        func() time.Time
	startWait  time.Duration
	startTotal time.Duration
	retryWait  time.Duration
	spawned    func(*proc)
	launch     func(ctx context.Context, p *proc, ffmpeg string, args []string) error

	mu         sync.Mutex
	capture    int           // index in captures of the one to try first
	fellBackAt time.Time     // when a later capture took over from one that failed
	cur        *proc         // whose units NextVideo hands out
	next       *proc         // a restart's, until its first key
	held       *unit         // StartVideo's first key, for the first NextVideo
	retired    []*proc       // killed by a switch or a dropped restart, being reaped
	lost       error         // why the video cannot go on, once it cannot
	want       int           // the bitrate last asked for
	startedAt  time.Time     // the last start or restart
	keyAt      time.Time     // the last key handed out, or the last start or restart
	failures   int           // restarts in a row that failed while the old ffmpeg ran
	oneAtATime bool          // restarts stop the old ffmpeg first...
	oneSince   time.Time     // ...since then, for oneAtATimeFor
	steadyWant int           // the bitrate asked for, but for changes below 5 percent...
	steadyAt   time.Time     // ...and since when
	raises     int           // one at a time, raises since the last cut...
	raisedAt   time.Time     // ...and when the last one was
	cutAt      time.Time     // when a restart one at a time last cut the bitrate...
	cutFrom    int           // ...and the bitrate that was too much...
	cutFor     time.Duration // ...which is remembered for so long
	// fallbackRate is the bitrate the ffmpeg that a one-at-a-time restart
	// stopped ran at, until the new one's first key: if the new one fails,
	// video goes on at it.
	fallbackRate int
}

var _ session.VideoSource = (*Source)(nil)

// NewContext finds ffmpeg and the encoder to use: the first, of opts.Prefer and
// then the platform's order, that ffmpeg lists and that opens in a short trial
// encode, all of them within 30 s, the last 8 s of which are kept for the last
// encoder. It fails when there is no ffmpeg or no such encoder, and the screen
// then goes as pictures.
//
// When ctx ends, so does NewContext, and later every ffmpeg the Source runs. A
// StartVideo in progress, NextVideo and every start after that then fail.
// StopVideo is still what waits until the processes are gone.
func NewContext(ctx context.Context, opts Options) (*Source, error) {
	return newWithin(ctx, opts, trialWait, trialTotal, trialReserve)
}

// newWithin is NewContext with each trial encode bounded by each, all of them
// by total, and the last reserve of total kept for the last candidate.
func newWithin(ctx context.Context, opts Options, each, total, reserve time.Duration) (*Source, error) {
	order := encoderOrder(opts.Platform)
	if order == nil {
		return nil, fmt.Errorf("ffvideo: no ffmpeg capture for %q (windows or linux)", opts.Platform)
	}
	if err := checkScreen(opts.ScreenW, opts.ScreenH); err != nil {
		return nil, err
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
	listed, err := listEncoders(ctx, path)
	if err != nil {
		return nil, err
	}
	candidates := usableOrder(opts.Platform, listed)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("ffvideo: ffmpeg lists none of the H.264 encoders %s", strings.Join(order, ", "))
	}
	if i := slices.Index(candidates, opts.Prefer); i > 0 {
		candidates = slices.Insert(slices.Delete(slices.Clone(candidates), i, i+1), 0, opts.Prefer)
	}
	deadline := time.Now().Add(total)
	rateOption := rateFPSMode
	var errs []error
	for i, enc := range candidates {
		left := time.Until(deadline)
		if i < len(candidates)-1 {
			left -= reserve // kept for the last
		}
		if left <= 0 {
			errs = append(errs, fmt.Errorf("%s: not tried within %v", enc, total))
			continue
		}
		wait := min(each, left)
		err := trial(ctx, path, enc, opts.ScreenW, opts.ScreenH, rateOption, wait)
		if err != nil && rateOption == rateFPSMode && unknownOption(err, rateOption) {
			// Before 5.1. It refused at once, so wait is as good as unused.
			rateOption = rateVsync
			err = trial(ctx, path, enc, opts.ScreenW, opts.ScreenH, rateOption, wait)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s := &Source{
			ffmpeg:     path,
			ctx:        ctx,
			rateOption: rateOption,
			display:    display,
			encoder:    enc,
			captures:   captureOrder(opts.Platform),
		}
		return s.sized(opts.ScreenW, opts.ScreenH), nil
	}
	return nil, fmt.Errorf("ffvideo: no H.264 encoder that ffmpeg lists would open: %w", errors.Join(errs...))
}

// ForScreen returns another Source for a screen of w by h pixels, with the
// ffmpeg and encoder of this one and no new probe. A Source runs one video at
// a time: sessions that share a screen together each need their own. It ends
// with ctx, which should be the session's, as well as with this one's context:
// a start that waits for its first picture is then not waited for.
func (s *Source) ForScreen(ctx context.Context, w, h int) (*Source, error) {
	if err := checkScreen(w, h); err != nil {
		return nil, err
	}
	o := s.sized(w, h)
	var cancel context.CancelFunc
	o.ctx, cancel = context.WithCancel(ctx)
	release := context.AfterFunc(s.ctx, cancel)
	context.AfterFunc(o.ctx, func() { release() })
	return o, nil
}

// sized is a copy of s, without what s runs, for a screen of w by h pixels.
func (s *Source) sized(w, h int) *Source {
	o := &Source{
		ffmpeg:     s.ffmpeg,
		ctx:        s.ctx,
		rateOption: s.rateOption,
		display:    s.display,
		screenW:    w,
		screenH:    h,
		encoder:    s.encoder,
		captures:   s.captures,
		now:        time.Now,
		startWait:  startWait,
		startTotal: startTotal,
		retryWait:  retryWait,
		launch:     launchFFmpeg,
	}
	o.width, o.height = VideoSize(w, h)
	return o
}

func checkScreen(w, h int) error {
	if vw, _ := VideoSize(w, h); vw == 0 || w > maxScreen || h > maxScreen {
		return fmt.Errorf("ffvideo: screen size %dx%d", w, h)
	}
	return nil
}

// unknownOption reports whether a run failed because ffmpeg has no such
// option, which it says before it opens anything.
func unknownOption(err error, option string) bool {
	return strings.Contains(err.Error(), "Unrecognized option '"+strings.TrimPrefix(option, "-")+"'")
}

// Encoder is the encoder in use, for a later Options.Prefer.
func (s *Source) Encoder() string { return s.encoder }

// Capture is the capture that the last StartVideo that worked uses, such as
// gdigrab, and before that the one to be tried first. It is "" for a Source
// that NewContext did not make.
func (s *Source) Capture() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.capture >= len(s.captures) {
		return ""
	}
	return s.captures[s.capture]
}

func lookFFmpeg(name string) (string, error) {
	if name == "" {
		name = "ffmpeg"
	}
	return exec.LookPath(name)
}

// listEncoders runs ffmpeg -encoders and reads the video encoders' names.
func listEncoders(ctx context.Context, ffmpeg string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffvideo: ffmpeg -encoders: %w", err)
	}
	return parseEncoders(string(out)), nil
}

// trial encodes a few black pictures with encoder to show that it opens,
// within wait.
func trial(ctx context.Context, ffmpeg, encoder string, w, h int, rateOption string, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, trialArgs(encoder, w, h, defaultBitrate, rateOption)...)
	errOut := &tail{}
	cmd.Stderr = errOut
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: did not finish within %v", encoder, wait)
		}
		return fmt.Errorf("%s: %v%s", encoder, err, errOut.suffix())
	}
	return nil
}

// StartVideo starts ffmpeg at bitrate and returns the video's size. It
// releases whatever ran before, then tries the captures in order until one
// sends its first key, which the first NextVideo returns. It starts from the
// capture that took over when an earlier one failed, for a minute after
// that, and from the first one again later, giving it 4 s then. It waits for
// the key up to 10 s a capture and 12 s in all, as some hardware encoders
// take seconds to open; a viewer waits for the first key anyway. It fails for
// a codec other than h264, or when no capture works in time, and the screen
// then goes as pictures. Each start begins with restarts made beside the
// running ffmpeg.
func (s *Source) StartVideo(codec string, bitrate int) (width, height int, err error) {
	return s.StartVideoContext(s.ctx, codec, bitrate)
}

// StartVideoContext is StartVideo for a viewer who may leave: the start ends
// with ctx too. Video that has started does not, only with the Source's own
// context or StopVideo.
func (s *Source) StartVideoContext(ctx context.Context, codec string, bitrate int) (width, height int, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	s.oneAtATime = false
	s.raises, s.cutAt, s.cutFrom, s.cutFor = 0, time.Time{}, 0, cutRemembered
	if !strings.EqualFold(codec, "h264") {
		return 0, 0, fmt.Errorf("ffvideo: codec %q, only h264", codec)
	}
	if bitrate <= 0 {
		bitrate = defaultBitrate
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, fmt.Errorf("ffvideo: not started: %w", err)
	}
	last := s.capture
	retrying := false // the first capture again, after a later one took over
	if s.capture > 0 && s.now().Sub(s.fellBackAt) >= fallbackFor {
		s.capture, retrying = 0, true
	}
	from := s.capture
	deadline := time.Now().Add(s.startTotal)
	var errs []error
	for i := from; i < len(s.captures); i++ {
		left := time.Until(deadline)
		if left <= 0 {
			errs = append(errs, fmt.Errorf("ffvideo: %s not tried: no picture within %v", s.captures[i], s.startTotal))
			break
		}
		wait := min(s.startWait, left)
		if retrying && i == 0 {
			wait = min(wait, s.retryWait)
		}
		p, err := s.spawn(s.captures[i], bitrate)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		first, err := p.firstKey(ctx, wait)
		if err != nil {
			p.stop()
			errs = append(errs, err)
			if ctx.Err() != nil {
				s.capture = last
				break // not the capture's fault: another one would not do better
			}
			continue
		}
		now := s.now()
		if i > from {
			s.fellBackAt = now
		}
		s.capture = i
		p.keyed = true
		s.cur, s.held, s.want = p, &first, bitrate
		s.startedAt, s.keyAt = now, now
		s.steadyWant, s.steadyAt = bitrate, now
		return s.width, s.height, nil
	}
	return 0, 0, errors.Join(errs...)
}

// NextVideo returns the next unit, or an empty one when none comes within
// about wait. It fails once ffmpeg has ended by itself or a restart could not
// go on, and before a start. First it makes a restart that was put off: a
// bitrate change that came too soon, or a keyframe that dropped units call
// for.
func (s *Source) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return session.VideoUnit{}, errNotStarted
	}
	if err := s.failure(); err != nil {
		return session.VideoUnit{}, err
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
		// The restart's ffmpeg first: once its key is there, it takes over.
		if n := s.next; n != nil {
			select {
			case u := <-n.units:
				if u.key {
					return s.switchNext(u), nil
				}
				continue
			default:
			}
			if n.ended() || time.Since(n.started) >= s.startWait {
				s.restartFailed()
				continue
			}
		}
		if err := s.failure(); err != nil {
			return session.VideoUnit{}, err
		}
		var nextUnits <-chan unit
		var nextDone <-chan struct{}
		if s.next != nil {
			nextUnits, nextDone = s.next.units, s.next.done
		}
		select {
		case u := <-nextUnits:
			if u.key {
				return s.switchNext(u), nil
			}
		case <-nextDone: // seen at the top of the loop
		case <-s.cur.done: // likewise
		case u := <-s.cur.units:
			if !u.key && !s.cur.keyed {
				continue // a restart that stopped the old ffmpeg first begins at its key
			}
			if u.key {
				s.cur.keyed = true
				s.keyAt = s.now()
				s.fallbackRate = 0 // a one-at-a-time restart that worked
			}
			return session.VideoUnit{Data: u.data, Key: u.key}, nil
		case <-timer.C:
			return session.VideoUnit{}, nil
		}
	}
}

// SetBitrate restarts ffmpeg at bitrate if it is 30% or more from the one
// ffmpeg runs at, and the last start was 5 s ago or more. Otherwise the
// bitrate waits: NextVideo makes the restart once the 5 s have passed, if
// the bitrate asked for last is still that far off. Where only one ffmpeg can
// run at a time, a raise waits longer: see nextBitrate.
func (s *Source) SetBitrate(bitrate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || bitrate <= 0 {
		return
	}
	s.want = bitrate
	if apart(bitrate, s.steadyWant, 5) {
		s.steadyWant, s.steadyAt = bitrate, s.now()
	}
	s.bitrateLocked()
}

// RequestKeyFrame restarts ffmpeg, which begins with a keyframe, if no key
// came in the last 2 s, or 4 s where only one ffmpeg can run at a time.
// Otherwise the next keyframe is less than KeyInterval away.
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

// stopLocked halts every process first and then waits for them, so that it
// takes as long as the slowest, not all of them added up.
func (s *Source) stopLocked() {
	all := append([]*proc{s.cur, s.next}, s.retired...)
	for _, p := range all {
		if p != nil {
			p.halt()
		}
	}
	for _, p := range all {
		if p != nil {
			<-p.done
		}
	}
	s.cur, s.next, s.retired, s.held, s.lost = nil, nil, nil, nil, nil
	s.failures, s.fallbackRate = 0, 0
}

// failure is why the video cannot go on, or nil. When the ffmpeg of a
// one-at-a-time restart fails before its first key, video goes on at the
// bitrate that ran before instead, once.
func (s *Source) failure() error {
	if s.lost != nil {
		return s.lost
	}
	ended := s.cur.ended()
	if !ended && (s.cur.keyed || time.Since(s.cur.started) < s.startWait) {
		return nil
	}
	err := fmt.Errorf("ffvideo: ffmpeg (%s) sent no picture within %v of a restart", s.cur.capture, s.startWait)
	if ended {
		err = s.cur.endErr()
	}
	if !s.cur.keyed && s.fallbackRate > 0 && s.restoreLocked() {
		return nil
	}
	s.dropNext()
	s.lost = err
	return err
}

// restoreLocked stops the ffmpeg of a one-at-a-time restart that failed and
// starts one at fallbackRate, the bitrate that ran before: the one asked for
// may be one the encoder refuses, or the failure may pass. That bitrate is
// then the one asked for, so the refused one is not tried every 5 s. It
// reports whether the new ffmpeg started.
func (s *Source) restoreLocked() bool {
	rate := s.fallbackRate
	s.fallbackRate = 0
	s.cur.stop() // one at a time: it must be gone first
	p, err := s.spawn(s.captures[s.capture], rate)
	if err != nil {
		return false
	}
	s.cur, s.want = p, rate
	now := s.now()
	s.startedAt, s.keyAt = now, now
	return true
}

// restartable reports whether a restart may begin: none is under way, and
// the running ffmpeg is sending video.
func (s *Source) restartable() bool {
	return s.next == nil && s.lost == nil && s.cur.keyed && !s.cur.ended()
}

func (s *Source) bitrateLocked() {
	if !s.restartable() {
		return
	}
	now, have := s.now(), s.cur.bitrate
	rate := s.nextBitrate(now)
	if !farApart(rate, have) || now.Sub(s.startedAt) < restartEvery {
		return
	}
	s.restartLocked(rate)
}

// nextBitrate is the bitrate that ffmpeg should run at now: the one asked for,
// unless a raise to it would stop the video. Then it is the one ffmpeg runs
// at, until it is time for one big step.
func (s *Source) nextBitrate(now time.Time) int {
	s.lapse(now)
	have := s.cur.bitrate
	if !s.oneAtATime || s.want <= have {
		return s.want
	}
	if s.raises >= raisesMost || now.Sub(s.steadyAt) < raiseSteady || now.Sub(s.startedAt) < raiseEvery {
		return have
	}
	goal := int64(s.want) * raisePercent / 100
	if !s.cutAt.IsZero() {
		since := now.Sub(s.cutAt)
		if since < holdAfterCut {
			return have
		}
		if since < s.cutFor {
			goal = min(goal, int64(s.cutFrom)*cutPercent/100)
		}
	}
	if s.raises == 0 {
		if half := int(math.Sqrt(float64(have) * float64(goal))); farApart(half, have) {
			return half
		}
	}
	return max(int(goal), have)
}

func (s *Source) keyLocked() {
	if !s.restartable() {
		return
	}
	now := s.now()
	s.lapse(now)
	again, rate := keyAgain, s.want
	if s.oneAtATime {
		again, rate = keyAgainOne, min(s.want, s.cur.bitrate)
	}
	if now.Sub(s.keyAt) >= again {
		s.restartLocked(rate)
	}
}

// lapse ends one at a time after oneAtATimeFor.
func (s *Source) lapse(now time.Time) {
	if s.oneAtATime && now.Sub(s.oneSince) >= oneAtATimeFor {
		s.oneAtATime, s.failures, s.raises = false, 0, 0
	}
}

// restartLocked starts a new ffmpeg at rate. The running one goes on until the
// new one's first key, or, one at a time, stops first. A restart that does not
// start is not tried again before its time comes round again.
func (s *Source) restartLocked(rate int) {
	now := s.now()
	s.startedAt, s.keyAt = now, now
	capture := s.captures[s.capture]
	if !s.oneAtATime {
		if p, err := s.spawn(capture, rate); err == nil {
			s.next = p
		}
		return
	}
	switch have := s.cur.bitrate; {
	case rate > have:
		s.raises++
		s.raisedAt = now
	case farApart(rate, have):
		if s.raises > 0 && now.Sub(s.raisedAt) <= raiseUndone {
			s.cutFor = min(2*s.cutFor, cutRememberedMost)
		}
		if s.cutAt.IsZero() || now.Sub(s.cutAt) >= holdAfterCut {
			s.cutFrom = have
		}
		s.raises, s.cutAt = 0, now
	}
	s.cur.stop()
	s.fallbackRate = s.cur.bitrate
	p, err := s.spawn(capture, rate)
	if err != nil {
		if !s.restoreLocked() {
			s.lost = err
		}
		return
	}
	s.cur = p
}

// restartFailed drops a restart's ffmpeg that ended or sent no key in time,
// while the old one goes on. After restartTries of them in a row, restarts
// stop the old ffmpeg first, for oneAtATimeFor or until the next start: a
// short gap is better than a bitrate never applied.
func (s *Source) restartFailed() {
	s.dropNext()
	if s.cur.ended() {
		return
	}
	if s.failures++; s.failures >= restartTries && !s.oneAtATime {
		s.oneAtATime, s.oneSince = true, s.now()
	}
}

// switchNext makes the restart's ffmpeg the running one from its first key
// on, and stops the old one. Units the old one made after that are never
// handed out.
func (s *Source) switchNext(first unit) session.VideoUnit {
	old := s.cur
	s.cur, s.next = s.next, nil
	s.cur.keyed = true
	s.keyAt = s.now()
	s.failures = 0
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
func farApart(want, have int) bool { return apart(want, have, restartPercent) }

// apart reports whether want is percent or more of have away from it.
func apart(want, have, percent int) bool {
	d := int64(want) - int64(have)
	if d < 0 {
		d = -d
	}
	return d*100 >= int64(percent)*int64(have)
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
	end      func() error // kills the process
	wait     func() error // reaps it
	out      io.ReadCloser
	capture  string
	bitrate  int
	started  time.Time // for startWait, in real time
	units    chan unit
	done     chan struct{} // closed once the process is reaped and the reader is over
	overflow atomic.Bool   // a unit was dropped: a key is needed
	errOut   *tail
	killOnce sync.Once
	keyed    bool // a key of it was handed out; under the Source's mu

	// Set by the reader before done closes.
	readErr error
	waitErr error
}

// spawn starts ffmpeg on a capture at bitrate.
func (s *Source) spawn(capture string, bitrate int) (*proc, error) {
	args := captureArgs(capture, s.encoder, s.screenW, s.screenH, bitrate, s.display, s.rateOption)
	if args == nil {
		return nil, fmt.Errorf("ffvideo: no arguments for %s with %s", capture, s.encoder)
	}
	p := &proc{
		capture: capture,
		bitrate: bitrate,
		units:   make(chan unit, queueUnits),
		done:    make(chan struct{}),
		errOut:  &tail{},
	}
	if err := s.launch(s.ctx, p, s.ffmpeg, args); err != nil {
		return nil, fmt.Errorf("ffvideo: start ffmpeg (%s): %w", capture, err)
	}
	p.started = time.Now()
	go p.read()
	if s.spawned != nil {
		s.spawned(p)
	}
	return p, nil
}

// launchFFmpeg starts the ffmpeg of p, which ends with ctx.
func launchFFmpeg(ctx context.Context, p *proc, ffmpeg string, args []string) error {
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stderr = p.errOut
	cmd.WaitDelay = waitDelay
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd, p.out, p.end, p.wait = cmd, out, cmd.Process.Kill, cmd.Wait
	return nil
}

// read queues the units of ffmpeg's output. It never blocks on the queue. A
// key that finds more than lagUnits waiting replaces them, so the video does
// not fall behind the screen. A unit that finds the queue full is dropped,
// together with every one after it until a key, since they could not be
// decoded.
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
		if key && len(p.units) > lagUnits {
			for len(p.units) > 0 {
				select {
				case <-p.units:
				default:
				}
			}
		}
		select {
		case p.units <- unit{data, key}:
			gap = false
		default:
			// Full, so not a key: a key found room above.
			gap = true
			p.overflow.Store(true)
		}
	}
	// An output that ended or that the splitter refused: ffmpeg must not be
	// left running into a pipe nobody reads.
	p.kill()
	p.waitErr = p.wait()
	close(p.done)
}

func (p *proc) kill() {
	p.killOnce.Do(func() { _ = p.end() })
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

// firstKey waits for the process's first key. It ends with ctx itself, not
// only with the process that ctx kills, whose output a child of it may hold.
func (p *proc) firstKey(ctx context.Context, wait time.Duration) (unit, error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case u := <-p.units:
			if u.key {
				return u, nil
			}
		case <-ctx.Done():
			return unit{}, fmt.Errorf("ffvideo: ffmpeg (%s) stopped before its first picture: %w", p.capture, ctx.Err())
		case <-p.done:
			if ctx.Err() != nil {
				continue // the context killed it
			}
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
