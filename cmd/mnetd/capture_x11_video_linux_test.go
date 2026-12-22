//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// noDisplay is a DISPLAY that no X server has: these tests must never reach
// the desktop of whoever runs them.
const noDisplay = ":59999"

// videoLog keeps what x11Video says.
type videoLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *videoLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *videoLog) about(what string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range l.lines {
		if strings.Contains(line, what) {
			out = append(out, line)
		}
	}
	return out
}

func newTestVideo(t *testing.T) (*x11Video, *videoLog) {
	t.Helper()
	t.Setenv("DISPLAY", noDisplay)
	v, said := newX11Video(context.Background()), &videoLog{}
	v.logf = said.logf
	t.Cleanup(v.Close)
	return v, said
}

func (v *x11Video) sessionFor(w, h int) *x11SessionVideo {
	return &x11SessionVideo{host: v, ctx: context.Background(), w: w, h: h}
}

func waitProbe(t *testing.T, v *x11Video, w, h int) {
	t.Helper()
	select {
	case <-v.begin(w, h).over:
	case <-time.After(20 * time.Second):
		t.Fatal("the probe did not end")
	}
}

// onlyFFmpeg makes script, run by sh, the only ffmpeg on the PATH; "" is none.
func onlyFFmpeg(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// fakeFFmpeg puts ffvideo's fake ffmpeg on the PATH, with its settings in
// pairs without the prefix, and returns the file it records its runs in.
func fakeFFmpeg(t *testing.T, kv ...string) string {
	t.Helper()
	dir := t.TempDir()
	tool, err := exec.LookPath("go")
	if err != nil {
		tool = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	if out, err := exec.Command(tool, "build", "-o", filepath.Join(dir, "ffmpeg"), "../../internal/ffvideo/testdata/fakeffmpeg").CombinedOutput(); err != nil {
		t.Fatalf("build the fake ffmpeg: %v\n%s", err, out)
	}
	record := filepath.Join(dir, "runs")
	for i, kv := 0, append([]string{"RECORD", record, "ENCODERS", "libx264"}, kv...); i+1 < len(kv); i += 2 {
		t.Setenv("FAKEFFMPEG_"+kv[i], kv[i+1])
	}
	t.Setenv("PATH", dir)
	return record
}

// ffmpegs are the running children of this process that are called ffmpeg,
// zombies included.
func ffmpegs(t *testing.T) []int {
	t.Helper()
	all, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, path := range all {
		b, err := os.ReadFile(path)
		if err != nil {
			continue // ended meanwhile
		}
		name, rest, _ := strings.Cut(string(b), ") ")
		if f := strings.Fields(rest); strings.HasSuffix(name, "(ffmpeg") && len(f) > 1 && f[1] == strconv.Itoa(os.Getpid()) {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
			out = append(out, pid)
		}
	}
	return out
}

func noFFmpegLeft(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		left := ffmpegs(t)
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ffmpeg %v still there", left)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// screenWithVideo is a session's screen without an X server behind it.
type screenWithVideo struct {
	listenerFixtureScreen
	*x11SessionVideo
}

// withoutX opens a session's screen without an X server, with video by v.
func (v *x11Video) withoutX(picture listenerFixtureScreen) func(context.Context, string) (session.Capturer, error) {
	return func(ctx context.Context, _ string) (session.Capturer, error) {
		s := v.sessionFor(2560, 1440)
		s.ctx = ctx
		return screenWithVideo{picture, s}, nil
	}
}

// hostWithVideo is the production host loop on loopback whose sessions share v.
func hostWithVideo(t *testing.T, v *x11Video) net.Addr {
	t.Helper()
	picture := newRateFixtureVideo(t).listenerFixtureScreen
	_, addr := startListenerFixtureWith(t, 3*time.Second, nil, func(h *sessionHost) {
		h.capturer = v.withoutX(picture)
	})
	return addr
}

func frames() (session.ViewerOptions, chan session.ScreenFrame, chan session.ScreenFrame) {
	pictures, units := make(chan session.ScreenFrame, 1024), make(chan session.ScreenFrame, 1024)
	into := func(ch chan session.ScreenFrame) func(session.ScreenFrame) {
		return func(fr session.ScreenFrame) {
			select {
			case ch <- fr:
			default:
			}
		}
	}
	return session.ViewerOptions{OnFrame: into(pictures), OnVideo: into(units)}, pictures, units
}

func nextOf(t *testing.T, ch chan session.ScreenFrame, wait time.Duration, what string) session.ScreenFrame {
	t.Helper()
	select {
	case fr := <-ch:
		return fr
	case <-time.After(wait):
		t.Fatalf("no %s within %v", what, wait)
	}
	return session.ScreenFrame{}
}

func TestX11VideoFallsBackWithoutFFmpeg(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*testing.T)
		why   string
	}{
		{"no ffmpeg", func(t *testing.T) { onlyFFmpeg(t, "") }, "ffmpeg not found"},
		{"no encoder", func(t *testing.T) { fakeFFmpeg(t, "FAIL", "libx264") }, "would open"},
		{"no capture", func(t *testing.T) { fakeFFmpeg(t, "FAIL", "x11grab") }, "x11grab"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, said := newTestVideo(t)
			c.setup(t)
			waitProbe(t, v, 2560, 1440)
			for i := 0; i < 3; i++ {
				s := v.sessionFor(2560, 1440)
				if w, h, err := s.StartVideo("h264", 2_000_000); err == nil {
					t.Fatalf("session %d: video of %dx%d", i, w, h)
				}
				if w, h := s.VideoSize(); w != 0 || h != 0 {
					t.Fatalf("session %d without video has one of %dx%d", i, w, h)
				}
			}
			// A session goes on in pictures.
			opts, pictures, _ := frames()
			dialVideoViewer(t, hostWithVideo(t, v), opts)
			nextOf(t, pictures, 3*time.Second, "picture")
			said.mu.Lock()
			defer said.mu.Unlock()
			if len(said.lines) != 1 || !strings.Contains(said.lines[0], c.why) || strings.Contains(said.lines[0], "\n") {
				t.Errorf("said %q, want one line about %q", said.lines, c.why)
			}
		})
	}
}

