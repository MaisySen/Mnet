//go:build linux

package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/session"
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

// A viewer's press and release each ran a whole ydotool click, so a drag was
// two clicks with a move between them and nothing could be held. ydotool's
// click argument carries the button in its low bits, 0x40 for down and 0x80
// for up; 0xC0, the only value sent, is both.
func TestWaylandInjectorPressAndReleaseAreNotClicks(t *testing.T) {
	tools := newFakeWaylandTools(t, 1280, 16)
	inject := newWaylandInjector()
	for _, step := range []struct {
		action, button, want string
	}{
		{"down", "left", "click 0x40"},
		{"up", "left", "click 0x80"},
		{"click", "left", "click 0xC0"},
		{"down", "right", "click 0x41"},
		{"up", "right", "click 0x81"},
		{"click", "right", "click 0xC1"},
		{"down", "middle", "click 0x42"},
		{"up", "middle", "click 0x82"},
	} {
		if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: step.action, Button: step.button, X: 30, Y: 4}); err != nil {
			t.Fatal(err)
		}
		want := []string{"mousemove --absolute -x 30 -y 4", step.want}
		if got := tools.commands(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s %s ran %q, want %q", step.button, step.action, got, want)
		}
	}
}

// Ending a session must not leave the host's pointer button held by a
// viewer's unfinished press. Close releases exactly the buttons this injector
// still holds and refuses input afterwards.
func TestWaylandInjectorCloseReleasesHeldButtons(t *testing.T) {
	tools := newFakeWaylandTools(t, 1280, 16)
	inject := newWaylandInjector()
	for _, event := range []session.InputEvent{
		{Kind: "pointer", Action: "down", Button: "left", X: 1, Y: 1},
		{Kind: "pointer", Action: "down", Button: "right", X: 1, Y: 1},
		{Kind: "pointer", Action: "up", Button: "left", X: 1, Y: 1},
	} {
		if err := inject.Inject(event); err != nil {
			t.Fatal(err)
		}
	}
	tools.commands()
	closer, ok := inject.(io.Closer)
	if !ok {
		t.Fatal("Wayland injector cannot be closed, so a held button outlives the session")
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := tools.commands(), []string{"click 0x81"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Close ran %q, want %q", got, want)
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 1, Y: 1}); err == nil {
		t.Fatal("closed injector accepted a press")
	}
	if got := tools.commands(); got != nil {
		t.Fatalf("closed injector still ran %q", got)
	}
}
