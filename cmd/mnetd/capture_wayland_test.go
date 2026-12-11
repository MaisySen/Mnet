//go:build linux

package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWaylandTools puts stand-ins for the Wayland backend's external tools
// first and alone on PATH. grim prints a PNG of the given size (omitted when
// the width is zero, as on a compositor without wlr-screencopy) and ydotool
// appends its arguments to a log. Nothing here needs or touches a Wayland
// session; it tests what the backend asks its tools to do.
type fakeWaylandTools struct {
	t   *testing.T
	dir string
}

func newFakeWaylandTools(t *testing.T, width, height int) *fakeWaylandTools {
	t.Helper()
	f := &fakeWaylandTools{t: t, dir: t.TempDir()}
	if width > 0 {
		var shot bytes.Buffer
		if err := png.Encode(&shot, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.dir, "screen.png"), shot.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		f.tool("grim", "exec /bin/cat "+filepath.Join(f.dir, "screen.png"))
	}
	f.tool("ydotool", `echo "$*" >> `+filepath.Join(f.dir, "ydotool.log"))
	t.Setenv("PATH", f.dir)
	return f
}

func (f *fakeWaylandTools) tool(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		f.t.Fatal(err)
	}
}

// commands returns the ydotool invocations so far, one per line, and forgets
// them.
func (f *fakeWaylandTools) commands() []string {
	f.t.Helper()
	path := filepath.Join(f.dir, "ydotool.log")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// The geometry a capturer reports opens the screen stream and bounds pointer
// input, so it must be the size of the frames it sends. The grim capturer
// reported the desktop size while sending frames capped to 1280 on the long
// edge.
func TestWaylandCapturerGeometryMatchesItsFrames(t *testing.T) {
	// Thin strips: only the long edge decides the cap.
	for _, desktop := range [][2]int{{1280, 16}, {2560, 16}, {2561, 17}, {16, 1920}} {
		newFakeWaylandTools(t, desktop[0], desktop[1])
		capturer, err := newWaylandCapturer()
		if err != nil {
			t.Fatal(err)
		}
		frame, _, err := capturer.Capture()
		if err != nil {
			t.Fatal(err)
		}
		sent, err := jpeg.DecodeConfig(bytes.NewReader(frame))
		if err != nil {
			t.Fatal(err)
		}
		if w, h := capturer.Geometry(); w != sent.Width || h != sent.Height {
			t.Fatalf("%dx%d desktop: geometry %dx%d but frames are %dx%d", desktop[0], desktop[1], w, h, sent.Width, sent.Height)
		}
	}
}
