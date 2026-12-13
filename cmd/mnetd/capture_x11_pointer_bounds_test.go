//go:build linux

package main

import (
	"io"
	"os"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// A viewer chooses the coordinates it sends. The headless injector multiplied
// them by the frame scale and truncated the product to the 16 bits X carries,
// so a point far outside the frame wrapped onto an unrelated place on the
// screen. A press outside the frame is refused; a move or release is held at
// the frame edge so a held button is never left down.
func TestX11PointerTargetStaysInsideFrame(t *testing.T) {
	for _, c := range []struct {
		name              string
		action            string
		x, y, w, h, scale int
		wantX, wantY      int16
		refused           bool
	}{
		{"inside", "click", 10, 20, 1280, 800, 1, 10, 20, false},
		{"inside scaled", "down", 100, 50, 1024, 540, 4, 400, 200, false},
		{"last pixel", "click", 1279, 799, 1280, 800, 1, 1279, 799, false},
		{"move past right edge", "move", 1280, 10, 1280, 800, 1, 1279, 10, false},
		{"move wraps today", "move", 65536 + 400, 300, 1280, 800, 1, 1279, 300, false},
		{"move negative", "move", -5, -7, 1280, 800, 1, 0, 0, false},
		{"release outside", "up", 1 << 40, -1 << 40, 1024, 540, 4, 4092, 0, false},
		{"click wraps today", "click", 65536 + 400, 300, 1280, 800, 1, 0, 0, true},
		{"down scaled wraps today", "down", 16384 + 100, 50, 1024, 540, 4, 0, 0, true},
		{"click negative", "click", -1, 5, 1280, 800, 1, 0, 0, true},
		{"click below", "click", 5, 800, 1280, 800, 1, 0, 0, true},
		{"screen wider than X can address", "move", 9999, 0, 10000, 100, 4, 32764, 0, false},
	} {
		x, y, err := x11PointerTarget(session.InputEvent{Kind: "pointer", Action: c.action, X: c.x, Y: c.y}, c.w, c.h, c.scale)
		if c.refused {
			if err == nil {
				t.Errorf("%s: (%d,%d) accepted as (%d,%d)", c.name, c.x, c.y, x, y)
			}
			continue
		}
		if err != nil || x != c.wantX || y != c.wantY {
			t.Errorf("%s: (%d,%d) on a %dx%d frame at 1/%d became (%d,%d) %v, want (%d,%d)", c.name, c.x, c.y, c.w, c.h, c.scale, x, y, err, c.wantX, c.wantY)
		}
	}
}

// The same rule through the production injector on a real X server.
func TestX11HeadlessPointerOutsideFrameDoesNotWrap(t *testing.T) {
	if os.Getenv("MNET_X11_CLEANUP_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	observer, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	screen := xproto.Setup(observer).DefaultScreen(observer)
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	defer inject.(io.Closer).Close()
	host := inject.(*x11Host)
	frameW, frameH := host.Geometry()
	scale := host.scale
	pointer := func() (int, int, uint16) {
		state, err := xproto.QueryPointer(observer, screen.Root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return int(state.RootX), int(state.RootY), state.Mask
	}
	settles := func(wantX, wantY int) bool {
		deadline := time.Now().Add(2 * time.Second)
		for {
			if x, y, _ := pointer(); x == wantX && y == wantY {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "move", X: 7, Y: 11}); err != nil || !settles(7*scale, 11*scale) {
		t.Fatal("baseline move failed", err)
	}
	// 65536/scale frame pixels further right is the same 16-bit value.
	wrapped := 65536/scale + 40
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: wrapped, Y: 30}); err == nil {
		t.Error("a click outside the frame was accepted")
	}
	time.Sleep(100 * time.Millisecond)
	if x, y, mask := pointer(); x != 7*scale || y != 11*scale || mask&xproto.ButtonMask1 != 0 {
		t.Fatalf("a click at frame (%d,30) moved the pointer to (%d,%d) mask %#x", wrapped, x, y, mask)
	}
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "move", X: wrapped, Y: 30}); err != nil {
		t.Fatal(err)
	}
	if !settles((frameW-1)*scale, 30*scale) {
		x, y, _ := pointer()
		t.Fatalf("a move to frame (%d,30) put the pointer at (%d,%d), want the right edge (%d,%d)", wrapped, x, y, (frameW-1)*scale, 30*scale)
	}
	// A release outside the frame still releases.
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 20, Y: 20}); err != nil {
		t.Fatal(err)
	}
	if _, _, mask := pointer(); mask&xproto.ButtonMask1 == 0 {
		t.Fatal("pointer-down was not observed")
	}
	if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "up", Button: "left", X: wrapped, Y: frameH + 500}); err != nil {
		t.Fatal(err)
	}
	if _, _, mask := pointer(); mask&xproto.ButtonMask1 != 0 {
		t.Fatal("a release outside the frame left the button held")
	}
}
