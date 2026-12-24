// Command fakeffmpeg stands in for ffmpeg in the ffvideo tests. The tests
// build it with go build. It lists encoders for -encoders, succeeds at once
// for a trial encode of made-up pictures, and writes a canned Annex-B stream
// for a capture: an SPS, a PPS and an IDR picture, then P pictures at a
// steady pace. Each slice carries "pid=<process id> n=<picture number>", so a
// test can tell which run made a unit.
//
// Environment:
//
//	FAKEFFMPEG_RECORD      a file to which each run appends {"pid":..,"args":[..]}
//	FAKEFFMPEG_ENCODERS    the encoders -encoders lists, comma-separated (unset: a stock Windows build's)
//	FAKEFFMPEG_FAIL        comma-separated words: a run with an argument equal to one, or starting
//	                       with one and "=", fails at once; "all" fails every run but -encoders
//	FAKEFFMPEG_UNKNOWN     comma-separated options this ffmpeg does not have: a run with one
//	                       fails at once, as ffmpeg does before it opens anything
//	FAKEFFMPEG_FPS         pictures a second (default 60)
//	FAKEFFMPEG_GOP         a keyframe every so many pictures (default 0: the first only)
//	FAKEFFMPEG_EXIT_AFTER  a capture fails after this many pictures (default 0: never)
//	FAKEFFMPEG_DELAY_MS    how long a capture waits before its first picture
//	FAKEFFMPEG_SILENT      words as for FAIL, or 1: a capture they match writes nothing
//	FAKEFFMPEG_SHIM        when set, a capture runs itself again as a child that inherits
//	                       its output and does the capture, as a launcher in front of ffmpeg does
//	FAKEFFMPEG_SESSION     a loopback address a capture listens on while it runs, failing when
//	                       it is taken: an encoder that allows one session at a time
//	FAKEFFMPEG_TRIAL_MS    how long a trial encode takes...
//	FAKEFFMPEG_TRIAL_SLOW  ...when it matches these words as for FAIL (unset: every trial)
//	FAKEFFMPEG_PAUSE_AFTER a capture pauses after this many pictures (default 0: never)...
//	FAKEFFMPEG_PAUSE_MS    ...for this long, once
//
// Every run ends after a minute at the most, and when its output is closed.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const lifetime = time.Minute

// heldSession is FAKEFFMPEG_SESSION's listener.
var heldSession net.Listener

const encoderLegend = `Encoders:
 V..... = Video
 A..... = Audio
 S..... = Subtitle
 .F.... = Frame-level multithreading
 ..S... = Slice-level multithreading
 ...X.. = Codec is experimental
 ....B. = Supports draw_horiz_band
 .....D = Supports direct rendering method 1
 ------
`

// stockEncoders is what a stock Windows build lists, hardware or not.
var stockEncoders = []string{"libx264", "libx264rgb", "h264_amf", "h264_d3d12va", "h264_mf", "h264_nvenc", "h264_qsv", "mjpeg"}

func main() {
	args := os.Args[1:]
	record(args)
	go func() {
		time.Sleep(lifetime)
		os.Exit(3)
	}()
	if has(args, "-encoders") {
		listEncoders()
		return
	}
	for _, o := range strings.Split(os.Getenv("FAKEFFMPEG_UNKNOWN"), ",") {
		if o != "" && has(args, o) {
			fmt.Fprintf(os.Stderr, "Unrecognized option '%s'.\nError splitting the argument list: Option not found\n", strings.TrimPrefix(o, "-"))
			os.Exit(1)
		}
	}
	if matches(args, os.Getenv("FAKEFFMPEG_FAIL")) {
		fmt.Fprintln(os.Stderr, "fake: Error while opening encoder")
		os.Exit(1)
	}
	if has(args, "lavfi") {
		if slow, ok := os.LookupEnv("FAKEFFMPEG_TRIAL_SLOW"); !ok || matches(args, slow) {
			time.Sleep(time.Duration(envInt("FAKEFFMPEG_TRIAL_MS", 0)) * time.Millisecond)
		}
		return // a trial encode that worked
	}
	capture()
}