// ffmpeg can be installed, or a busy computer calm down, while mnetd runs.
func TestX11VideoProbesAgainAfterAFailure(t *testing.T) {
	v, said := newTestVideo(t)
	var ahead atomic.Int64
	v.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	start := func() (*x11SessionVideo, error) {
		s := v.sessionFor(2560, 1440)
		from := time.Now()
		_, _, err := s.StartVideo("h264", 2_000_000)
		if took := time.Since(from); err != nil && took > time.Second {
			t.Errorf("a session waited %v for no video", took)
		}
		return s, err
	}
	probing := func(want bool, when string) {
		t.Helper()
		if _, err := start(); err == nil || errors.Is(err, errVideoProbing) != want {
			t.Fatalf("%s: %v, want a probe %v", when, err, want)
		}
	}
	onlyFFmpeg(t, "")
	probing(true, "the first session")
	waitProbe(t, v, 2560, 1440)
	probing(false, "at once")
	ahead.Add(int64(probeAgain - time.Minute))
	probing(false, "before it is time")
	ahead.Add(int64(2 * time.Minute))
	probing(true, "after a while")
	waitProbe(t, v, 2560, 1440)
	probing(false, "failed again")
	if lines := said.about(""); len(lines) != 1 {
		t.Errorf("the same reason twice says %q", lines)
	}

	// Another reason, whose text differs in what varies between runs.
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	onlyFFmpeg(t, `echo run >> '`+count+`'
case "$*" in *-encoders*) echo ' V....D libx264 x'; exit 0;; esac
echo "[libx264 @ 0x55d$$] busy after $$ ms" >&2; exit 1`)
	runs := func() int {
		b, _ := os.ReadFile(count)
		return strings.Count(string(b), "run")
	}
	for i := 1; i <= 2; i++ {
		ahead.Add(int64(probeAgain + time.Second))
		// Many at once begin one probe.
		var all sync.WaitGroup
		for range 8 {
			all.Add(1)
			go func() { defer all.Done(); start() }()
		}
		all.Wait()
		waitProbe(t, v, 2560, 1440)
		if n := runs(); n != 2*i { // the list and one trial
			t.Fatalf("ffmpeg ran %d times for %d probes", n, i)
		}
	}
	if lines := said.about(""); len(lines) != 2 || !strings.Contains(lines[1], "busy") {
		t.Errorf("said %q, want two lines, the second about busy", lines)
	}

	// ffmpeg is there now.
	fakeFFmpeg(t)
	ahead.Add(int64(probeAgain + time.Second))
	probing(true, "ffmpeg installed")
	waitProbe(t, v, 2560, 1440)
	s, err := start()
	if err != nil {
		t.Fatal("no video after ffmpeg was installed:", err)
	}
	s.StopVideo()
	// What works is kept.
	ahead.Add(int64(probeAgain + time.Second))
	if s, err = start(); err != nil {
		t.Fatal("a probe that worked was made again:", err)
	}
	s.StopVideo()
}

