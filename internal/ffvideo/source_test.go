package ffvideo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

// fakeFFmpeg is the fake ffmpeg in testdata/fakeffmpeg, built once for the
// package's tests.
var fakeFFmpeg string

// realPath is the PATH from before TestMain takes it away. Only
// needRealDesktop gives it back.
var realPath = os.Getenv("PATH")

// These tests run on a computer someone may be using, and no test may capture
// its screen: once the fake is built, the PATH is emptied for the whole test
// binary, so that no real ffmpeg is found.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ffvideo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	name := "fakeffmpeg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	fakeFFmpeg = filepath.Join(dir, name)
	build := exec.Command(goTool(), "build", "-o", fakeFFmpeg, "./testdata/fakeffmpeg")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build the fake ffmpeg: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	os.Setenv("PATH", "")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func goTool() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

// setFake sets FAKEFFMPEG_<name> to value, in pairs, for the test.
func setFake(t *testing.T, kv ...string) {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("FAKEFFMPEG_"+kv[i], kv[i+1])
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// fixture is a Source on the fake ffmpeg with a clock the test moves. It
// keeps every ffmpeg the Source starts, and checks at the end that each one
// ended and was waited for.
type fixture struct {
	t     *testing.T
	src   *Source
	clock *fakeClock
	rec   string

	mu    sync.Mutex
	procs []*proc
}

// newFixture makes a fixture for a 2560 by 1440 screen; env holds
// FAKEFFMPEG_ settings in pairs, without the prefix.
func newFixture(t *testing.T, platform string, env ...string) *fixture {
	t.Helper()
	return newFixtureSize(t, platform, 2560, 1440, env...)
}

func newFixtureSize(t *testing.T, platform string, w, h int, env ...string) *fixture {
	t.Helper()
	f := &fixture{t: t, rec: filepath.Join(t.TempDir(), "argv.jsonl")}
	setFake(t, append([]string{"RECORD", f.rec}, env...)...)
	src, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: platform, Display: ":9", ScreenW: w, ScreenH: h})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	f.src = src
	f.clock = &fakeClock{now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	src.now = f.clock.Now
	src.spawned = func(p *proc) {
		f.mu.Lock()
		f.procs = append(f.procs, p)
		f.mu.Unlock()
	}
	t.Cleanup(func() {
		src.StopVideo()
		f.noProcessLeft()
	})
	return f
}

// newSource is NewContext for a source that StopVideo alone ends.
func newSource(o Options) (*Source, error) { return NewContext(context.Background(), o) }

func (f *fixture) started() []*proc {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*proc(nil), f.procs...)
}

func (f *fixture) pid(i int) int { return f.started()[i].cmd.Process.Pid }

func (f *fixture) wantStarted(n int) {
	f.t.Helper()
	if got := len(f.started()); got != n {
		f.t.Fatalf("ffmpeg started %d times, want %d", got, n)
	}
}

// noProcessLeft checks that every ffmpeg the Source started has ended, was
// waited for, and is gone from the system.
func (f *fixture) noProcessLeft() {
	f.t.Helper()
	for _, p := range f.started() {
		pid := p.cmd.Process.Pid
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			f.t.Errorf("ffmpeg %d (%s) still runs", pid, p.capture)
			p.stop()
			continue
		}
		if p.cmd.ProcessState == nil {
			f.t.Errorf("ffmpeg %d was never waited for", pid)
		}
		if !processGone(pid) {
			f.t.Errorf("ffmpeg %d still exists", pid)
		}
	}
}

// processGone reports whether a process that was started has ended and was
// reaped.
func processGone(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	if runtime.GOOS == "windows" {
		// The process can be opened while something holds a handle to it; its
		// handle is signalled once it has ended.
		ended := make(chan struct{})
		go func() {
			p.Wait()
			close(ended)
		}()
		select {
		case <-ended:
			return true
		case <-time.After(2 * time.Second):
			return false
		}
	}
	defer p.Release()
	return p.Signal(syscall.Signal(0)) != nil
}

// unit waits for the next unit with data.
func (f *fixture) unit() session.VideoUnit {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		u, err := f.src.NextVideo(100 * time.Millisecond)
		if err != nil {
			f.t.Fatalf("NextVideo: %v", err)
		}
		if len(u.Data) > 0 {
			return u
		}
	}
	f.t.Fatal("no unit within 10s")
	return session.VideoUnit{}
}

// untilFrom takes units until the first one from process pid, which it
// returns. It must be a key.
func (f *fixture) untilFrom(pid int) session.VideoUnit {
	f.t.Helper()
	for i := 0; i < 2000; i++ {
		u := f.unit()
		if p, _ := mark(u.Data); p == pid {
			if !u.Key {
				f.t.Fatalf("the first unit from ffmpeg %d is not a key", pid)
			}
			return u
		}
	}
	f.t.Fatalf("no unit from ffmpeg %d", pid)
	return session.VideoUnit{}
}

// onlyFrom takes n units, which must all come from process pid, in order.
func (f *fixture) onlyFrom(pid, n int) {
	f.t.Helper()
	last := -1
	for i := 0; i < n; i++ {
		p, k := mark(f.unit().Data)
		if p != pid {
			f.t.Fatalf("unit from ffmpeg %d after the switch to %d", p, pid)
		}
		if last >= 0 && k != last+1 {
			f.t.Fatalf("picture %d after %d", k, last)
		}
		last = k
	}
}

// mark reads the process id and picture number the fake put in a unit.
func mark(u []byte) (pid, n int) {
	i := bytes.LastIndex(u, []byte("pid="))
	if i < 0 {
		return 0, -1
	}
	if _, err := fmt.Sscanf(string(u[i:]), "pid=%d n=%d", &pid, &n); err != nil {
		return 0, -1
	}
	return pid, n
}

type run struct {
	Pid  int      `json:"pid"`
	Args []string `json:"args"`
}

// runs reads what the fake recorded of its runs.
func runs(t *testing.T, path string) []run {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []run
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r run
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("record %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

// value is the argument after the last flag, or "".
func value(args []string, flag string) string {
	v := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			v = args[i+1]
		}
	}
	return v
}

// wantPair checks that flag is followed by want somewhere in args (-f, for
// one, comes for the input and for the output).
func wantPair(t *testing.T, args []string, flag, want string) {
	t.Helper()
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == want {
			return
		}
	}
	t.Errorf("no %s %s in %q", flag, want, args)
}

