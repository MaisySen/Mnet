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

// The headless host advertises and sends downscaled frames once the long edge
// passes 1280 pixels. Viewer pointer coordinates are in that frame space, so the
// production injector constructor must map them back to the real screen.
func TestX11HeadlessInjectorMapsDownscaledFrameCoordinates(t *testing.T) {
	if os.Getenv("MNET_X11_CLEANUP_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	observer, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	screen := xproto.Setup(observer).DefaultScreen(observer)
	scale := capScale(int(screen.WidthInPixels), int(screen.HeightInPixels))
	if scale < 2 {
		t.Skip("requires a disposable display whose long edge exceeds 1280 pixels")
	}
	capture, err := newX11Capturer()
	if err != nil {
		t.Fatal(err)
	}
	defer capture.(io.Closer).Close()
	inject, err := newInjector()
	if err != nil {
		t.Fatal(err)
	}
	defer inject.(io.Closer).Close()
	frameW, frameH := capture.Geometry()
	if frameW != int(screen.WidthInPixels)/scale || frameH != int(screen.HeightInPixels)/scale {
		t.Fatal("unexpected advertised frame geometry", frameW, frameH)
	}
	// Xvfb parks the pointer at the screen centre, so never use the frame centre.
	for _, point := range [][2]int{{7, 11}, {frameW - 1, frameH - 1}, {frameW / 3, frameH / 4}} {
		if err := inject.Inject(session.InputEvent{Kind: "pointer", Action: "move", X: point[0], Y: point[1]}); err != nil {
			t.Fatal(err)
		}
		// A bare move is flushed asynchronously by the injector's connection.
		deadline := time.Now().Add(2 * time.Second)
		for {
			state, err := xproto.QueryPointer(observer, screen.Root).Reply()
			if err != nil {
				t.Fatal(err)
			}
			if int(state.RootX) == point[0]*scale && int(state.RootY) == point[1]*scale {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("frame point %v on a 1/%d frame moved the pointer to (%d,%d), want (%d,%d)", point, scale, state.RootX, state.RootY, point[0]*scale, point[1]*scale)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}