// The choice alone, where there is no X server to try it on.
func TestVideoIsOffWhenAskedOrRecording(t *testing.T) {
	t.Setenv("DISPLAY", noDisplay)
	for _, c := range []struct {
		value, wayland string
		recording      bool
		video          bool
	}{
		{"off", "", false, false}, {"off", "", true, false}, {"", "", true, false}, {"", "wayland-0", false, false},
		{"", "", false, true}, {"on", "", false, true}, {"0", "", false, true}, {"OFF", "", false, true},
	} {
		t.Setenv("MNET_VIDEO", c.value)
		t.Setenv("WAYLAND_DISPLAY", c.wayland)
		v := hostVideo(context.Background(), c.recording)
		if (v != nil) != c.video {
			t.Errorf("MNET_VIDEO=%q, Wayland %q, recording %v: video %v, want %v", c.value, c.wayland, c.recording, v != nil, c.video)
		}
	}
}

func TestX11VideoOff(t *testing.T) {
	startXvfb(t, 640, 480)
	for _, c := range []struct {
		value     string
		recording bool
		video     bool
	}{{"off", false, false}, {"", true, false}, {"", false, true}, {"on", false, true}, {"0", false, true}} {
		t.Run(fmt.Sprintf("%q recording %v", c.value, c.recording), func(t *testing.T) {
			record := fakeFFmpeg(t)
			t.Setenv("MNET_VIDEO", c.value)
			open, stop := hostCapturer(context.Background(), c.recording)
			defer stop()
			capture, err := open(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer capture.(io.Closer).Close()
			if _, ok := capture.(session.VideoSource); ok != c.video {
				t.Errorf("a capturer with video: %v, want %v", ok, c.video)
			}
			// Asked for before any session when video is wanted, never otherwise.
			wait := 500 * time.Millisecond
			if c.video {
				wait = 10 * time.Second
			}
			asked := false
			for deadline := time.Now().Add(wait); !asked && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				_, err := os.Stat(record)
				asked = err == nil
			}
			if asked != c.video {
				t.Errorf("ffmpeg was run: %v, want %v", asked, c.video)
			}
		})
	}
}

func TestX11VideoProbeDoesNotDelayASession(t *testing.T) {
	v, said := newTestVideo(t)
	started := filepath.Join(t.TempDir(), "started")
	onlyFFmpeg(t, "echo > '"+started+"'\nexec /bin/sleep 60")
	probed := v.begin(2560, 1440).over
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the probe never ran ffmpeg")
		}
	}
	addr := hostWithVideo(t, v)
	from := time.Now()
	opts, pictures, _ := frames()
	dialVideoViewer(t, addr, opts)
	nextOf(t, pictures, 2*time.Second, "picture while ffmpeg hangs")
	t.Logf("first picture after %v", time.Since(from))
	select {
	case <-probed:
		t.Fatal("the probe ended: the test shows nothing")
	default:
	}
	// Nor does it keep the daemon from stopping.
	from = time.Now()
	v.Close()
	if took := time.Since(from); took > 3*time.Second {
		t.Errorf("stopping took %v", took)
	}
	noFFmpegLeft(t)
	if lines := said.about("no H.264"); len(lines) != 0 {
		t.Errorf("a host that stops complains: %q", lines)
	}
}

// Two sessions at once each have their own ffmpeg, and stopping the host ends
// whatever runs, a start still waiting for its first picture included.
func TestX11VideoStopsWithItsSessionAndItsHost(t *testing.T) {
	v, _ := newTestVideo(t)
	fakeFFmpeg(t)
	waitProbe(t, v, 2560, 1440)
	noFFmpegLeft(t)
	one, two := v.sessionFor(2560, 1440), v.sessionFor(2560, 1440)
	for _, s := range []*x11SessionVideo{one, two} {
		if w, h, err := s.StartVideo("h264", 2_000_000); err != nil || w != 1920 || h != 1080 {
			t.Fatal(w, h, err)
		}
	}
	if n := len(ffmpegs(t)); n != 2 {
		t.Fatalf("%d ffmpegs for two sessions", n)
	}
	one.StopVideo()
	if n := len(ffmpegs(t)); n != 1 {
		t.Fatalf("%d ffmpegs after one session of two ended", n)
	}
	one.StopVideo() // nothing more to stop
	if u, err := two.NextVideo(5 * time.Second); err != nil || !u.Key {
		t.Fatal("the other session's video ended with it", u.Key, err)
	}
	t.Setenv("FAKEFFMPEG_SILENT", "1")
	waiting := make(chan error, 1)
	go func() {
		_, _, err := v.sessionFor(2560, 1440).StartVideo("h264", 2_000_000)
		waiting <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); len(ffmpegs(t)) != 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the third start did not begin")
		}
	}
	running := ffmpegs(t)
	from := time.Now()
	v.Close()
	for _, pid := range running { // at once: they would end by themselves soon
		if syscall.Kill(pid, 0) == nil {
			t.Errorf("ffmpeg %d is still there when the host has stopped", pid)
		}
	}
	if took := time.Since(from); took > 3*time.Second {
		t.Errorf("stopping took %v", took)
	}
	if left := ffmpegs(t); len(left) != 0 {
		t.Errorf("ffmpeg %v outlived the host", left)
	}
	if err := <-waiting; err == nil {
		t.Error("the waiting start worked")
	}
	if _, _, err := two.StartVideo("h264", 2_000_000); err == nil {
		t.Error("video started after the host stopped")
	}
}