func TestArgsLowLatencyPerEncoder(t *testing.T) {
	// Each encoder's low-latency options, and the option that makes a forced
	// keyframe an IDR picture (h264_mf's are IDR without one).
	want := map[string][]string{
		"libx264":    {"-preset", "ultrafast", "-tune", "zerolatency", "-forced-idr", "1"},
		"h264_nvenc": {"-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-delay", "0", "-forced-idr", "1"},
		"h264_qsv":   {"-preset", "veryfast", "-async_depth", "1", "-forced_idr", "1"},
		"h264_amf":   {"-usage", "ultralowlatency", "-quality", "speed", "-forced_idr", "1"},
		"h264_mf":    {"-scenario", "display_remoting", "-hw_encoding", "1"},
	}
	const forced = "expr:if(isnan(prev_forced_t),gte(t,2),gte(t-prev_forced_t,2))"
	for _, c := range []struct {
		capture, platform string
		force             bool // the capture may run slower than 60 a second
	}{{"ddagrab", "windows", false}, {"gdigrab", "windows", true}, {"x11grab", "linux", true}} {
		for _, enc := range encoderOrder(c.platform) {
			args := Args(c.capture, enc, 3840, 2160, 3_000_000, ":0")
			if args == nil {
				t.Fatalf("%s %s: no arguments", c.capture, enc)
			}
			for _, p := range [][2]string{
				{"-loglevel", "error"}, {"-c:v", enc}, {"-bf", "0"}, {"-g", "120"},
				{"-b:v", "3000000"}, {"-maxrate", "3000000"}, {"-bufsize", "1500000"},
				{"-flush_packets", "1"},
				// Pictures as they come: a constant rate fills the encoder's
				// opening with a burst of copies; passthrough breaks timestamps.
				{"-fps_mode", "vfr"},
			} {
				wantPair(t, args, p[0], p[1])
			}
			for i := 0; i+1 < len(want[enc]); i += 2 {
				wantPair(t, args, want[enc][i], want[enc][i+1])
			}
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "-nostdin") {
				t.Errorf("%s %s: ffmpeg would read the console: %q", c.capture, enc, args)
			}
			if strings.Contains(joined, "passthrough") || strings.Contains(joined, "-vsync") {
				t.Errorf("%s %s: %q", c.capture, enc, args)
			}
			if got := value(args, "-force_key_frames"); c.force && got != forced || !c.force && got != "" {
				t.Errorf("%s %s: -force_key_frames %q", c.capture, enc, got)
			}
			if tail := args[len(args)-3:]; !reflect.DeepEqual(tail, []string{"-f", "h264", "-"}) {
				t.Errorf("%s %s: output %q, want raw H.264 on stdout", c.capture, enc, tail)
			}
			filter := value(args, "-vf") + value(args, "-filter_complex")
			format := "format=nv12"
			if enc == "libx264" {
				format = "format=yuv420p"
			}
			if !strings.Contains(filter, "scale=1920:1080") || !strings.HasSuffix(filter, format) {
				t.Errorf("%s %s: filter %q, want 1920x1080 in 4:2:0 (%s)", c.capture, enc, filter, format)
			}
		}
	}
	// windows and linux name their first captures.
	if !reflect.DeepEqual(Args("windows", "h264_qsv", 2560, 1440, 2_000_000, ""), Args("ddagrab", "h264_qsv", 2560, 1440, 2_000_000, "")) ||
		!reflect.DeepEqual(Args("linux", "libx264", 2560, 1440, 2_000_000, ":0"), Args("x11grab", "libx264", 2560, 1440, 2_000_000, ":0")) {
		t.Error("a platform's arguments are not its first capture's")
	}

	// Windows captures with Desktop Duplication first, at 60 a second.
	dda := value(Args("windows", "libx264", 2560, 1440, 2_000_000, ""), "-filter_complex")
	if !strings.HasPrefix(dda, "ddagrab=") || !strings.Contains(dda, "framerate=60") ||
		!strings.Contains(dda, "hwdownload,format=bgra,scale=1920:1080") {
		t.Errorf("ddagrab filter %q", dda)
	}
	// GDI captures the primary monitor alone, not the whole desktop.
	gdi := Args("gdigrab", "h264_qsv", 2560, 1440, 2_000_000, "")
	for _, p := range [][2]string{{"-f", "gdigrab"}, {"-framerate", "60"}, {"-offset_x", "0"}, {"-offset_y", "0"}, {"-video_size", "2560x1440"}, {"-i", "desktop"}} {
		wantPair(t, gdi, p[0], p[1])
	}
	x11 := Args("linux", "libx264", 1366, 768, 2_000_000, ":1")
	for _, p := range [][2]string{{"-f", "x11grab"}, {"-framerate", "60"}, {"-video_size", "1366x768"}, {"-i", ":1"}, {"-vf", "scale=1366:768:flags=bilinear,format=yuv420p"}} {
		wantPair(t, x11, p[0], p[1])
	}

	for name, args := range map[string][]string{
		"unknown encoder":    Args("windows", "libx264rgb", 1920, 1080, 2_000_000, ""),
		"unknown platform":   Args("darwin", "libx264", 1920, 1080, 2_000_000, ""),
		"x11 without screen": Args("linux", "libx264", 1920, 1080, 2_000_000, ""),
		"tiny screen":        Args("windows", "libx264", 1, 1080, 2_000_000, ""),
		"huge screen":        Args("windows", "libx264", 20000, 1080, 2_000_000, ""),
		"no bitrate":         Args("windows", "libx264", 1920, 1080, 0, ""),
	} {
		if args != nil {
			t.Errorf("%s: %q, want nil", name, args)
		}
	}

	for _, c := range []struct{ w, h, vw, vh int }{
		{3840, 2160, 1920, 1080}, {2560, 1600, 1920, 1200}, {1920, 1080, 1920, 1080},
		{1080, 1920, 1080, 1920}, {2160, 3840, 1080, 1920}, {1366, 768, 1366, 768},
		{1365, 767, 1364, 766}, {3440, 1440, 1920, 802}, {5120, 1440, 1920, 540},
	} {
		if vw, vh := VideoSize(c.w, c.h); vw != c.vw || vh != c.vh {
			t.Errorf("video for %dx%d is %dx%d, want %dx%d", c.w, c.h, vw, vh, c.vw, c.vh)
		}
	}

	// The trial encode uses the capture's output options, all of them, so that
	// one ffmpeg does not know fails the probe and not a session.
	for _, rate := range []string{rateFPSMode, rateVsync} {
		for _, c := range []struct{ capture, encoder string }{{"x11grab", "libx264"}, {"x11grab", "h264_nvenc"}, {"gdigrab", "h264_qsv"}} {
			capture := captureArgs(c.capture, c.encoder, 2560, 1440, 2_000_000, ":0", rate)
			trial := trialArgs(c.encoder, 2560, 1440, 2_000_000, rate)
			from := slices.Index(capture, "-force_key_frames")
			if from < 0 || len(trial) < len(capture)-from || !reflect.DeepEqual(trial[len(trial)-len(capture)+from:], capture[from:]) {
				t.Errorf("%s %s: the trial %q does not end as the capture %q", c.capture, c.encoder, trial, capture)
			}
			wantPair(t, trial, rate, "vfr")
			wantPair(t, trial, "-i", "color=c=black:s=1920x1080:r=60")
		}
	}
}

const sampleEncoders = `Encoders:
 V..... = Video
 A..... = Audio
 S..... = Subtitle
 .F.... = Frame-level multithreading
 ..S... = Slice-level multithreading
 ...X.. = Codec is experimental
 ....B. = Supports draw_horiz_band
 .....D = Supports direct rendering method 1
 ------
 V....D a64multi             Multicolor charset for Commodore 64 (codec a64_multi)
 V....D libx264rgb           libx264 H.264 / AVC / MPEG-4 AVC / MPEG-4 part 10 RGB (codec h264)
 V....D h264_amf             AMD AMF H.264 Encoder (codec h264)
 V..... h264_qsv             H.264 / AVC / MPEG-4 AVC / MPEG-4 part 10 (Intel Quick Sync Video acceleration) (codec h264)
 A....D aac                  AAC (Advanced Audio Coding)
`

