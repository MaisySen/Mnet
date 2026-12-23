// Package ffvideo encodes a computer's screen as H.264 for a session host. A
// Source is a session.VideoSource backed by an ffmpeg program found on the
// computer: ffmpeg captures the screen itself and writes Annex-B H.264 to its
// standard output, which the h264 package cuts into pictures.
//
// ffmpeg is not bundled. Without it, or without an H.264 encoder it can open,
// NewContext or StartVideo fails and the host sends pictures instead.
package ffvideo

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// FrameRate is the most pictures a second ffmpeg captures.
	FrameRate = 60
	// KeyInterval is how often the encoder makes a keyframe by itself.
	KeyInterval = 2 * time.Second
	// MaxLongSide is the longest the video's long side may be: a larger
	// screen is scaled down, keeping its shape.
	MaxLongSide = 1920

	// maxScreen is the largest screen side accepted.
	maxScreen = 16384
)

// The option that has ffmpeg hand pictures on as they are captured, with the
// value vfr: ffmpeg 5.1 added -fps_mode and deprecated -vsync, the only one
// before it.
const (
	rateFPSMode = "-fps_mode"
	rateVsync   = "-vsync"
)

// The captures ffmpeg can use.
const (
	captureDDA = "ddagrab" // Windows Desktop Duplication
	captureGDI = "gdigrab" // Windows GDI
	captureX11 = "x11grab" // X11
)

// encoderOrder is the order in which a platform tries the H.264 encoders:
// hardware first, libx264 last.
func encoderOrder(platform string) []string {
	switch platform {
	case "windows":
		return []string{"h264_nvenc", "h264_qsv", "h264_amf", "h264_mf", "libx264"}
	case "linux":
		return []string{"h264_nvenc", "libx264"}
	}
	return nil
}

// captureOrder is the order in which a platform tries its captures.
func captureOrder(platform string) []string {
	switch platform {
	case "windows":
		return []string{captureDDA, captureGDI}
	case "linux":
		return []string{captureX11}
	}
	return nil
}

// lowLatency holds each encoder's options for low latency, beyond the ones
// every encoder gets (no B-frames, a keyframe every KeyInterval), and makes
// the keyframes a capture forces IDR pictures, where decoding can start.
// h264_mf has no such option; its forced keyframes are IDR. -hw_encoding
// keeps h264_mf to the hardware: without it a computer with no GPU encoder
// would get Microsoft's software encoder ahead of libx264.
var lowLatency = map[string][]string{
	"libx264":    {"-preset", "ultrafast", "-tune", "zerolatency", "-forced-idr", "1"},
	"h264_nvenc": {"-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-delay", "0", "-rc", "cbr", "-forced-idr", "1"},
	"h264_qsv":   {"-preset", "veryfast", "-async_depth", "1", "-forced_idr", "1"},
	"h264_amf":   {"-usage", "ultralowlatency", "-quality", "speed", "-rc", "cbr", "-forced_idr", "1"},
	"h264_mf":    {"-scenario", "display_remoting", "-rate_control", "cbr", "-hw_encoding", "1"},
}

// forceKeys makes a keyframe once KeyInterval of capture time has passed
// since the last one forced, for the captures that run slower than
// FrameRate when the screen is large (gdigrab, x11grab), where -g alone
// would space keyframes further apart. It is measured from the last forced
// keyframe rather than as a count, so that a jump in the timestamps (the
// capture waits while a slow encoder opens) forces one keyframe, not one on
// every picture until the count catches up.
var forceKeys = fmt.Sprintf("expr:if(isnan(prev_forced_t),gte(t,%[1]d),gte(t-prev_forced_t,%[1]d))", int(KeyInterval/time.Second))

// pixelFormat is the 4:2:0 format an encoder is given. Captures are BGRA, and
// left to choose, libx264 would encode it as 4:4:4, which phones and browsers
// do not decode.
func pixelFormat(encoder string) string {
	if encoder == "libx264" {
		return "yuv420p"
	}
	return "nv12"
}

// VideoSize is the size of the video for a screen of w by h pixels: the long
// side at most MaxLongSide, the shape kept, and both sides even. It is 0, 0
// for a screen smaller than 2 by 2.
func VideoSize(w, h int) (int, int) {
	if w < 2 || h < 2 {
		return 0, 0
	}
	if long := max(w, h); long > MaxLongSide {
		w = int(int64(w) * MaxLongSide / int64(long))
		h = int(int64(h) * MaxLongSide / int64(long))
	}
	return max(w&^1, 2), max(h&^1, 2)
}

// Args returns the arguments that make ffmpeg capture a screen of w by h
// pixels and write it to its standard output as Annex-B H.264, made by
// encoder at bitrate bits a second. platform is windows or linux, for the
// platform's first capture, or the name of a capture: ddagrab, gdigrab or
// x11grab. display is the X display x11grab captures and is not used
// otherwise. The video's size is VideoSize(w, h). Args returns nil for a
// capture or encoder it does not know, a bad size or bitrate, or x11grab
// without a display. The arguments are for ffmpeg 5.1 and newer; a Source
// finds out whether its ffmpeg needs the older ones.
func Args(platform, encoder string, w, h, bitrate int, display string) []string {
	capture := platform
	if c := captureOrder(platform); len(c) > 0 {
		capture = c[0]
	}
	return captureArgs(capture, encoder, w, h, bitrate, display, rateFPSMode)
}