// A viewer that leaves takes its ffmpeg with it.
func TestX11VideoEndsWhenTheViewerLeaves(t *testing.T) {
	v, _ := newTestVideo(t)
	fakeFFmpeg(t)
	waitProbe(t, v, 2560, 1440)
	opts, _, units := frames()
	m, viewer := dialVideoViewer(t, hostWithVideo(t, v), opts)
	if first := nextOf(t, units, 5*time.Second, "video"); !first.Key {
		t.Fatal("video does not begin with a keyframe")
	}
	if g := viewer.Geometry(); g == nil || g.Codec != "h264" || g.Width != 1920 || g.Height != 1080 {
		t.Fatalf("the screen is %+v", g)
	}
	if n := len(ffmpegs(t)); n != 1 {
		t.Fatalf("%d ffmpegs", n)
	}
	m.Close()
	noFFmpegLeft(t)
}

type pointerCase struct {
	what         string
	x, y, fw, fh int
	wantX, wantY int
	action       string
	refused      bool
}

// pointerCases are positions in a picture of w by h on a screen of sw by sh.
// It is a video when video is true: then its ends are the screen's ends, and
// otherwise a picture pixel is a block of scale by scale screen pixels.
func pointerCases(w, h, sw, sh, scale int, video bool) []pointerCase {
	lastX, lastY := (w-1)*scale, (h-1)*scale
	if video {
		lastX, lastY = sw-1, sh-1
	}
	cases := []pointerCase{
		{what: "first pixel", x: 0, y: 0, wantX: 0, wantY: 0, action: "move"},
		{what: "last pixel", x: w - 1, y: h - 1, wantX: lastX, wantY: lastY, action: "click"},
		{what: "right top corner", x: w - 1, y: 0, wantX: lastX, wantY: 0, action: "click"},
		{what: "centre", x: w / 2, y: h / 2, wantX: sw / 2, wantY: sh / 2, action: "click"},
		{what: "press right of it", x: w, y: 5, action: "down", refused: true},
		{what: "click below it", x: 5, y: h, action: "click", refused: true},
		{what: "press left of it", x: -1, y: 5, action: "down", refused: true},
	}
	if video {
		cases = append(cases,
			pointerCase{what: "with the size it was made on", x: w - 1, y: h - 1, fw: w, fh: h, wantX: lastX, wantY: lastY, action: "click"},
			pointerCase{what: "press on another picture", x: 5, y: 5, fw: h, fh: w + 2, action: "down", refused: true},
			pointerCase{what: "release on another picture", x: 0, y: 0, fw: h, fh: w + 2, action: "up"})
	}
	return cases
}

var pointerScreens = [][2]int{{1920, 1080}, {2560, 1440}, {3840, 2160}, {1080, 1920}, {1366, 768}}

func TestX11PointerMapsFromTheVideoSize(t *testing.T) {
	v, _ := newTestVideo(t)
	fakeFFmpeg(t)
	waitProbe(t, v, 1920, 1080)
	for _, screen := range pointerScreens {
		sw, sh := screen[0], screen[1]
		t.Run(fmt.Sprintf("%dx%d", sw, sh), func(t *testing.T) {
			capture := &x11VideoCapturer{&x11Host{w: sw, h: sh, scale: capScale(sw, sh)}, v.sessionFor(sw, sh)}
			input := &x11Host{w: sw, h: sh, scale: capScale(sw, sh)}
			useVideoSize(capture, input)
			check := func(what string, cases []pointerCase) {
				t.Helper()
				for _, c := range cases {
					x, y, err := input.pointerTarget(session.InputEvent{Kind: "pointer", Action: c.action, X: c.x, Y: c.y, FW: c.fw, FH: c.fh})
					if (err != nil) != c.refused {
						t.Errorf("%s, %s: %v, want refused %v", what, c.what, err, c.refused)
					} else if err == nil && (near(int(x), c.wantX, c.what) || near(int(y), c.wantY, c.what)) {
						t.Errorf("%s, %s: (%d,%d) became (%d,%d), want (%d,%d)", what, c.what, c.x, c.y, x, y, c.wantX, c.wantY)
					}
				}
			}
			outside := func(w, h, wantX, wantY int) []pointerCase {
				return []pointerCase{
					{what: "release past the corner", x: w + 500, y: h + 70000, wantX: wantX, wantY: wantY, action: "up"},
					{what: "move before the corner", x: -3, y: -70000, action: "move"},
				}
			}
			pw, ph := capture.Geometry()
			scale := capScale(sw, sh)
			pictures := append(pointerCases(pw, ph, sw, sh, scale, false), outside(pw, ph, (pw-1)*scale, (ph-1)*scale)...)
			check("pictures", pictures)
			vw, vh, err := capture.StartVideo("h264", 2_000_000)
			if err != nil {
				t.Fatal(err)
			}
			if w, h := ffvideo.VideoSize(sw, sh); vw != w || vh != h {
				t.Fatalf("video of %dx%d, want %dx%d", vw, vh, w, h)
			}
			check("video", append(pointerCases(vw, vh, sw, sh, 0, true), outside(vw, vh, sw-1, sh-1)...))
			// Every position gives another pixel, inside the part of the screen
			// that its picture pixel shows.
			last := -1
			for x := 0; x < vw; x++ {
				got, _, err := input.pointerTarget(session.InputEvent{Kind: "pointer", Action: "move", X: x})
				if err != nil || int(got) <= last || int(got) > (x+1)*sw/vw || int(got) < x*sw/vw {
					t.Fatalf("video column %d became %d after %d: %v", x, got, last, err)
				}
				last = int(got)
			}
			// Another session on the same host is not touched by this one's video.
			other := &x11Host{w: sw, h: sh, scale: scale}
			useVideoSize(&x11VideoCapturer{&x11Host{w: sw, h: sh, scale: scale}, v.sessionFor(sw, sh)}, other)
			this := input
			input = other
			check("another session's pictures", pictures)
			input = this
			capture.StopVideo()
			check("pictures again", pictures)
		})
	}
}