func TestEncoderOrderPerPlatform(t *testing.T) {
	if got := encoderOrder("windows"); !reflect.DeepEqual(got, []string{"h264_nvenc", "h264_qsv", "h264_amf", "h264_mf", "libx264"}) {
		t.Errorf("windows encoders %q", got)
	}
	if got := encoderOrder("linux"); !reflect.DeepEqual(got, []string{"h264_nvenc", "libx264"}) {
		t.Errorf("linux encoders %q", got)
	}
	if got := captureOrder("windows"); !reflect.DeepEqual(got, []string{"ddagrab", "gdigrab"}) {
		t.Errorf("windows captures %q", got)
	}
	if got := captureOrder("linux"); !reflect.DeepEqual(got, []string{"x11grab"}) {
		t.Errorf("linux captures %q", got)
	}
	if encoderOrder("darwin") != nil || captureOrder("darwin") != nil {
		t.Error("darwin has an order")
	}

	// By name, not by substring: libx264rgb is not libx264.
	if got := parseEncoders(sampleEncoders); !reflect.DeepEqual(got, []string{"a64multi", "libx264rgb", "h264_amf", "h264_qsv"}) {
		t.Errorf("parsed %q", got)
	}
	listed := []string{"libx264rgb", "h264_qsv", "libx264", "mjpeg"}
	if got := usableOrder("windows", listed); !reflect.DeepEqual(got, []string{"h264_qsv", "libx264"}) {
		t.Errorf("windows picks %q", got)
	}
	if got := usableOrder("linux", listed); !reflect.DeepEqual(got, []string{"libx264"}) {
		t.Errorf("linux picks %q", got)
	}
	if got := usableOrder("windows", []string{"libx264rgb", "mjpeg"}); got != nil {
		t.Errorf("picks %q from no H.264 encoder", got)
	}

	t.Run("from ffmpeg -encoders", func(t *testing.T) {
		setFake(t, "ENCODERS", "libx264rgb,h264_qsv,libx264,mjpeg")
		want := map[string]string{"windows": "h264_qsv", "linux": "libx264"}
		for _, platform := range []string{"windows", "linux"} {
			listed, err := listEncoders(t.Context(), fakeFFmpeg)
			if err != nil {
				t.Fatal(err)
			}
			if got := usableOrder(platform, listed); len(got) == 0 || got[0] != want[platform] {
				t.Errorf("%s: %q, want %q first", platform, got, want[platform])
			}
		}
	})

	// Hardware encoders whose trials hang cannot use up the time kept for the
	// last one, libx264.
	t.Run("hanging hardware trials leave libx264 its time", func(t *testing.T) {
		setFake(t, "TRIAL_MS", "5000", "TRIAL_SLOW", "h264_nvenc,h264_qsv,h264_amf,h264_mf")
		start := time.Now()
		src, err := newWithin(context.Background(), Options{FFmpeg: fakeFFmpeg, Platform: "windows", ScreenW: 1920, ScreenH: 1080},
			300*time.Millisecond, time.Second, 300*time.Millisecond)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if src.encoder != "libx264" {
			t.Errorf("uses %s", src.encoder)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("New took %v, bound 1s", took)
		}
	})

	// A stock build lists hardware encoders the computer may not have: the
	// first one that opens is used.
	t.Run("listed but will not open", func(t *testing.T) {
		setFake(t, "FAIL", "h264_nvenc,h264_qsv")
		for platform, want := range map[string]string{"windows": "h264_amf", "linux": "libx264"} {
			src, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: platform, Display: ":0", ScreenW: 1920, ScreenH: 1080})
			if err != nil {
				t.Fatalf("%s: %v", platform, err)
			}
			if src.encoder != want {
				t.Errorf("%s uses %s, want %s", platform, src.encoder, want)
			}
		}
	})
}

func TestPreferredEncoderIsTriedFirst(t *testing.T) {
	trials := func(t *testing.T, prefer, fail string) (used string, tried []string) {
		t.Helper()
		log := filepath.Join(t.TempDir(), "runs")
		setFake(t, "RECORD", log, "FAIL", fail)
		src, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: "windows", Prefer: prefer, ScreenW: 1920, ScreenH: 1080})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs(t, log) {
			if enc := value(r.Args, "-c:v"); enc != "" {
				tried = append(tried, enc)
			}
		}
		return src.Encoder(), tried
	}
	for _, c := range []struct {
		name, prefer, fail, used string
		tried                    []string
	}{
		{"none", "", "", "h264_nvenc", []string{"h264_nvenc"}},
		{"one that works", "h264_amf", "h264_nvenc,h264_qsv", "h264_amf", []string{"h264_amf"}},
		{"one that fails now", "h264_amf", "h264_amf,h264_nvenc", "h264_qsv", []string{"h264_amf", "h264_nvenc", "h264_qsv"}},
		{"one that is not listed", "h264_other", "", "h264_nvenc", []string{"h264_nvenc"}},
	} {
		if used, tried := trials(t, c.prefer, c.fail); used != c.used || !reflect.DeepEqual(tried, c.tried) {
			t.Errorf("%s: uses %q after trying %q, want %q after %q", c.name, used, tried, c.used, c.tried)
		}
	}
}

func TestMissingFFmpegMeansNoVideo(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-ffmpeg-here")
	_, err := newSource(Options{FFmpeg: missing, Platform: "windows", ScreenW: 1920, ScreenH: 1080})
	// Not "ffmpeg" alone, which the path in the error has anyway.
	if err == nil || !strings.Contains(err.Error(), "ffmpeg not found") {
		t.Errorf("New without ffmpeg: %v", err)
	}

	t.Run("no H.264 encoder", func(t *testing.T) {
		setFake(t, "ENCODERS", "mjpeg,libx264rgb")
		if _, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: "windows", ScreenW: 1920, ScreenH: 1080}); err == nil {
			t.Error("New without an H.264 encoder")
		}
	})
	t.Run("no encoder opens", func(t *testing.T) {
		setFake(t, "FAIL", "all")
		if _, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: "linux", Display: ":0", ScreenW: 1920, ScreenH: 1080}); err == nil {
			t.Error("New when no encoder opens")
		}
	})
	t.Run("no capture works", func(t *testing.T) {
		f := newFixture(t, "windows", "FAIL", "ddagrab,gdigrab")
		if _, _, err := f.src.StartVideo("h264", 2_000_000); err == nil {
			t.Fatal("StartVideo when no capture works")
		}
		f.wantStarted(2) // ddagrab, then gdigrab
		if _, err := f.src.NextVideo(10 * time.Millisecond); err == nil {
			t.Error("NextVideo after a failed start")
		}
		f.noProcessLeft()
	})
	t.Run("ffmpeg sends nothing", func(t *testing.T) {
		// Each capture waits at most startWait, and all of them startTotal.
		for _, c := range []struct {
			each, total time.Duration
			tried       int
		}{
			{time.Second, 1200 * time.Millisecond, 2}, // the second capture gets what is left
			{time.Second, 400 * time.Millisecond, 1},  // nothing is left for it
		} {
			f := newFixture(t, "windows", "SILENT", "1")
			f.src.startWait, f.src.startTotal = c.each, c.total
			start := time.Now()
			if _, _, err := f.src.StartVideo("h264", 2_000_000); err == nil {
				t.Fatal("StartVideo with an ffmpeg that sends nothing")
			}
			if took := time.Since(start); took > c.total+400*time.Millisecond {
				t.Errorf("StartVideo took %v, bound %v", took, c.total)
			}
			f.wantStarted(c.tried)
			f.noProcessLeft()
		}
	})
	t.Run("trial encodes take too long", func(t *testing.T) {
		setFake(t, "TRIAL_MS", "2000")
		start := time.Now()
		_, err := newWithin(context.Background(), Options{FFmpeg: fakeFFmpeg, Platform: "windows", ScreenW: 1920, ScreenH: 1080},
			300*time.Millisecond, 700*time.Millisecond, 200*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "not tried") {
			t.Errorf("New: %v", err)
		}
		if took := time.Since(start); took > 700*time.Millisecond+time.Second {
			t.Errorf("New took %v, bound 700ms", took)
		}
	})
	t.Run("not h264", func(t *testing.T) {
		f := newFixture(t, "linux")
		if _, _, err := f.src.StartVideo("vp8", 2_000_000); err == nil {
			t.Error("StartVideo for vp8")
		}
		f.wantStarted(0)
		// Calls before a start do nothing.
		f.src.SetBitrate(1_000_000)
		f.src.RequestKeyFrame()
		f.src.StopVideo()
		f.wantStarted(0)
	})
	t.Run("bad options", func(t *testing.T) {
		t.Setenv("DISPLAY", "")
		for name, o := range map[string]Options{
			"darwin":     {FFmpeg: fakeFFmpeg, Platform: "darwin", ScreenW: 1920, ScreenH: 1080},
			"no screen":  {FFmpeg: fakeFFmpeg, Platform: "windows"},
			"no display": {FFmpeg: fakeFFmpeg, Platform: "linux", ScreenW: 1920, ScreenH: 1080},
		} {
			if _, err := newSource(o); err == nil {
				t.Errorf("%s: New made a Source", name)
			}
		}
	})
}