// captureArgs is Args for a named capture, with rateOption one of rateFPSMode
// and rateVsync.
func captureArgs(capture, encoder string, w, h, bitrate int, display, rateOption string) []string {
	if w < 2 || h < 2 || w > maxScreen || h > maxScreen {
		return nil
	}
	out := outputArgs(encoder, bitrate, rateOption)
	if out == nil {
		return nil
	}
	vw, vh := VideoSize(w, h)
	// Every capture is scaled to exactly the size StartVideo reports, which
	// the host maps the viewer's pointer with.
	scale := fmt.Sprintf("scale=%d:%d:flags=bilinear,format=%s", vw, vh, pixelFormat(encoder))
	fps := strconv.Itoa(FrameRate)
	screen := fmt.Sprintf("%dx%d", w, h)
	args := commonArgs()
	switch capture {
	case captureDDA:
		// The first output of the first adapter. ddagrab makes GPU frames:
		// they are downloaded and scaled in software for every encoder, the
		// one path that all of them accept. ddagrab repeats the last picture
		// to keep FrameRate itself, so -g keeps keyframes KeyInterval apart.
		args = append(args, "-filter_complex",
			fmt.Sprintf("ddagrab=output_idx=0:framerate=%d,hwdownload,format=bgra,%s", FrameRate, scale))
	case captureGDI:
		// "desktop" alone is every monitor together: the primary one starts
		// at 0, 0 and is the screen's size.
		args = append(args, "-f", "gdigrab", "-framerate", fps,
			"-offset_x", "0", "-offset_y", "0", "-video_size", screen,
			"-i", "desktop", "-vf", scale, "-force_key_frames", forceKeys)
	case captureX11:
		if display == "" {
			return nil
		}
		args = append(args, "-f", "x11grab", "-framerate", fps, "-video_size", screen,
			"-i", display, "-vf", scale, "-force_key_frames", forceKeys)
	default:
		return nil
	}
	return append(args, out...)
}

// outputArgs is everything after the pictures: how they are handed on, the
// encoder, and raw H.264 on the standard output.
func outputArgs(encoder string, bitrate int, rateOption string) []string {
	enc := encodeArgs(encoder, bitrate)
	if enc == nil {
		return nil
	}
	// Pictures go to the encoder as they are captured. At a constant rate,
	// the raw H.264 output's default, ffmpeg would fill the time the encoder
	// takes to open with copies of the first picture, a burst of several
	// times the bitrate at every start.
	args := append([]string{rateOption, "vfr"}, enc...)
	// Each packet is written out at once rather than held in the muxer.
	return append(args, "-flush_packets", "1", "-f", "h264", "-")
}

// trialArgs returns the arguments of a short encode of black pictures at the
// video's size for a screen of w by h. It shows whether the encoder opens:
// ffmpeg lists the encoders it was built with, also those the computer has no
// hardware for. Everything after the pictures is what a capture uses, so that
// an option this ffmpeg does not know shows here and not in a session.
func trialArgs(encoder string, w, h, bitrate int, rateOption string) []string {
	out := outputArgs(encoder, bitrate, rateOption)
	vw, vh := VideoSize(w, h)
	if out == nil || vw == 0 {
		return nil
	}
	args := commonArgs()
	args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("color=c=black:s=%dx%d:r=%d", vw, vh, FrameRate),
		"-vf", "format="+pixelFormat(encoder), "-frames:v", "3", "-force_key_frames", forceKeys)
	return append(args, out...)
}

// commonArgs keeps ffmpeg quiet but for errors, and away from the console's
// input.
func commonArgs() []string {
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-nostats"}
}

// encodeArgs is the encoder and its rate: no B-frames, a keyframe every
// KeyInterval, and a buffer of half a second, so that a keyframe is never
// much larger than half a second's worth of video.
func encodeArgs(encoder string, bitrate int) []string {
	ll, ok := lowLatency[encoder]
	if !ok || bitrate <= 0 {
		return nil
	}
	rate := strconv.Itoa(bitrate)
	args := append([]string{"-c:v", encoder}, ll...)
	return append(args,
		"-g", strconv.Itoa(FrameRate*int(KeyInterval/time.Second)), "-bf", "0",
		"-b:v", rate, "-maxrate", rate, "-bufsize", strconv.Itoa(max(bitrate/2, 1)))
}

// parseEncoders reads the names of the video encoders in the output of
// ffmpeg -encoders: lines of six flag characters, the first V, then the name.
func parseEncoders(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) != 6 || f[0][0] != 'V' || f[1] == "=" {
			continue
		}
		names = append(names, f[1])
	}
	return names
}

// usableOrder is the platform's encoder order, keeping the ones listed.
func usableOrder(platform string, listed []string) []string {
	have := make(map[string]bool, len(listed))
	for _, n := range listed {
		have[n] = true
	}
	var out []string
	for _, e := range encoderOrder(platform) {
		if have[e] {
			out = append(out, e)
		}
	}
	return out
}