// near reports that got is off: by anything, or for the centre by more than
// the pixels one picture pixel covers.
func near(got, want int, what string) bool {
	if what != "centre" {
		return got != want
	}
	return got < want-3 || got > want+3
}

// startXvfb starts a screen of w by h that belongs to the test, and makes it
// DISPLAY.
func startXvfb(t *testing.T, w, h int) *xgb.Conn {
	t.Helper()
	path, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("needs Xvfb on the PATH, for a screen of its own")
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	// A high number of its own, never one a desktop may have; Xvfb refuses it
	// when it is taken.
	cmd := exec.Command(path, fmt.Sprintf(":%d", 1000+rand.IntN(50000)), "-displayfd", "3", "-screen", "0", fmt.Sprintf("%dx%dx24", w, h), "-nolisten", "tcp", "-noreset")
	cmd.ExtraFiles = []*os.File{write}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	_ = read.SetReadDeadline(time.Now().Add(45 * time.Second)) // a busy computer has taken more than 10
	number, err := bufio.NewReader(read).ReadString('\n')
	if err != nil {
		t.Fatalf("Xvfb did not start: %v", err)
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(number))
	t.Setenv("WAYLAND_DISPLAY", "")
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func rootPointer(t *testing.T, c *xgb.Conn) (x, y int, mask uint16) {
	t.Helper()
	p, err := xproto.QueryPointer(c, xproto.Setup(c).DefaultScreen(c).Root).Reply()
	if err != nil {
		t.Fatal(err)
	}
	return int(p.RootX), int(p.RootY), p.Mask
}

// attendedChild is the input process of an approved session, as the attended
// host runs it.
func attendedChild(t *testing.T) *attendedProcessInjector {
	t.Helper()
	command := processFixtureCommand()
	command.Env = append(command.Environ(), "MNET_ATTENDED_X11_TEST=1")
	p, err := newAttendedProcessInjector(command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// The attended injector is another process with checks of its own: it has to
// follow the video too, and to refuse one that is not of its screen.
func TestX11AttendedPointerMapsFromTheVideoSize(t *testing.T) {
	for _, screen := range pointerScreens {
		sw, sh := screen[0], screen[1]
		t.Run(fmt.Sprintf("%dx%d", sw, sh), func(t *testing.T) {
			observer := startXvfb(t, sw, sh)
			size := &x11VideoCapturer{&x11Host{}, &x11SessionVideo{}}
			show := func(w, h int) { size.size.Store(uint64(w)<<32 | uint64(h)) }
			var p *attendedProcessInjector
			restart := func() {
				if p != nil {
					p.Close()
				}
				p = attendedChild(t)
				useVideoSize(size, p)
			}
			restart()
			live := func() bool { return true }
			check := func(what string, cases []pointerCase) {
				t.Helper()
				for _, c := range cases {
					if c.action == "up" {
						// Only a button this injector holds is released.
						if err := p.InjectAuthorized(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 9, Y: 9}, live); err != nil {
							t.Fatal(what, c.what, err)
						}
					}
					beforeX, beforeY, _ := rootPointer(t, observer)
					ev := session.InputEvent{Kind: "pointer", Action: c.action, Button: "left", X: c.x, Y: c.y, FW: c.fw, FH: c.fh}
					err := p.InjectAuthorized(ev, live)
					x, y, mask := rootPointer(t, observer)
					switch {
					case mask&xproto.ButtonMask1 != 0:
						t.Errorf("%s, %s: the button is held", what, c.what)
					case c.refused:
						if x != beforeX || y != beforeY {
							t.Errorf("%s, %s: moved the pointer to (%d,%d)", what, c.what, x, y)
						}
						if c.fw != 0 {
							if err != nil {
								t.Errorf("%s, %s: ended the session: %v", what, c.what, err)
							}
							ev.Action = "up"
							if err := p.InjectAuthorized(ev, live); err != nil {
								t.Errorf("%s, %s: its release ended the session: %v", what, c.what, err)
							}
							continue
						}
						if err == nil {
							t.Errorf("%s, %s: accepted", what, c.what)
						}
						restart()
					case err != nil:
						t.Errorf("%s, %s: %v", what, c.what, err)
						restart()
					case near(x, c.wantX, c.what) || near(y, c.wantY, c.what):
						t.Errorf("%s, %s: (%d,%d) became (%d,%d), want (%d,%d)", what, c.what, c.x, c.y, x, y, c.wantX, c.wantY)
					}
				}
			}
			scale := capScale(sw, sh)
			pw, ph := sw/scale, sh/scale
			if err := p.CheckCaptureGeometry(pw, ph); err != nil {
				t.Fatal(err)
			}
			pictures := pointerCases(pw, ph, sw, sh, scale, false)
			check("pictures", pictures)
			vw, vh := ffvideo.VideoSize(sw, sh)
			show(vw, vh)
			check("video", append(pointerCases(vw, vh, sw, sh, 0, true),
				pointerCase{what: "release past the corner", x: vw + 500, y: vh + 70000, wantX: sw - 1, wantY: sh - 1, action: "up"},
				pointerCase{what: "move before the corner", x: -3, y: -70000, action: "move"}))
			show(0, 0)
			check("pictures again", pictures)
			// A video that cannot be of this screen: input would go astray.
			show(vw-2, vh)
			if err := p.InjectAuthorized(session.InputEvent{Kind: "pointer", Action: "move", X: 5, Y: 5}, live); err == nil {
				t.Error("input for a video of another screen was accepted")
			}
		})
	}
}

// The whole of it with the real ffmpeg on a real X server: the first unit is
// a keyframe of the video's size, a click on it lands on the right pixel of
// the screen, and nothing is left when the viewer goes.
func TestX11VideoEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg on the PATH")
	}
	for _, attended := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "attended"}[attended], func(t *testing.T) {
			observer := startXvfb(t, 2560, 1440)
			root := xproto.Setup(observer).DefaultScreen(observer)
			window, err := xproto.NewWindowId(observer)
			if err != nil {
				t.Fatal(err)
			}
			if err := xproto.CreateWindowChecked(observer, root.RootDepth, window, root.Root, 0, 0, 2560, 1440, 0, xproto.WindowClassInputOutput, root.RootVisual,
				xproto.CwBackPixel|xproto.CwEventMask, []uint32{0x2060a0, xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease}).Check(); err != nil {
				t.Fatal(err)
			}
			if err := xproto.MapWindowChecked(observer, window).Check(); err != nil {
				t.Fatal(err)
			}
			clicks := make(chan xproto.ButtonPressEvent, 8)
			go func() {
				for {
					ev, err := observer.WaitForEvent()
					if ev == nil && err == nil {
						return
					}
					if press, ok := ev.(xproto.ButtonPressEvent); ok {
						clicks <- press
					}
				}
			}()

			v, said := newX11Video(context.Background()), &videoLog{}
			v.logf = said.logf
			defer v.Close()
			v.prepare()
			waitProbe(t, v, 2560, 1440)
			if err := v.begin(2560, 1440).err; err != nil {
				t.Skipf("this ffmpeg makes no video: %v", err)
			}
			opts, pictures, units := frames()
			click := session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 1501, Y: 811, FW: 1920, FH: 1080}
			var m *session.Mux
			var viewer *session.Viewer
			if !attended {
				_, addr := startListenerFixtureWith(t, 5*time.Second, nil, func(h *sessionHost) {
					h.capturer, h.injector = v.capturer, newInjector
					h.paths = func() []daemon.PeerStatus {
						return []daemon.PeerStatus{{IPv4: "127.0.0.1", Endpoint: "192.0.2.7:51820"}}
					}
				})
				m, viewer = dialVideoViewer(t, addr, opts)
			} else {
				t.Setenv("MNET_ATTENDED_X11_TEST", "1") // for the input process, on this test's display
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				hosted := make(chan *session.Mux, 1)
				go func() {
					m, _ := listenHeadlessSession(ln, "host", 5*time.Second, func(session.Hello, net.Addr) (bool, string) { return true, "" })
					hosted <- m
				}()
				vc := session.NewViewerControl(nil)
				opts.Control = vc
				conn := dialListenerFixture(t, ln.Addr(), "127.0.0.1")
				if m, _, err = session.DialHello(conn, "viewer", nil, session.Hello{ControlV1: true, Codecs: []string{"h264"}}); err != nil {
					t.Fatal(err)
				}
				viewer = session.ConnectViewerWithOptions(m, opts)
				capture, err := v.capturer(context.Background(), t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
				_, done := serveAttendedSession(context.Background(), <-hosted, "peer", true, ui, capture, testAttendedProcessInjector, func() bool { return true }, nil)
				defer func() { m.Close(); <-done }()
				takePrompt(t, ui, "active")
				waitAttended(t, vc, "available")
				if err := vc.Request(); err != nil {
					t.Fatal(err)
				}
				takePrompt(t, ui, "control").answer <- "allow"
				waitAttended(t, vc, "allowed")
			}
			first := nextOf(t, units, 15*time.Second, "video")
			if !first.Key {
				t.Error("the first unit is no keyframe")
			}
			if g := viewer.Geometry(); g == nil || g.Codec != "h264" || g.Width != 1920 || g.Height != 1080 {
				t.Fatalf("the screen is %+v, want h264 at 1920x1080", g)
			}
			for i := 0; i < 30; i++ {
				nextOf(t, units, 5*time.Second, "more video")
			}
			for _, sized := range []bool{false, true} {
				ev := click
				if !sized {
					ev.FW, ev.FH = 0, 0 // a viewer that does not say
				}
				if err := viewer.SendInput(ev); err != nil {
					t.Fatal(err)
				}
				select {
				case press := <-clicks:
					// 1501*2559/1919 and 811*1439/1079, to the nearest.
					if press.RootX != 2002 || press.RootY != 1082 || press.Detail != 1 {
						t.Errorf("a click at (1501,811) of the video landed on (%d,%d), want (2002,1082)", press.RootX, press.RootY)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the click did not arrive")
				}
			}
			if len(pictures) != 0 {
				t.Errorf("%d pictures besides the video", len(pictures))
			}
			if n := len(ffmpegs(t)); n != 1 {
				t.Errorf("%d ffmpegs for one viewer", n)
			}
			m.Close()
			noFFmpegLeft(t)
			if lines := said.about("H.264"); !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "1920x1080") }) || len(said.about("no H.264")) != 0 {
				t.Errorf("said %q", lines)
			}
		})
	}
}

