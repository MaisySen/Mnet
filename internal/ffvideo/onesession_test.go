package ffvideo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"fintex.au/mnet/internal/session"
)

// oneSession is an encoder that opens one session at a time and takes a while
// to give its first picture. It stands in for ffmpeg inside the test, so that
// minutes of a session pass in the time of a synctest bubble.
type oneSession struct {
	opens time.Duration // from the start to the first picture
	many  bool          // two sessions may be open together

	mu     sync.Mutex
	begin  time.Time
	open   int
	starts []encoderStart // the ones that got the encoder
	failed int
}

type encoderStart struct {
	at   time.Duration
	rate int
}

func (e *oneSession) launch(_ context.Context, p *proc, _ string, _ []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, w := io.Pipe()
	quit := make(chan struct{})
	ended := make(chan error, 1)
	var once sync.Once
	p.out = r
	p.end = func() error { once.Do(func() { close(quit) }); return nil }
	p.wait = func() error { return <-ended }
	free := e.many || e.open == 0
	if free {
		e.open++
		e.starts = append(e.starts, encoderStart{time.Since(e.begin), p.bitrate})
	} else {
		e.failed++
	}
	go func() {
		err := errors.New("no encoder session free")
		if free {
			err = e.encode(w, quit, p.bitrate)
			e.mu.Lock()
			e.open--
			e.mu.Unlock()
		}
		w.Close()
		ended <- err
	}()
	return nil
}

// encode writes 60 pictures a second that fill the bitrate, a keyframe of six
// times a picture's size every KeyInterval.
func (e *oneSession) encode(w io.Writer, quit chan struct{}, bitrate int) error {
	select {
	case <-time.After(e.opens):
	case <-quit:
		return errors.New("killed")
	}
	const every = FrameRate * int(KeyInterval/time.Second)
	picture := bitrate / 8 * int(KeyInterval/time.Second) / (every + 5)
	tick := time.NewTicker(time.Second / FrameRate)
	defer tick.Stop()
	for n := 0; ; n++ {
		var b []byte
		nal := func(size int, head ...byte) {
			b = append(append(b, 0, 0, 0, 1), head...)
			for range size {
				b = append(b, 0xff)
			}
		}
		if n%every == 0 {
			nal(0, 0x67, 0x42, 0xc0, 0x1f, 0xda, 0x01, 0x40, 0x16, 0xe8)
			nal(0, 0x68, 0xce, 0x3c, 0x80)
			nal(6*picture, 0x65, 0x88)
		} else {
			nal(picture, 0x41, 0x9a)
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		select {
		case <-tick.C:
		case <-quit:
			return errors.New("killed")
		}
	}
}

// oneWay is one direction of a link: what is written arrives after delay,
// at the rate (bits a second, by the time since the start) of that moment.
type oneWay struct {
	mu     sync.Mutex
	cond   *sync.Cond
	b      []byte
	begin  time.Time
	rate   func(time.Duration) int
	closed bool
}

func newOneWay(rate func(time.Duration) int) *oneWay {
	l := &oneWay{begin: time.Now(), rate: rate}
	l.cond = sync.NewCond(&l.mu)
	return l
}

func (l *oneWay) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, io.ErrClosedPipe
	}
	l.b = append(l.b, b...)
	l.cond.Broadcast()
	return len(b), nil
}

func (l *oneWay) Read(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for !l.closed && len(l.b) == 0 {
		l.cond.Wait()
	}
	if l.closed {
		return 0, io.EOF
	}
	n := copy(b[:min(len(b), 1400)], l.b)
	l.b = l.b[n:]
	if l.rate != nil {
		took := time.Duration(n) * 8 * time.Second / time.Duration(l.rate(time.Since(l.begin)))
		l.mu.Unlock()
		time.Sleep(took)
		l.mu.Lock()
	}
	return n, nil
}

func (l *oneWay) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	l.cond.Broadcast()
}

type linkEnd struct {
	net.Conn
	in, out       *oneWay
	local, remote net.Addr
}

func (c *linkEnd) Read(b []byte) (int, error)         { return c.in.Read(b) }
func (c *linkEnd) Write(b []byte) (int, error)        { return c.out.Write(b) }
func (c *linkEnd) Close() error                       { c.in.Close(); c.out.Close(); return nil }
func (c *linkEnd) LocalAddr() net.Addr                { return c.local }
func (c *linkEnd) RemoteAddr() net.Addr               { return c.remote }
func (c *linkEnd) SetDeadline(t time.Time) error      { return nil }
func (c *linkEnd) SetReadDeadline(t time.Time) error  { return nil }
func (c *linkEnd) SetWriteDeadline(t time.Time) error { return nil }