func TestUnitsFlowAndFirstIsKey(t *testing.T) {
	f := newFixture(t, "windows", "GOP", "30")
	w, h, err := f.src.StartVideo("h264", 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if w != 1920 || h != 1080 {
		t.Errorf("video %dx%d for a 2560x1440 screen, want 1920x1080", w, h)
	}
	first := f.unit()
	if !first.Key || first.Still != nil {
		t.Fatalf("first unit key=%v still=%d bytes", first.Key, len(first.Still))
	}
	if !bytes.HasPrefix(first.Data, []byte{0, 0, 0, 1, 0x67}) || !bytes.Contains(first.Data, []byte{0, 0, 0, 1, 0x68}) ||
		!bytes.Contains(first.Data, []byte{0, 0, 0, 1, 0x65}) {
		t.Fatalf("first unit is not SPS, PPS, IDR: % x", first.Data)
	}
	pid := f.pid(0)
	if p, n := mark(first.Data); p != pid || n != 0 {
		t.Fatalf("first unit is picture %d of %d", n, p)
	}
	// In order and none skipped, but for the units a key replaces when they
	// wait too long (a slow test machine).
	last := 0
	for i := 1; i <= 70; i++ {
		u := f.unit()
		p, n := mark(u.Data)
		if p != pid || n <= last || n != last+1 && !u.Key {
			t.Fatalf("unit %d is picture %d of ffmpeg %d after picture %d of %d", i, n, p, last, pid)
		}
		last = n
		if u.Key != (n%30 == 0) {
			t.Fatalf("picture %d key=%v", n, u.Key)
		}
		if u.Key && !bytes.HasPrefix(u.Data, []byte{0, 0, 0, 1, 0x67}) {
			t.Fatalf("key %d has no SPS in front", n)
		}
	}
	// ffmpeg ran with exactly the arguments Args gives.
	wantArgs := Args("windows", f.src.encoder, 2560, 1440, 2_000_000, "")
	found := false
	for _, r := range runs(t, f.rec) {
		if r.Pid == pid {
			found = true
			if !reflect.DeepEqual(r.Args, wantArgs) {
				t.Errorf("ffmpeg ran with %q, want %q", r.Args, wantArgs)
			}
		}
	}
	if !found {
		t.Error("the fake recorded no run of the capture")
	}

	// A start releases what ran before.
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.started()[0].done:
	default:
		t.Fatal("the first ffmpeg still runs after a second start")
	}
	if u := f.unit(); !u.Key {
		t.Error("the second start's first unit is not a key")
	} else if p, _ := mark(u.Data); p != f.pid(1) {
		t.Errorf("unit from %d, want the second start's %d", p, f.pid(1))
	}
	// Start, stop, and start again.
	f.src.StopVideo()
	f.noProcessLeft()
	if _, err := f.src.NextVideo(10 * time.Millisecond); err == nil {
		t.Error("NextVideo after StopVideo")
	}
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	if u := f.unit(); !u.Key {
		t.Error("a start after a stop does not begin with a key")
	}

	t.Run("odd screen", func(t *testing.T) {
		g := newFixtureSize(t, "linux", 1365, 767)
		w, h, err := g.src.StartVideo("h264", 2_000_000)
		if err != nil {
			t.Fatal(err)
		}
		if w != 1364 || h != 766 {
			t.Errorf("video %dx%d, want 1364x766", w, h)
		}
	})
}

func TestFallsBackToTheNextCapture(t *testing.T) {
	f := newFixture(t, "windows", "FAIL", "ddagrab")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.wantStarted(2)
	if c := f.started()[1].capture; c != "gdigrab" {
		t.Fatalf("fell back to %s", c)
	}
	if p, _ := mark(f.unit().Data); p != f.pid(1) {
		t.Fatal("video does not come from gdigrab")
	}
	// Once ddagrab failed and gdigrab worked, the starts and restarts of the
	// next minute go straight to gdigrab.
	f.src.StopVideo()
	f.clock.Add(50 * time.Second)
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.wantStarted(3)
	f.unit()
	f.clock.Add(3 * time.Second)
	f.src.RequestKeyFrame()
	f.wantStarted(4)
	for i, p := range f.started()[2:] {
		if p.capture != "gdigrab" {
			t.Errorf("run %d used %s", i+2, p.capture)
		}
	}
	// A minute on, ddagrab is tried first again: what made it fail may have
	// passed. Here it fails again, and gdigrab is kept for another minute.
	f.src.StopVideo()
	f.clock.Add(7 * time.Second)
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.wantStarted(6)
	if a, b := f.started()[4].capture, f.started()[5].capture; a != "ddagrab" || b != "gdigrab" {
		t.Fatalf("a minute on, tried %s then %s", a, b)
	}
	f.src.StopVideo()
	f.clock.Add(59 * time.Second)
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.wantStarted(7)
	if c := f.started()[6].capture; c != "gdigrab" {
		t.Errorf("within the minute, started with %s", c)
	}
}

func TestBitrateRestartPolicy(t *testing.T) {
	f := newFixture(t, "linux")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	// Halved at once: a change of 30% or more, but too soon after the start.
	f.src.SetBitrate(1_000_000)
	f.wantStarted(1)
	f.clock.Add(4900 * time.Millisecond)
	f.unit()
	f.wantStarted(1)
	// Five seconds on, the change that waited is made without being asked again.
	f.clock.Add(100 * time.Millisecond)
	f.unit()
	f.wantStarted(2)
	second := f.started()[1]
	if second.bitrate != 1_000_000 || value(second.cmd.Args, "-b:v") != "1000000" {
		t.Fatalf("restarted at %d (%q)", second.bitrate, value(second.cmd.Args, "-b:v"))
	}
	f.untilFrom(f.pid(1)) // a restart begins with a keyframe
	f.onlyFrom(f.pid(1), 10)
	select {
	case <-f.started()[0].done:
	case <-time.After(5 * time.Second):
		t.Fatal("the first ffmpeg still runs after the switch")
	}

	// Under 30% of what runs restarts nothing, however long ago the last one was.
	f.clock.Add(6 * time.Second)
	f.src.SetBitrate(1_250_000)
	f.src.SetBitrate(1_299_999)
	f.unit()
	f.wantStarted(2)
	f.src.SetBitrate(1_300_000) // 30% exactly
	f.wantStarted(3)
	f.src.SetBitrate(2_000_000) // far, but too soon
	f.wantStarted(3)
	f.untilFrom(f.pid(2))
	// Back within 30% of what runs: nothing is left waiting.
	f.src.SetBitrate(1_350_000)
	f.clock.Add(6 * time.Second)
	f.unit()
	f.wantStarted(3)
	f.src.SetBitrate(910_000) // 30% down
	f.wantStarted(4)
	f.untilFrom(f.pid(3))
	if b := f.started()[3].bitrate; b != 910_000 {
		t.Errorf("restarted at %d", b)
	}
}

func TestKeyRequestPolicy(t *testing.T) {
	f := newFixture(t, "windows") // no keyframe but the first
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.src.RequestKeyFrame() // a key just came
	f.clock.Add(1900 * time.Millisecond)
	f.src.RequestKeyFrame()
	f.wantStarted(1)
	f.clock.Add(100 * time.Millisecond)
	f.src.RequestKeyFrame() // none in the last 2 s
	f.wantStarted(2)
	f.src.RequestKeyFrame()
	f.clock.Add(time.Second)
	f.src.RequestKeyFrame() // the restart's key is on its way
	f.wantStarted(2)
	f.untilFrom(f.pid(1))
	f.onlyFrom(f.pid(1), 5)
	f.clock.Add(1500 * time.Millisecond)
	f.src.RequestKeyFrame()
	f.wantStarted(2)
	f.clock.Add(600 * time.Millisecond)
	f.src.RequestKeyFrame()
	f.wantStarted(3)
	f.untilFrom(f.pid(2))

	t.Run("keys that come by themselves", func(t *testing.T) {
		g := newFixture(t, "linux", "GOP", "6")
		if _, _, err := g.src.StartVideo("h264", 2_000_000); err != nil {
			t.Fatal(err)
		}
		g.unit()
		for i := 0; i < 5; i++ {
			g.clock.Add(3 * time.Second)
			for !g.unit().Key {
			}
			g.src.RequestKeyFrame()
		}
		g.wantStarted(1)
	})
}

