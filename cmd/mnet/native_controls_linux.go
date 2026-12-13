//go:build linux

package main

import (
	"errors"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// These native controls paint literal RGB pixels, not allocated palette colors.
// A different visual must fail before any window or local-evidence read, rather
// than rendering an unreadable selection, disabled state or consent boundary.
// This is not the raw image upload format check needed by the desktop viewer.
func nativeControlsRGB(screen *xproto.ScreenInfo) bool {
	if screen == nil || screen.RootDepth != 24 {
		return false
	}
	for _, depth := range screen.AllowedDepths {
		if depth.Depth != 24 {
			continue
		}
		for _, visual := range depth.Visuals {
			if visual.VisualId == screen.RootVisual && visual.Class == xproto.VisualClassTrueColor && visual.RedMask == 0xff0000 && visual.GreenMask == 0xff00 && visual.BlueMask == 0xff {
				return true
			}
		}
	}
	return false
}

// Fixed-size engineering controls do not reflow when the desktop changes.
// Watch the root, not only the child window, before any evidence read. The
// round trip after subscription closes the setup-to-watch geometry gap.
func nativeControlsWatchRoot(c *xgb.Conn, screen *xproto.ScreenInfo) error {
	if err := xproto.ChangeWindowAttributesChecked(c, screen.Root, xproto.CwEventMask, []uint32{xproto.EventMaskStructureNotify}).Check(); err != nil {
		return errors.New("native controls root watch unavailable")
	}
	geometry, err := xproto.GetGeometry(c, xproto.Drawable(screen.Root)).Reply()
	if err != nil || geometry.Width != screen.WidthInPixels || geometry.Height != screen.HeightInPixels {
		return errors.New("native controls root geometry changed")
	}
	return nil
}
func nativeControlsRootChanged(screen *xproto.ScreenInfo, event xproto.ConfigureNotifyEvent) bool {
	return event.Window == screen.Root && (event.Width != screen.WidthInPixels || event.Height != screen.HeightInPixels)
}

// nativeFrame is the off-screen picture of a fixed-size native control.
// Drawing straight into a mapped window shows every step: the cleared
// background, then each rectangle and line of text as its own request, so a
// person, a screenshot or an assistive tool that looks during a repaint sees
// a blank or half-drawn control. A control draws into its frame and then
// publishes it with one copy, and names a state only after publishing it.
type nativeFrame struct {
	conn          *xgb.Conn
	window        xproto.Window
	pixmap        xproto.Pixmap
	gc            xproto.Gcontext
	width, height uint16
}

func newNativeFrame(c *xgb.Conn, screen *xproto.ScreenInfo, window xproto.Window, width, height uint16) (*nativeFrame, error) {
	pixmap, err := xproto.NewPixmapId(c)
	if err != nil {
		return nil, err
	}
	if err = xproto.CreatePixmapChecked(c, screen.RootDepth, pixmap, xproto.Drawable(window), width, height).Check(); err != nil {
		return nil, errors.New("native controls frame unavailable")
	}
	gc, err := xproto.NewGcontextId(c)
	if err != nil {
		return nil, err
	}
	// Without graphics exposures: a copy must not answer with an event that
	// the control would take as a reason to repaint and copy again.
	if err = xproto.CreateGCChecked(c, gc, xproto.Drawable(window), xproto.GcGraphicsExposures, []uint32{0}).Check(); err != nil {
		return nil, errors.New("native controls frame unavailable")
	}
	return &nativeFrame{conn: c, window: window, pixmap: pixmap, gc: gc, width: width, height: height}, nil
}

// drawable is where the control draws its next picture.
func (f *nativeFrame) drawable() xproto.Drawable { return xproto.Drawable(f.pixmap) }

// publish shows the finished picture in one request.
func (f *nativeFrame) publish() error {
	return xproto.CopyAreaChecked(f.conn, f.drawable(), xproto.Drawable(f.window), f.gc, 0, 0, 0, 0, f.width, f.height).Check()
}