// watched is what the viewer of one session saw.
type watched struct {
	gaps   int           // times no video came for half a second or more
	dark   time.Duration // how long those lasted in all
	starts []encoderStart
	failed int
	bits   int // received over the whole session
}

// watch runs a whole session, the host's own video loop and a viewer, for
// long over a link of rate, with the encoder enc.
func watch(t *testing.T, enc *oneSession, long time.Duration, rate func(time.Duration) int, opts session.HostOptions) (seen watched) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		src := (&Source{ctx: ctx, encoder: "h264_qsv", captures: captureOrder("windows"), rateOption: rateFPSMode}).sized(1920, 1080)
		src.launch = enc.launch
		enc.begin = time.Now()

		down, up := newOneWay(rate), newOneWay(nil)
		h := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 1), Port: 5909}
		v := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 2), Port: 40000}
		hostEnd := &linkEnd{in: up, out: down, local: h, remote: v}
		viewerEnd := &linkEnd{in: down, out: up, local: v, remote: h}

		hosted := make(chan *session.Host, 1)
		go func() {
			m, err := session.Accept(hostEnd, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" })
			if err != nil {
				hosted <- nil
				return
			}
			hosted <- session.ServeHostWithOptions(m, screenOnly{src}, nil, 15, opts)
		}()
		m, _, err := session.DialHello(viewerEnd, "viewer", nil, session.Hello{Codecs: []string{"h264"}})
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var last time.Time
		session.ConnectViewerWithOptions(m, session.ViewerOptions{OnVideo: func(fr session.ScreenFrame) {
			mu.Lock()
			defer mu.Unlock()
			now := time.Now()
			if d := now.Sub(last); !last.IsZero() && d >= 500*time.Millisecond {
				seen.gaps++
				seen.dark += d
				t.Logf("%6.1fs no video for %v", now.Sub(enc.begin).Seconds(), d.Round(10*time.Millisecond))
			}
			last = now
			seen.bits += 8 * len(fr.Video)
		}})
		host := <-hosted
		if host == nil {
			t.Fatal("no host")
		}
		time.Sleep(long)
		// The link goes first: the video loop then ends by itself, and Stop
		// finds nobody inside the source.
		viewerEnd.Close()
		m.Close()
		time.Sleep(time.Second)
		host.Stop()
		time.Sleep(time.Second)
	})
	seen.starts, seen.failed = enc.starts, enc.failed
	var list string
	for _, s := range seen.starts {
		list += fmt.Sprintf(" %.1fs:%.2fM", s.at.Seconds(), float64(s.rate)/1e6)
	}
	t.Logf("%d interruptions, %v in all; %d tries refused; %.1f Mbit/s on average; encoder starts%s",
		seen.gaps, seen.dark.Round(10*time.Millisecond), seen.failed, float64(seen.bits)/long.Seconds()/1e6, list)
	return seen
}

// screenOnly makes a Source a session's capturer.
type screenOnly struct{ *Source }

func (screenOnly) Capture() ([]byte, bool, error) { return nil, false, nil }
func (screenOnly) Geometry() (int, int)           { return 1920, 1080 }

const mbit = 1_000_000

func steady(rate int) func(time.Duration) int { return func(time.Duration) int { return rate } }

// dropsAt is a link of 12 Mbit/s that carries 1 for 10 s from at on.
func dropsAt(from time.Duration) func(time.Duration) int {
	return func(at time.Duration) int {
		if at > from && at < from+10*time.Second {
			return mbit
		}
		return 12 * mbit
	}
}

// opens is how long the encoder of these tests takes to its first picture. An
// Intel card took 2 to 3 seconds.
const opens = 2500 * time.Millisecond