func TestQueueOverflowAsksForKey(t *testing.T) {
	f := newFixture(t, "linux", "FPS", "400") // no keyframe but the first
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	first := f.started()[0]
	// Nobody takes units until the queue is full and one is dropped.
	deadline := time.Now().Add(10 * time.Second)
	for !first.overflow.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the queue never overflowed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The queue holds what came before the drop; nothing after it got in.
	if n := len(first.units); n != queueUnits {
		t.Fatalf("%d units wait, want a full queue of %d", n, queueUnits)
	}
	f.clock.Add(3 * time.Second)
	// The next NextVideo asks for the restart. What waited comes in order,
	// for as long as it is handed out before the restart's key takes over.
	last := 0
	for {
		u := f.unit()
		p, n := mark(u.Data)
		if p != first.cmd.Process.Pid {
			if !u.Key {
				t.Fatal("the unit after the overflow is not a key")
			}
			break
		}
		if n != last+1 || n > queueUnits {
			t.Fatalf("picture %d after %d", n, last)
		}
		last = n
	}
	f.wantStarted(2)
}

func TestKeyDropsALaggingQueue(t *testing.T) {
	f := newFixture(t, "linux", "FPS", "400", "GOP", "40")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	first := f.started()[0]
	// Nobody takes units: they pile up until a key comes, which replaces
	// them, as the viewer is better off at the key than behind the screen.
	deadline := time.Now().Add(10 * time.Second)
	for len(first.units) < 2*lagUnits {
		if time.Now().After(deadline) {
			t.Fatal("units never piled up")
		}
		time.Sleep(time.Millisecond)
	}
	for len(first.units) >= 2*lagUnits {
		if time.Now().After(deadline) {
			t.Fatal("no key replaced the units waiting")
		}
		time.Sleep(time.Millisecond)
	}
	u := f.unit()
	if _, n := mark(u.Data); !u.Key || n == 0 || n%40 != 0 {
		t.Fatalf("after the pile-up came picture %d (key=%v), want a later key", n, u.Key)
	}
	f.wantStarted(1)
}

func TestEncoderExitEndsVideoAndLeavesNoProcess(t *testing.T) {
	f := newFixture(t, "windows", "EXIT_AFTER", "20")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	units := 0
	var err error
	deadline := time.Now().Add(10 * time.Second)
	for err == nil {
		if time.Now().After(deadline) {
			t.Fatal("NextVideo never reported the end")
		}
		var u session.VideoUnit
		u, err = f.src.NextVideo(100 * time.Millisecond)
		if len(u.Data) > 0 {
			units++
		}
	}
	if !strings.Contains(err.Error(), "capture lost") {
		t.Errorf("error %q does not carry ffmpeg's message", err)
	}
	if units == 0 || units > 20 {
		t.Errorf("%d units from 20 pictures", units)
	}
	// Reaped already, before StopVideo.
	f.noProcessLeft()
	if _, err := f.src.NextVideo(10 * time.Millisecond); err == nil {
		t.Error("the video went on after ffmpeg ended")
	}
	// Nothing restarts an encoder that ended.
	f.clock.Add(10 * time.Second)
	f.src.SetBitrate(500_000)
	f.src.RequestKeyFrame()
	f.wantStarted(1)
	f.src.StopVideo()
	f.noProcessLeft()

	t.Run("during a restart", func(t *testing.T) {
		// Each run waits 1 s, then fails half a second into its pictures: the
		// first one dies while the restart's is still waiting.
		g := newFixture(t, "linux", "EXIT_AFTER", "30", "DELAY_MS", "1000")
		if _, _, err := g.src.StartVideo("h264", 2_000_000); err != nil {
			t.Fatal(err)
		}
		g.unit()
		g.clock.Add(3 * time.Second)
		g.src.RequestKeyFrame()
		g.wantStarted(2)
		deadline := time.Now().Add(10 * time.Second)
		for {
			if time.Now().After(deadline) {
				t.Fatal("NextVideo never reported the end")
			}
			if _, err := g.src.NextVideo(100 * time.Millisecond); err != nil {
				break
			}
		}
		g.noProcessLeft()
	})
}

func TestNextVideoReturnsWithinWait(t *testing.T) {
	const wait = 100 * time.Millisecond
	const slack = 400 * time.Millisecond // a loaded machine under the race detector
	f := newFixture(t, "linux", "FPS", "2")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	timed := func(wait time.Duration) (session.VideoUnit, time.Duration) {
		start := time.Now()
		u, err := f.src.NextVideo(wait)
		if err != nil {
			t.Fatalf("NextVideo: %v", err)
		}
		return u, time.Since(start)
	}
	if u, took := timed(wait); !u.Key || took > slack {
		t.Fatalf("the first unit (key=%v) took %v", u.Key, took)
	}
	empty := 0
	for i := 0; i < 8; i++ {
		u, took := timed(wait)
		if took > wait+slack {
			t.Fatalf("NextVideo(%v) took %v", wait, took)
		}
		if len(u.Data) == 0 {
			empty++
		}
	}
	if empty == 0 {
		t.Error("nothing came in time, yet NextVideo always had a unit")
	}

	// The same while a restart's ffmpeg is slow to start.
	setFake(t, "DELAY_MS", "1500")
	f.clock.Add(3 * time.Second)
	f.src.RequestKeyFrame()
	f.wantStarted(2)
	for i := 0; i < 5; i++ {
		if _, took := timed(wait); took > wait+slack {
			t.Fatalf("NextVideo(%v) during a restart took %v", wait, took)
		}
	}

	// A StopVideo during a NextVideo waits for it, and no longer.
	const long = 300 * time.Millisecond
	took := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		f.src.NextVideo(long)
		took <- time.Since(start)
	}()
	start := time.Now()
	f.src.StopVideo()
	if d := time.Since(start); d > long+slack {
		t.Errorf("StopVideo took %v", d)
	}
	if d := <-took; d > long+slack {
		t.Errorf("NextVideo during StopVideo took %v", d)
	}
	f.noProcessLeft()
	if _, err := f.src.NextVideo(wait); err == nil {
		t.Error("NextVideo after StopVideo")
	}
}

// A launcher that stands in for ffmpeg, as some package managers install,
// runs the real ffmpeg as a child that keeps the output open after the
// launcher is killed. Neither a restart's switch nor StopVideo may wait on it,
// and the child must end too.
func TestAChildHoldingTheOutputHoldsNothingUp(t *testing.T) {
	const wait = 100 * time.Millisecond
	const slack = 400 * time.Millisecond
	f := newFixture(t, "linux", "SHIM", "1")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	child1, _ := mark(f.unit().Data)
	if child1 == f.pid(0) {
		t.Fatal("the launcher made the pictures itself")
	}
	f.clock.Add(3 * time.Second)
	f.src.RequestKeyFrame()
	f.wantStarted(2)
	var child2 int
	deadline := time.Now().Add(10 * time.Second)
	for child2 == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the restart never switched")
		}
		start := time.Now()
		u, err := f.src.NextVideo(wait)
		if took := time.Since(start); took > wait+slack {
			t.Fatalf("NextVideo took %v across the switch", took)
		}
		if err != nil {
			t.Fatal(err)
		}
		if p, _ := mark(u.Data); len(u.Data) > 0 && p != child1 {
			if !u.Key {
				t.Fatal("the first unit after the switch is not a key")
			}
			child2 = p
		}
	}
	start := time.Now()
	f.src.StopVideo()
	if took := time.Since(start); took > waitDelay+slack {
		t.Errorf("StopVideo took %v", took)
	}
	f.noProcessLeft()
	if n := f.childrenGone(); n != 2 {
		t.Errorf("%d children recorded, want 2", n)
	}
}

