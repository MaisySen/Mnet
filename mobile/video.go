package mobile

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"fintex.au/mnet/internal/session"
)

// App unit kinds, the first byte of what HostCallbacks.NextVideo returns.
const (
	appUnitVideo = 1 // H.264 access unit, Annex-B
	appUnitStill = 2 // a JPEG for the viewer to hold until the next keyframe
)

// appUnitKey is bit 0 of the flags byte: decoding can start at this unit.
const appUnitKey = 1

// parseAppUnit decodes the app's [kind][flags][data...] unit. A nil or empty
// slice means nothing was ready, which is not an error.
func parseAppUnit(b []byte) (session.VideoUnit, error) {
	if len(b) == 0 {
		return session.VideoUnit{}, nil
	}
	if len(b) < 3 {
		return session.VideoUnit{}, errors.New("mobile: video unit too short")
	}
	data := b[2:]
	switch b[0] {
	case appUnitVideo:
		return session.VideoUnit{Data: data, Key: b[1]&appUnitKey != 0}, nil
	case appUnitStill:
		return session.VideoUnit{Still: data}, nil
	}
	return session.VideoUnit{}, errors.New("mobile: unknown video unit kind")
}

// isDeltaAppUnit reports a video unit that is not a keyframe.
func isDeltaAppUnit(b []byte) bool {
	return len(b) >= 2 && b[0] == appUnitVideo && b[1]&appUnitKey == 0
}

func isKeyAppUnit(b []byte) bool {
	return len(b) >= 2 && b[0] == appUnitVideo && b[1]&appUnitKey != 0
}

// isStillAppUnit reports a still JPEG.
func isStillAppUnit(b []byte) bool {
	return len(b) >= 3 && b[0] == appUnitStill
}

var _ session.VideoSource = (*appCapturer)(nil)

// Same limits as the engine's screen dimension policy (image_limits.go),
// which does not export its check.
const (
	maxVideoDimension = 8192
	maxVideoPixels    = 16 * 1024 * 1024
)

func parseVideoSize(s string) (int, int, error) {
	bad := errors.New("mobile: video size must be WxH")
	ws, hs, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, bad
	}
	num := func(t string) (int, bool) {
		if t == "" || len(t) > 5 {
			return 0, false
		}
		for _, c := range t {
			if c < '0' || c > '9' {
				return 0, false
			}
		}
		n, err := strconv.Atoi(t)
		return n, err == nil
	}
	w, ok1 := num(ws)
	h, ok2 := num(hs)
	if !ok1 || !ok2 || w <= 0 || h <= 0 || w > maxVideoDimension || h > maxVideoDimension || w > maxVideoPixels/h {
		return 0, 0, bad
	}
	return w, h, nil
}

// StartVideo, NextVideo, SetBitrate, RequestKeyFrame and StopVideo make the
// app's encoder a session.VideoSource. An encoder the app started at a size
// that cannot be used is released at once: the engine calls nothing else of
// a start that failed.
func (a *appCapturer) StartVideo(codec string, bitrate int) (int, int, error) {
	size := a.cb.StartVideo(codec, bitrate)
	w, h, err := parseVideoSize(size)
	if err != nil && size != "" {
		a.cb.StopVideo()
	}
	return w, h, err
}

func (a *appCapturer) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	ms := int(wait.Milliseconds())
	if ms < 1 {
		ms = 1
	}
	return parseAppUnit(a.cb.NextVideo(ms))
}

func (a *appCapturer) SetBitrate(bitrate int) { a.cb.SetVideoBitrate(bitrate) }
func (a *appCapturer) RequestKeyFrame()       { a.cb.RequestKeyFrame() }
func (a *appCapturer) StopVideo()             { a.cb.StopVideo() }

// viewerCodecs turns the app's comma-separated list into hello codec names.
func viewerCodecs(list string) []string {
	var out []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			out = append(out, c)
		}
	}
	return out
}