// An encoder that allows one session stops the video at every restart. How
// often, and for how long in all, by what the link carries. Each session takes
// the first two restarts to find out that two encoders do not run together.
func TestOneSessionInterruptions(t *testing.T) {
	for _, c := range []struct {
		name string
		long time.Duration
		rate func(time.Duration) int
		gaps int           // at most
		dark time.Duration // at most
		// from is when the link is well again after 10 s at 1 Mbit/s. half and
		// whole are how long after that the video may take, at most, to half of
		// the bitrate it had before and to nearly all of it.
		from, half, whole time.Duration
	}{
		// Measured: 2 in 5.1 s. With a restart for every raise of 30 percent it
		// was 3 in 7.7 s.
		{"12 Mbit/s", 5 * time.Minute, steady(12 * mbit), 2, 6 * time.Second, 0, 0, 0},
		// Measured: 4 in 9.7 s, where it was 49 in 122 s.
		{"3 Mbit/s", 5 * time.Minute, steady(3 * mbit), 6, 15 * time.Second, 0, 0, 0},
		// Measured: 10 in 18.4 s, where it was 44 in 105 s.
		{"12, then 1", 5 * time.Minute, func(at time.Duration) int {
			if at > time.Minute {
				return mbit
			}
			return 12 * mbit
		}, 12, 25 * time.Second, 0, 0, 0},
		// Measured: 7 in 14.8 s, where it was 52 in 124 s.
		{"12 and 1 by turns", 5 * time.Minute, func(at time.Duration) int {
			if at/(20*time.Second)%2 == 1 {
				return mbit
			}
			return 12 * mbit
		}, 10, 20 * time.Second, 0, 0, 0},
		// The raise before the drop is 25 s old, so it may have been too much:
		// the top is tried again after 10 minutes. Measured: half after 76 s, all
		// after 10 minutes.
		{"1 for 10 s", 12 * time.Minute, dropsAt(70 * time.Second), 11, 25 * time.Second,
			80 * time.Second, 90 * time.Second, 11 * time.Minute},
		// It had held for more than a minute, so 5 minutes. Measured: half after
		// 76 s, all after 5 minutes.
		{"1 for 10 s, later", 9 * time.Minute, dropsAt(150 * time.Second), 11, 25 * time.Second,
			160 * time.Second, 90 * time.Second, 6 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			seen := watch(t, &oneSession{opens: opens}, c.long, c.rate, session.HostOptions{})
			if seen.gaps > c.gaps || seen.dark > c.dark {
				t.Errorf("%d interruptions, %v in all; want at most %d and %v", seen.gaps, seen.dark, c.gaps, c.dark)
			}
			// After oneAtATimeFor two encoders are tried again, two times over.
			if seen.failed%restartTries != 0 || c.long <= oneAtATimeFor && seen.failed != restartTries {
				t.Errorf("%d restarts beside the running encoder, want %d each time", seen.failed, restartTries)
			}
			if c.from > 0 {
				before := 0
				half, whole := c.long, c.long // not within the session
				for _, s := range seen.starts {
					if s.at < c.from-10*time.Second {
						before = s.rate
						continue
					}
					if s.at > c.from && s.rate >= before/2 {
						half = min(half, s.at-c.from)
					}
					if s.at > c.from && s.rate >= before*9/10 {
						whole = min(whole, s.at-c.from)
					}
				}
				t.Logf("%d bits a second before the drop; after it half in %v, all in %v", before, half, whole)
				if half > c.half || whole > c.whole {
					t.Errorf("half the bitrate %v after the link was well, all of it after %v; want at most %v and %v", half, whole, c.half, c.whole)
				}
			}
			raises := 0
			var cutAt time.Duration
			for i, s := range seen.starts[1:] {
				if s.rate < seen.starts[i].rate {
					raises, cutAt = 0, s.at
					continue
				}
				if raises++; raises > raisesMost && s.at < oneAtATimeFor {
					t.Errorf("raise %d without a cut, at %v", raises, s.at)
				}
				if cutAt > 0 && s.at-cutAt < holdAfterCut {
					t.Errorf("raised at %v, %v after a cut", s.at, s.at-cutAt)
				}
			}
		})
	}
}

// The relay's allowance holds for an encoder that allows one session too.
func TestOneSessionKeepsToTheRelay(t *testing.T) {
	const allowance = 500_000 // bytes a second
	seen := watch(t, &oneSession{opens: opens}, 2*time.Minute, steady(50*mbit),
		session.HostOptions{ScreenBytesPerSecond: func() int { return allowance }})
	for _, s := range seen.starts {
		if s.rate > allowance*8*85/100 {
			t.Errorf("started at %d bits a second at %v, above the relay's share", s.rate, s.at)
		}
	}
	if len(seen.starts) < 2 || seen.gaps > 2 {
		t.Errorf("%d starts, %d interruptions", len(seen.starts), seen.gaps)
	}
}

// Where two run together, a raise costs nothing and comes in small steps.
func TestTwoSessionsRaiseWithoutInterruption(t *testing.T) {
	seen := watch(t, &oneSession{opens: opens, many: true}, time.Minute, steady(12*mbit), session.HostOptions{})
	if seen.gaps != 0 || seen.failed != 0 {
		t.Errorf("%d interruptions, %d restarts failed", seen.gaps, seen.failed)
	}
	if n := len(seen.starts); n != 5 || seen.starts[n-1].at > 25*time.Second {
		t.Errorf("starts %v; want five in 25 s", seen.starts)
	}
}
