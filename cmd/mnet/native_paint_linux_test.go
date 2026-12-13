//go:build linux

package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// paintWatcher looks at a native control window the way a person, a
// screenshot or an assistive tool does: from another X connection, at moments
// the window does not choose.
type paintWatcher struct {
	t    *testing.T
	conn *xgb.Conn
	root xproto.Window
}

func startPaintWatcher(t *testing.T) *paintWatcher {
	t.Helper()
	if os.Getenv("MNET_NATIVE_PAINT_X11_TEST") != "1" {
		t.Skip("requires explicitly disposable X display")
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	return &paintWatcher{t: t, conn: conn, root: xproto.Setup(conn).DefaultScreen(conn).Root}
}

// find returns the first viewable top-level window whose name starts with
// prefix, as soon as there is one. The name is how every fixture and any
// window list learns that a native control exists and what state it claims.
func (w *paintWatcher) find(prefix string) xproto.Window {
	w.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		tree, err := xproto.QueryTree(w.conn, w.root).Reply()
		if err != nil {
			w.t.Fatal(err)
		}
		for _, child := range tree.Children {
			name, err := xproto.GetProperty(w.conn, false, child, xproto.AtomWmName, xproto.AtomString, 0, 256).Reply()
			if err != nil || !strings.HasPrefix(string(name.Value), prefix) {
				continue
			}
			if attributes, err := xproto.GetWindowAttributes(w.conn, child).Reply(); err == nil && attributes.MapState == xproto.MapStateViewable {
				return child
			}
		}
	}
	w.t.Fatalf("no viewable window named %q", prefix)
	return 0
}

// picture is what the window shows right now.
func (w *paintWatcher) picture(window xproto.Window) (pixels []byte, width int) {
	w.t.Helper()
	geometry, err := xproto.GetGeometry(w.conn, xproto.Drawable(window)).Reply()
	if err != nil {
		w.t.Fatal(err)
	}
	image, err := xproto.GetImage(w.conn, xproto.ImageFormatZPixmap, xproto.Drawable(window), 0, 0, geometry.Width, geometry.Height, 0xffffffff).Reply()
	if err != nil {
		w.t.Fatal(err)
	}
	return image.Data, int(geometry.Width)
}

func paintedPixel(pixels []byte, width, x, y int) uint32 {
	at := (y*width + x) * 4
	return uint32(pixels[at+2])<<16 | uint32(pixels[at+1])<<8 | uint32(pixels[at])
}

// requireSteady asks the window to repaint the state it already shows, again
// and again, and looks each time. Repainting an unchanged state must never
// show anything but that state's finished picture.
func (w *paintWatcher) requireSteady(window xproto.Window, want []byte, width, rounds int) {
	w.t.Helper()
	expose := xproto.ExposeEvent{Window: window, Width: uint16(width), Height: 1}
	for round := 0; round < rounds; round++ {
		if err := xproto.SendEventChecked(w.conn, false, window, xproto.EventMaskExposure, string(expose.Bytes())).Check(); err != nil {
			w.t.Fatal(err)
		}
		got, _ := w.picture(window)
		if bytes.Equal(got, want) {
			continue
		}
		differing, firstX, firstY := 0, -1, -1
		for at := 0; at+4 <= len(got) && at+4 <= len(want); at += 4 {
			if !bytes.Equal(got[at:at+3], want[at:at+3]) {
				if differing == 0 {
					firstX, firstY = at/4%width, at/4/width
				}
				differing++
			}
		}
		w.t.Fatalf("repaint %d showed an unfinished picture: %d pixels differ from the finished one, the first at (%d,%d)", round+1, differing, firstX, firstY)
	}
}

// The home window carried its name from the moment it was mapped but painted
// afterwards, straight into the visible window, one checked request per
// rectangle and line of text, and it repainted the same way after every
// event. Anything that looked when the name appeared, or during a repaint,
// saw a blank or half-drawn window: the first card without the Close button
// is what scripts/home-validation.py kept capturing.
func TestNativeHomeWindowIsNeverSeenUnfinished(t *testing.T) {
	watcher := startPaintWatcher(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := chooseHome(ctx, "Choose a tool to begin.", false)
		done <- err
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("home window: %v", err)
		}
	}()
	window := watcher.find("Mnet: three tools")
	first, width := watcher.picture(window)
	// The two pixels the fixture samples: the first card and the Close button.
	if card, closeButton := paintedPixel(first, width, 20, 110), paintedPixel(first, width, 680, 486); card != 0x1c2a3b || closeButton != 0x304761 {
		t.Fatalf("home was named and viewable before its first paint finished: card pixel %#06x, Close pixel %#06x", card, closeButton)
	}
	watcher.requireSteady(window, first, width, 40)
}

// The device, peer chooser and layout windows publish their name after
// painting, but painted the same way: every repaint cleared the visible
// window and rebuilt it request by request.
func TestNativeToolWindowsRepaintWithoutShowingUnfinishedPictures(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/localapi/status":
			_, _ = w.Write([]byte(`{"status":"down","node_name":"Synthetic paint fixture"}`))
		case "/localapi/session-peers":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	layout, err := readDeskLayoutPreview(strings.NewReader(`{"version":1,"displays":[{"id":"local","device":"synthetic-a","x":0,"y":0,"width":100,"height":100,"pixel_width":1000,"pixel_height":1000},{"id":"neighbor","device":"synthetic-b","x":100,"y":0,"width":100,"height":100,"pixel_width":1000,"pixel_height":1000}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []struct {
		name, title string
		run         func(context.Context) error
	}{
		{"devices", "Mnet devices: read-only [down]", func(ctx context.Context) error { return runDeviceWindow(ctx, api.Client(), api.URL) }},
		{"peer chooser", "Mnet Remote Desktop: choose [unavailable]", func(ctx context.Context) error {
			_, err := chooseDesktopPeer(ctx, api.Client(), api.URL)
			return err
		}},
		{"layout", "Mnet Shared Desk", func(ctx context.Context) error { return showDeskLayoutPreview(ctx, layout) }},
	} {
		t.Run(tool.name, func(t *testing.T) {
			watcher := startPaintWatcher(t)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- tool.run(ctx) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("%s window: %v", tool.name, err)
				}
			}()
			window := watcher.find(tool.title)
			first, width := watcher.picture(window)
			watcher.requireSteady(window, first, width, 40)
		})
	}
}