// answeringInput is an attended injector whose input process takes every
// command, or refuses a release of what it did not press, as the real one.
func answeringInput(t *testing.T) (*attendedProcessInjector, func() []string) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &attendedProcessInjector{writer: write, replies: make(chan attendedProcessReply, 1), exit: make(chan struct{}), terminal: make(chan struct{}), held: map[string]bool{}, dropped: map[string]bool{}}
	var mu sync.Mutex
	var got []string
	over := make(chan struct{})
	go func() {
		defer close(over)
		held := map[string]bool{}
		for in := json.NewDecoder(read); ; {
			var c attendedProcessCommand
			if in.Decode(&c) != nil {
				return
			}
			ok := true
			switch c.Event.Action {
			case "down":
				ok = !held[c.Event.Button]
				held[c.Event.Button] = true
			case "up":
				ok = held[c.Event.Button]
				held[c.Event.Button] = false
			}
			mu.Lock()
			got = append(got, c.Event.Action+" "+c.Event.Button)
			mu.Unlock()
			p.replies <- attendedProcessReply{Kind: "input", ID: c.ID, OK: ok}
		}
	}()
	t.Cleanup(func() { p.retire(); <-over; read.Close() })
	return p, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// A press made on another picture is dropped to keep the grant. So must its
// release be, which the input process would take for the end of the grant.
func TestAttendedDropsTheReleaseOfADroppedPress(t *testing.T) {
	const w, h = 1920, 1080
	press := func(action, button string, fw, fh int) session.InputEvent {
		return session.InputEvent{Kind: "pointer", Action: action, Button: button, X: 5, Y: 5, FW: fw, FH: fh}
	}
	for _, c := range []struct {
		name   string
		events []session.InputEvent
		want   []string
	}{
		{"the pair", []session.InputEvent{press("down", "left", 1280, 720), press("up", "left", 1280, 720)}, nil},
		{"released on the video", []session.InputEvent{press("down", "left", 1280, 720), press("up", "left", w, h)}, nil},
		{"moved between", []session.InputEvent{press("down", "left", 1280, 720), press("move", "", w, h), press("up", "left", w, h)}, []string{"move "}},
		{"another button", []session.InputEvent{press("down", "left", 1280, 720), press("down", "right", w, h), press("up", "right", w, h), press("up", "left", w, h)}, []string{"down right", "up right"}},
		{"pressed again on the video", []session.InputEvent{press("down", "left", 1280, 720), press("up", "left", w, h), press("down", "left", w, h), press("up", "left", w, h)}, []string{"down left", "up left"}},
		{"its release never came", []session.InputEvent{press("down", "left", 1280, 720), press("down", "left", w, h), press("up", "left", w, h)}, []string{"down left", "up left"}},
		// The button that is really held must be let go.
		{"held already", []session.InputEvent{press("down", "left", w, h), press("down", "left", 1280, 720), press("up", "left", w, h)}, []string{"down left", "up left"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, got := answeringInput(t)
			p.SetVideoSize(func() (int, int) { return w, h })
			for _, ev := range c.events {
				if err := p.InjectAuthorized(ev, func() bool { return true }); err != nil {
					t.Fatalf("%s %s ended the session: %v", ev.Action, ev.Button, err)
				}
			}
			if !slices.Equal(got(), c.want) {
				t.Errorf("the input process got %q, want %q", got(), c.want)
			}
		})
	}
}