// childrenGone waits for every launcher's child, the runs the fake recorded
// that the Source did not start itself, to end, and counts them.
func (f *fixture) childrenGone() int {
	f.t.Helper()
	ours := map[int]bool{}
	for _, p := range f.started() {
		ours[p.cmd.Process.Pid] = true
	}
	children := 0
	for _, r := range runs(f.t, f.rec) {
		if ours[r.Pid] || value(r.Args, "-f") != "h264" || slices.Contains(r.Args, "lavfi") { // not a capture
			continue
		}
		children++
		deadline := time.Now().Add(5 * time.Second)
		for !processGone(r.Pid) {
			if time.Now().After(deadline) {
				f.t.Errorf("the launcher's child %d still runs", r.Pid)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return children
}

// StopVideo halts every process before it waits for any: two that each take
// waitDelay to reap take about that together, not twice it.
func TestStopTakesTheSlowestNotTheSum(t *testing.T) {
	// Launchers whose children hold the error output open and write nothing
	// for 3 s after their fourth picture: each reap takes waitDelay.
	f := newFixture(t, "linux", "SHIM", "1", "PAUSE_AFTER", "4", "PAUSE_MS", "3000")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.clock.Add(3 * time.Second)
	f.src.RequestKeyFrame()
	f.wantStarted(2)
	first, second := f.started()[0], f.started()[1]
	deadline := time.Now().Add(10 * time.Second)
	// Both children have sent their four pictures and paused.
	for len(first.units) < 2 || len(second.units) < 3 {
		if time.Now().After(deadline) {
			t.Fatal("the children never reached their pause")
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	f.src.StopVideo()
	took := time.Since(start)
	if took < waitDelay-100*time.Millisecond {
		t.Errorf("StopVideo took %v: the children did not hold it up, the test shows nothing", took)
	}
	if took > waitDelay+300*time.Millisecond {
		t.Errorf("StopVideo took %v for two processes of %v each", took, waitDelay)
	}
	f.noProcessLeft()
	if n := f.childrenGone(); n != 2 {
		t.Errorf("%d children recorded, want 2", n)
	}
}

// An encoder that allows one session at a time: a restart's ffmpeg fails
// while the old one runs. After two such failures in a row, restarts stop
// the old ffmpeg first.
func TestRestartsOneAtATimeWhenTwoCannotRun(t *testing.T) {
	f := newFixture(t, "linux", "SESSION", freeAddr(t))
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.failRestarts()
	for j := 0; j < 2; j++ {
		old := f.started()[len(f.started())-1]
		if j == 0 {
			old = f.started()[0]
			f.clock.Add(3 * time.Second)
			f.src.RequestKeyFrame()
			if old.ended() {
				t.Fatal("stopped the video for a keyframe that comes by itself sooner")
			}
		}
		f.restartOneAtATime(old)
	}

	// A new start begins with restarts beside the running ffmpeg again.
	f.src.StopVideo()
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.failRestarts()
	// And one at a time lasts oneAtATimeFor at most: a second before, it
	// holds (restartOneAtATime moves the clock 5 s on).
	f.clock.Add(oneAtATimeFor - 6*time.Second)
	running := f.started()[len(f.started())-restartTries-1]
	f.restartOneAtATime(running)
	f.clock.Add(2 * time.Second)
	running = f.started()[len(f.started())-1]
	f.src.RequestKeyFrame()
	if running.ended() {
		t.Fatal("still one at a time after oneAtATimeFor")
	}
}

// freeAddr is a loopback address nobody listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// failRestarts makes restartTries restarts beside the running ffmpeg, each
// of which fails at once (FAKEFFMPEG_SESSION), and checks that the running
// one goes on and keeps its place. After it, restarts are one at a time.
func (f *fixture) failRestarts() {
	f.t.Helper()
	running := f.started()[len(f.started())-1]
	for i := 1; i <= restartTries; i++ {
		f.clock.Add(3 * time.Second)
		f.src.RequestKeyFrame()
		n := len(f.started())
		failed := f.started()[n-1]
		if failed == running {
			f.t.Fatal("no restart was made")
		}
		if running.ended() {
			f.t.Fatal("a restart beside the running ffmpeg stopped it")
		}
		select {
		case <-failed.done:
		case <-time.After(5 * time.Second):
			f.t.Fatal("the second session did not fail")
		}
		// The failed restart is dropped and the running ffmpeg goes on.
		if p, _ := mark(f.unit().Data); p != running.cmd.Process.Pid {
			f.t.Fatalf("unit from %d during failed restart %d", p, i)
		}
	}
}

// restartOneAtATime asks for a keyframe and checks that the restart stopped
// old before the new ffmpeg, whose key and units then come in order.
func (f *fixture) restartOneAtATime(old *proc) {
	f.t.Helper()
	n := len(f.started())
	f.clock.Add(5 * time.Second)
	f.src.SetBitrate(12_000_000) // a raise waits, also when a keyframe is made
	f.src.RequestKeyFrame()
	f.wantStarted(n + 1)
	if got := f.started()[n].bitrate; got != old.bitrate {
		f.t.Fatalf("restarted for a keyframe at %d, want %d", got, old.bitrate)
	}
	if !old.ended() {
		f.t.Fatal("the old ffmpeg still runs: one at a time stops it first")
	}
	f.untilFrom(f.pid(n))
	f.onlyFrom(f.pid(n), 5)
}

// One at a time, a bitrate the encoder refuses leaves video at the bitrate
// that ran before instead of ending it; when that fails too, video ends.
func TestRefusedBitrateKeepsTheOldOne(t *testing.T) {
	f := newFixture(t, "linux", "SESSION", freeAddr(t), "FAIL", "1100000")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.failRestarts()
	f.clock.Add(6 * time.Second)
	f.src.SetBitrate(1_100_000) // refused: that ffmpeg fails at once
	n := len(f.started())
	refused := f.started()[n-1]
	if refused.bitrate != 1_100_000 {
		t.Fatalf("restarted at %d", refused.bitrate)
	}
	select {
	case <-refused.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the refused bitrate's ffmpeg did not fail")
	}
	u := f.unit()
	f.wantStarted(n + 1)
	restored := f.started()[n]
	if p, _ := mark(u.Data); !u.Key || p != restored.cmd.Process.Pid || restored.bitrate != 2_000_000 {
		t.Fatalf("after the refusal: key=%v from %d at %d", u.Key, p, restored.bitrate)
	}
	f.onlyFrom(restored.cmd.Process.Pid, 5)
	// The refused bitrate is not tried again by itself.
	f.clock.Add(6 * time.Second)
	f.unit()
	f.wantStarted(n + 1)

	// When the bitrate that ran before fails as well, video ends.
	setFake(t, "FAIL", "all")
	f.src.SetBitrate(1_100_000)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("video went on with no ffmpeg that works")
		}
		if _, err := f.src.NextVideo(100 * time.Millisecond); err != nil {
			break
		}
	}
	f.wantStarted(n + 3)
}

// A first capture retried after a fallback, which hangs, leaves the capture
// that took over enough of StartVideo's time.
func TestRetriedFirstCaptureLeavesTimeForTheFallback(t *testing.T) {
	f := newFixture(t, "windows", "FAIL", "ddagrab", "DELAY_MS", "300")
	f.src.startWait, f.src.startTotal, f.src.retryWait = time.Second, 1200*time.Millisecond, 400*time.Millisecond
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.src.StopVideo()
	// A minute on ddagrab is tried again, and now hangs instead of failing.
	setFake(t, "FAIL", "", "SILENT", "ddagrab")
	f.clock.Add(fallbackFor)
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatalf("StartVideo: %v", err)
	}
	f.wantStarted(4)
	if a, b := f.started()[2].capture, f.started()[3].capture; a != "ddagrab" || b != "gdigrab" {
		t.Errorf("tried %s then %s", a, b)
	}
	if u := f.unit(); !u.Key {
		t.Error("no key from gdigrab")
	}
}

func TestFailedRestartKeepsVideo(t *testing.T) {
	f := newFixture(t, "windows", "FAIL", "1100000")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.unit()
	f.clock.Add(6 * time.Second)
	f.src.SetBitrate(1_100_000) // that ffmpeg fails at once
	f.wantStarted(2)
	failed := f.started()[1]
	select {
	case <-failed.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the failing restart never ended")
	}
	// The running ffmpeg goes on, and the restart is not tried again at once.
	f.onlyFrom(f.pid(0), 30)
	f.wantStarted(2)
	f.clock.Add(5 * time.Second)
	f.unit()
	f.wantStarted(3)
}

// realDesktopWanted is the rule: all three variables, with exactly these
// values. runner is what tells GitHub's own machines from a self-hosted one,
// which may be somebody's computer.
func realDesktopWanted(asked, onGitHub, runner string) bool {
	return asked == "1" && onGitHub == "true" && runner == "github-hosted"
}

func needRealDesktop(t *testing.T) {
	t.Helper()
	if !realDesktopWanted(os.Getenv("MNET_REAL_DESKTOP"), os.Getenv("GITHUB_ACTIONS"), os.Getenv("RUNNER_ENVIRONMENT")) {
		t.Skip("captures the real screen: runs only on GitHub's own runners (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted) with MNET_REAL_DESKTOP=1")
	}
	t.Setenv("PATH", realPath)
}

func TestRealDesktopIsOnlyForTheRunner(t *testing.T) {
	for _, c := range []struct {
		asked, onGitHub, runner string
		want                    bool
	}{
		{"1", "true", "github-hosted", true},
		{"", "", "", false}, {"1", "", "", false}, {"", "true", "github-hosted", false}, {"1", "", "github-hosted", false},
		{"0", "true", "github-hosted", false}, {"true", "true", "github-hosted", false}, {" 1", "true", "github-hosted", false},
		{"1", "false", "github-hosted", false}, {"1", "1", "github-hosted", false},
		{"1", "true", "", false}, {"1", "true", "self-hosted", false}, {"1", "true", "true", false}, {"1", "true", "GitHub-hosted", false},
	} {
		if got := realDesktopWanted(c.asked, c.onGitHub, c.runner); got != c.want {
			t.Errorf("MNET_REAL_DESKTOP=%q GITHUB_ACTIONS=%q RUNNER_ENVIRONMENT=%q: %v, want %v", c.asked, c.onGitHub, c.runner, got, c.want)
		}
	}
	if path, err := exec.LookPath("ffmpeg"); err == nil {
		t.Errorf("a test can run %s without needRealDesktop", path)
	}
}

func TestCaptureOfAnEmptySource(t *testing.T) {
	if c := new(Source).Capture(); c != "" {
		t.Errorf("a Source that was never made captures with %q", c)
	}
	if c := newFixture(t, "windows").src.Capture(); c != captureDDA {
		t.Errorf("before a start the capture is %q, want %q", c, captureDDA)
	}
}

// screenSize is the primary monitor's size where the tests can ask for it.
var screenSize = func() string { return "" }

// TestRealDesktopFFmpeg runs the ffmpeg on PATH on the screen of GitHub's
// disposable runner, through restarts for a bitrate and a keyframe.
// MNET_FFVIDEO_REAL can say the screen's size in pixels, such as 1024x768,
// and on linux, where DISPLAY is captured, it has to.
func TestRealDesktopFFmpeg(t *testing.T) {
	needRealDesktop(t)
	size := os.Getenv("MNET_FFVIDEO_REAL")
	if size == "" {
		size = screenSize()
	}
	var w, h int
	if _, err := fmt.Sscanf(size, "%dx%d", &w, &h); err != nil {
		t.Fatalf("the screen's size is %q: %v", size, err)
	}
	src, err := newSource(Options{Platform: runtime.GOOS, ScreenW: w, ScreenH: h})
	if err != nil {
		t.Fatal(err)
	}
	// MNET_FFVIDEO_CAPTURE names a later capture to start from, such as gdigrab.
	if c := os.Getenv("MNET_FFVIDEO_CAPTURE"); c != "" {
		for src.capture < len(src.captures) && src.captures[src.capture] != c {
			src.capture++
		}
		if src.capture == len(src.captures) {
			t.Fatalf("no capture %q on %s", c, runtime.GOOS)
		}
		src.fellBackAt = time.Now() // as if it had just taken over

	}
	var procs []*proc
	src.spawned = func(p *proc) { procs = append(procs, p) }
	start := time.Now()
	vw, vh, err := src.StartVideo("h264", 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s with %s: %dx%d, first key after %v, %d units queued behind it",
		src.captures[src.capture], src.encoder, vw, vh, time.Since(start), len(src.cur.units))
	watch := func(what string, d time.Duration) {
		var units, keys, bytes int
		firstKey := time.Duration(-1)
		from := time.Now()
		for time.Since(from) < d {
			u, err := src.NextVideo(100 * time.Millisecond)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if len(u.Data) == 0 {
				continue
			}
			units++
			bytes += len(u.Data)
			if u.Key {
				keys++
				if firstKey < 0 {
					firstKey = time.Since(from)
				}
			}
		}
		t.Logf("%s: %d units (%.0f a second), %d keys, the first after %v, %.0f kbit/s",
			what, units, float64(units)/d.Seconds(), keys, firstKey, float64(bytes*8)/d.Seconds()/1000)
		if units == 0 {
			t.Errorf("%s: no video in %v", what, d)
		}
	}
	// restart makes a restart, which starts another ffmpeg at once, and waits
	// until that one's first key has taken over.
	restart := func(what string, ask func()) {
		old, before, from := src.cur, len(procs), time.Now()
		ask()
		if len(procs) != before+1 {
			t.Fatalf("%s: started %d more ffmpegs, want 1", what, len(procs)-before)
		}
		for src.cur == old {
			if time.Since(from) > startWait {
				t.Fatalf("%s: the new ffmpeg has not taken over after %v", what, startWait)
			}
			u, err := src.NextVideo(100 * time.Millisecond)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if src.cur != old && !u.Key {
				t.Fatalf("%s: the new ffmpeg takes over without a key", what)
			}
		}
		t.Logf("%s: a new ffmpeg took over with a key after %v", what, time.Since(from))
	}
	watch("start", 3*time.Second)
	watch("steady at 2 Mbit/s", 5*time.Second)
	restart("bitrate restart", func() { src.SetBitrate(1_000_000) })
	watch("steady at 1 Mbit/s", 5*time.Second)
	restart("key request", func() {
		// With a key every KeyInterval, a request mostly waits for the next
		// one. This is as if none had come for a while.
		src.now = func() time.Time { return time.Now().Add(keyAgain) }
		src.RequestKeyFrame()
	})
	watch("after the key request", 3*time.Second)
	src.StopVideo()
	for _, p := range procs {
		if p.cmd.ProcessState == nil {
			t.Errorf("ffmpeg %d was never waited for", p.cmd.Process.Pid)
		}
	}
}

// ffmpeg before 5.1 has no -fps_mode, only -vsync, which newer ones deprecate:
// the probe finds out which, and captures use what the probe did.
func TestOlderFFmpegGetsVsync(t *testing.T) {
	for _, c := range []struct{ name, unknown, uses, not string }{
		{"4.4", "-fps_mode", "-vsync", "-fps_mode"},
		{"with both", "", "-fps_mode", "-vsync"},
		{"without -vsync", "-vsync", "-fps_mode", "-vsync"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "linux", "UNKNOWN", c.unknown, "FAIL", "h264_nvenc")
			if f.src.encoder != "libx264" {
				t.Errorf("uses %s", f.src.encoder)
			}
			if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
				t.Fatal(err)
			}
			f.unit()
			f.src.StopVideo()
			all := runs(t, f.rec)
			trial, capture := all[len(all)-2].Args, all[len(all)-1].Args
			for _, args := range [][]string{trial, capture} {
				wantPair(t, args, c.uses, "vfr")
				if slices.Contains(args, c.not) {
					t.Errorf("%s in %q", c.not, args)
				}
			}
			// Asked once: not again for the second encoder.
			refused := 0
			for _, r := range all {
				if c.unknown != "" && slices.Contains(r.Args, c.unknown) {
					refused++
				}
			}
			if want := map[bool]int{true: 1}[c.unknown == "-fps_mode"]; refused != want {
				t.Errorf("%d runs with %s, want %d", refused, c.unknown, want)
			}
		})
	}
}