func record(args []string) {
	path := os.Getenv("FAKEFFMPEG_RECORD")
	if path == "" {
		return
	}
	line, _ := json.Marshal(struct {
		Pid  int      `json:"pid"`
		Args []string `json:"args"`
	}{os.Getpid(), args})
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(line, '\n'))
	f.Close()
}

func listEncoders() {
	names := stockEncoders
	if v, ok := os.LookupEnv("FAKEFFMPEG_ENCODERS"); ok {
		names = nil
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
	}
	var b strings.Builder
	b.WriteString(encoderLegend)
	for _, n := range names {
		fmt.Fprintf(&b, " V....D %-20s %s (codec h264)\n", n, n)
	}
	b.WriteString(" A....D aac                  AAC (Advanced Audio Coding)\n")
	os.Stdout.WriteString(b.String())
}

// matches reports whether one of the comma-separated words is an argument,
// or starts one followed by "="; "all" and "1" match every run.
func matches(args []string, words string) bool {
	for _, w := range strings.Split(words, ",") {
		if w = strings.TrimSpace(w); w == "" {
			continue
		}
		if w == "all" || w == "1" {
			return true
		}
		for _, a := range args {
			if a == w || strings.HasPrefix(a, w+"=") {
				return true
			}
		}
	}
	return false
}

func capture() {
	if os.Getenv("FAKEFFMPEG_SHIM") != "" {
		child := exec.Command(os.Args[0], os.Args[1:]...)
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		child.Env = append(os.Environ(), "FAKEFFMPEG_SHIM=")
		if err := child.Run(); err != nil {
			os.Exit(1)
		}
		return
	}
	if matches(os.Args[1:], os.Getenv("FAKEFFMPEG_SILENT")) {
		select {}
	}
	if addr := os.Getenv("FAKEFFMPEG_SESSION"); addr != "" {
		// Held until the process ends (kept referenced, or a collection would
		// close it); the system frees it however the process ends.
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "fake: no encoder session free")
			os.Exit(1)
		}
		heldSession = ln
	}
	fps := envInt("FAKEFFMPEG_FPS", 60)
	gop := envInt("FAKEFFMPEG_GOP", 0)
	exitAfter := envInt("FAKEFFMPEG_EXIT_AFTER", 0)
	pauseAfter := envInt("FAKEFFMPEG_PAUSE_AFTER", 0)
	time.Sleep(time.Duration(envInt("FAKEFFMPEG_DELAY_MS", 0)) * time.Millisecond)
	sps := []byte{0x67, 0x42, 0xc0, 0x1f, 0xda, 0x01, 0x40, 0x16, 0xe8}
	pps := []byte{0x68, 0xce, 0x3c, 0x80}
	pid := os.Getpid()
	tick := time.Second / time.Duration(max(fps, 1))
	for n := 0; ; n++ {
		if exitAfter > 0 && n == exitAfter {
			fmt.Fprintln(os.Stderr, "fake: capture lost")
			os.Exit(1)
		}
		marker := []byte(fmt.Sprintf("pid=%d n=%d", pid, n))
		var frame []byte
		if n == 0 || (gop > 0 && n%gop == 0) {
			frame = appendNAL(frame, sps)
			frame = appendNAL(frame, pps)
			// first_mb_in_slice 0: the high bit of the first byte after the header.
			frame = appendNAL(frame, append([]byte{0x65, 0x88}, marker...))
		} else {
			frame = appendNAL(frame, append([]byte{0x41, 0x9a}, marker...))
		}
		if _, err := os.Stdout.Write(frame); err != nil {
			os.Exit(0) // the reader is gone
		}
		if pauseAfter > 0 && n+1 == pauseAfter {
			time.Sleep(time.Duration(envInt("FAKEFFMPEG_PAUSE_MS", 0)) * time.Millisecond)
		}
		time.Sleep(tick)
	}
}

func appendNAL(b, nal []byte) []byte {
	return append(append(b, 0, 0, 0, 1), nal...)
}

func has(args []string, a string) bool {
	for _, x := range args {
		if x == a {
			return true
		}
	}
	return false
}

func envInt(name string, def int) int {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil {
		return def
	}
	return n
}