// fixtureSafety is the attended owner's emergency stop.
type fixtureSafety struct{ stopped chan struct{} }

func (s *fixtureSafety) Stopped() <-chan struct{} { return s.stopped }
func (s *fixtureSafety) Close() error             { return nil }

// A start waits up to 12 s for ffmpeg's first picture. A session that ends
// meanwhile must not keep ffmpeg reading the screen, nor its place.
func TestX11SessionThatEndsWhileVideoStarts(t *testing.T) {
	for _, c := range []struct {
		name     string
		attended bool
		end      func(viewer *session.Mux, window localPromptCall, safety *fixtureSafety, allowed *atomic.Bool)
	}{
		{"headless, the viewer leaves", false, func(m *session.Mux, _ localPromptCall, _ *fixtureSafety, _ *atomic.Bool) { m.Close() }},
		{"attended, the viewer leaves", true, func(m *session.Mux, _ localPromptCall, _ *fixtureSafety, _ *atomic.Bool) { m.Close() }},
		{"attended, End in the window", true, func(_ *session.Mux, w localPromptCall, _ *fixtureSafety, _ *atomic.Bool) { w.answer <- "end" }},
		{"attended, the emergency stop", true, func(_ *session.Mux, _ localPromptCall, s *fixtureSafety, _ *atomic.Bool) { close(s.stopped) }},
		{"attended, access withdrawn", true, func(_ *session.Mux, _ localPromptCall, _ *fixtureSafety, a *atomic.Bool) { a.Store(false) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, said := newTestVideo(t)
			fakeFFmpeg(t, "SILENT", "1")
			waitProbe(t, v, 2560, 1440)
			picture := newRateFixtureVideo(t).listenerFixtureScreen
			safety := &fixtureSafety{make(chan struct{})}
			var allowed atomic.Bool
			allowed.Store(true)
			var ui attendedUI
			prompts := &fixtureAttendedUI{make(chan localPromptCall, 8)}
			if c.attended {
				ui = prompts
			}
			host, addr := startListenerFixtureWith(t, 3*time.Second, ui, func(h *sessionHost) {
				h.capturer = v.withoutX(picture)
				h.safety = func() (attendedSafety, error) { return safety, nil }
				peers := h.peers
				h.peers = func() []daemon.SessionPeer {
					if !allowed.Load() {
						return nil
					}
					return peers()
				}
			})
			if c.attended {
				go func() { (<-prompts.calls).answer <- "allow" }()
			}
			viewer, _ := dialVideoViewer(t, addr, session.ViewerOptions{})
			var window localPromptCall
			if c.attended {
				window = takePrompt(t, prompts, "active") // shown while video still starts
			}
			for deadline := time.Now().Add(5 * time.Second); len(ffmpegs(t)) != 1; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("video did not begin to start")
				}
			}
			taken := func() bool {
				host.mu.Lock()
				defer host.mu.Unlock()
				return host.sessions > 0 || host.attendedBusy.Load()
			}
			if !taken() {
				t.Fatal("no place is taken: the test shows nothing")
			}
			from := time.Now()
			c.end(viewer, window, safety, &allowed)
			for len(ffmpegs(t)) != 0 || taken() {
				if time.Since(from) > 1500*time.Millisecond {
					t.Fatalf("after %v: ffmpeg %v, place taken: %v", time.Since(from), ffmpegs(t), taken())
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Logf("ffmpeg gone and the place free after %v", time.Since(from))
			if lines := said.about(""); len(lines) != 0 {
				t.Errorf("a session that ended says %q", lines)
			}
		})
	}
}