// Another option that ffmpeg does not know fails that encoder's trial, so
// video never starts with it.
func TestUnknownOptionFailsTheProbe(t *testing.T) {
	for _, option := range []string{"-flush_packets", "-force_key_frames"} {
		setFake(t, "UNKNOWN", option)
		if _, err := newSource(Options{FFmpeg: fakeFFmpeg, Platform: "linux", Display: ":0", ScreenW: 1920, ScreenH: 1080}); err == nil || !strings.Contains(err.Error(), "Unrecognized option") {
			t.Errorf("%s: New: %v", option, err)
		}
	}
}

// The context ends whatever a Source does: a probe, a start that waits for
// its first picture, and running video, whose processes StopVideo then finds
// ended.
func TestContextEndsEverything(t *testing.T) {
	t.Run("probe", func(t *testing.T) {
		setFake(t, "TRIAL_MS", "20000")
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(200*time.Millisecond, cancel)
		start := time.Now()
		_, err := NewContext(ctx, Options{FFmpeg: fakeFFmpeg, Platform: "linux", Display: ":0", ScreenW: 1920, ScreenH: 1080})
		if err == nil || time.Since(start) > 3*time.Second {
			t.Errorf("NewContext after %v: %v", time.Since(start), err)
		}
	})
	for _, silent := range []bool{true, false} {
		t.Run(map[bool]string{true: "start", false: "video"}[silent], func(t *testing.T) {
			f := newFixture(t, "linux", "SILENT", map[bool]string{true: "1"}[silent])
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.src.ctx = ctx
			if silent {
				time.AfterFunc(200*time.Millisecond, cancel)
			}
			start := time.Now()
			_, _, err := f.src.StartVideo("h264", 2_000_000)
			if silent {
				if err == nil || time.Since(start) > 3*time.Second {
					t.Errorf("StartVideo after %v: %v", time.Since(start), err)
				}
				f.noProcessLeft()
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			deadline := time.Now().Add(5 * time.Second)
			for err == nil && time.Now().Before(deadline) {
				_, err = f.src.NextVideo(20 * time.Millisecond)
			}
			if err == nil {
				t.Error("video went on")
			}
			f.noProcessLeft()
			if _, _, err := f.src.StartVideo("h264", 2_000_000); err == nil {
				t.Error("video started again")
			}
		})
	}
}

// A session's context ends only its own start. The source goes on: the next
// start works, and video that runs is not that context's any more.
func TestStartVideoContext(t *testing.T) {
	f := newFixture(t, "linux", "SILENT", "1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	if _, _, err := f.src.StartVideoContext(ctx, "h264", 2_000_000); !errors.Is(err, context.Canceled) {
		t.Errorf("StartVideoContext: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the start ended after %v", took)
	}
	f.noProcessLeft()
	f.wantStarted(1)
	if _, _, err := f.src.StartVideoContext(ctx, "h264", 2_000_000); !errors.Is(err, context.Canceled) {
		t.Errorf("with a context that is over: %v", err)
	}
	f.wantStarted(1)

	setFake(t, "SILENT", "")
	next, end := context.WithCancel(t.Context())
	defer end()
	if _, _, err := f.src.StartVideoContext(next, "h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	if u := f.unit(); !u.Key {
		t.Error("no key first")
	}
	end()
	time.Sleep(200 * time.Millisecond)
	for range 3 {
		f.unit()
	}
}

// A viewer who leaves while the first capture is tried again says nothing
// about that capture: the next start tries it again, and as briefly.
func TestStartThatEndsKeepsTheFallback(t *testing.T) {
	f := newFixture(t, "windows", "FAIL", "ddagrab")
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	f.src.StopVideo()
	setFake(t, "FAIL", "", "SILENT", "ddagrab")
	f.clock.Add(fallbackFor)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)
	if _, _, err := f.src.StartVideoContext(ctx, "h264", 2_000_000); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.src.retryWait = 400 * time.Millisecond
	start := time.Now()
	if _, _, err := f.src.StartVideo("h264", 2_000_000); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the capture that took over was reached after %v", took)
	}
	var tried []string
	for _, p := range f.started() {
		tried = append(tried, p.capture)
	}
	if want := []string{"ddagrab", "gdigrab", "ddagrab", "ddagrab", "gdigrab"}; !slices.Equal(tried, want) {
		t.Errorf("tried %q, want %q", tried, want)
	}
}

// A launcher's child that holds the output open must not hold up a stop: the
// start hears of the Source's context itself, also one with
// a context of its own.
func TestContextEndsAStartBehindALauncher(t *testing.T) {
	f := newFixture(t, "linux", "SILENT", "1", "SHIM", "1")
	t.Cleanup(func() {
		for _, r := range runs(t, f.rec) { // the child writes nothing, so it would not end by itself
			if !processGone(r.Pid) {
				if p, err := os.FindProcess(r.Pid); err == nil {
					_ = p.Kill()
				}
			}
		}
	})
	before := len(runs(t, f.rec))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.src.ctx = ctx
	result := make(chan error, 1)
	go func() {
		_, _, err := f.src.StartVideoContext(t.Context(), "h264", 2_000_000)
		result <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); len(runs(t, f.rec)) < before+2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the launcher did not start its child")
		}
	}
	cancel()
	start := time.Now()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the start failed with %v", err)
		}
		if took := time.Since(start); took > waitDelay+time.Second {
			t.Errorf("the start ended %v after its context", took)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the start did not end")
	}
	f.noProcessLeft()
}

// Sessions that share a screen at the same time each run their own ffmpeg
// from one probe.
func TestForScreenSharesTheProbe(t *testing.T) {
	f := newFixture(t, "linux", "UNKNOWN", "-fps_mode", "FAIL", "h264_nvenc")
	probes := len(runs(t, f.rec))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	other, err := f.src.ForScreen(ctx, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	other.spawned = f.src.spawned
	if w, h, err := f.src.StartVideo("h264", 2_000_000); err != nil || w != 1920 || h != 1080 {
		t.Fatal(w, h, err)
	}
	f.unit()
	if w, h, err := other.StartVideo("h264", 2_000_000); err != nil || w != 1920 || h != 1080 {
		t.Fatal(w, h, err)
	}
	f.unit() // the first goes on
	other.StopVideo()
	f.unit()
	all := runs(t, f.rec)
	if len(all) != probes+2 {
		t.Fatalf("%d runs after a probe of %d and two starts", len(all), probes)
	}
	last := all[len(all)-1].Args
	wantPair(t, last, "-video_size", "3840x2160")
	wantPair(t, last, "-vsync", "vfr")
	wantPair(t, last, "-c:v", "libx264")
	wantPair(t, last, "-i", ":9")
	for _, s := range [][2]int{{1, 1080}, {maxScreen + 1, 1080}} {
		if _, err := f.src.ForScreen(context.Background(), s[0], s[1]); err == nil {
			t.Errorf("a Source for %v", s)
		}
	}
	// Its context is its own; the probe's ends it as well.
	cancel()
	if _, _, err := other.StartVideo("h264", 2_000_000); !errors.Is(err, context.Canceled) {
		t.Errorf("a start after its context: %v", err)
	}
	f.unit()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	f.src.ctx = ctx
	third, err := f.src.ForScreen(context.Background(), 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-third.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("a Source outlives the context of its probe")
	}
}
