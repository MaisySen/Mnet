//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"fintex.au/mnet/internal/session"
)

// X11 screen capture and input injection. Wayland sessions refuse
// capture; they need a portal backend, which is later work.

type x11Host struct {
	inputMu   sync.Mutex
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
	pressed   [256]bool       // buttons this injector holds
	keys      map[string]byte // named keys it holds, and their keycodes
	conn      *xgb.Conn
	root      xproto.Window
	w, h      int
	scale     int // downscale factor: frames are capped on the long edge
	last      []byte
	lastRGBA  *image.RGBA
	jpegQ     atomic.Int32
	textMode  string
	textKeys  []textKey   // spare keycodes bound for out-of-layout text
	closing   atomic.Bool // Close was called: stop pacing text
	live      func() bool // of the event at hand, or nil: whether to go on. Under inputMu.
	// videoSize, for an injector whose session may send video, is the size of
	// the video its viewer sees now, 0 by 0 for pictures. Under inputMu.
	videoSize func() (int, int)
}

// remapSettle is how long clients get to read a key typed from a spare
// keycode before that keycode is rebound or handed back.
const remapSettle = 150 * time.Millisecond

func newX11Capturer() (session.Capturer, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("X11 connect (set DISPLAY; Wayland unsupported): %w", err)
	}
	setup := xproto.Setup(c)
	scr := setup.DefaultScreen(c)
	root := scr.Root
	w, h := int(scr.WidthInPixels), int(scr.HeightInPixels)
	xtest.Init(c)
	x := &x11Host{conn: c, root: root, w: w, h: h, scale: capScale(w, h)}
	x.jpegQ.Store(70)
	return x, nil
}

func newX11Injector() (session.Injector, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("X11 connect (set DISPLAY): %w", err)
	}
	if err := xtest.Init(c); err != nil {
		c.Close()
		return nil, err
	}
	// The capturer is a separate x11Host. This one must derive the same frame
	// scale itself, or frame-space pointer events land unscaled on any screen
	// whose long edge exceeds the 1280-pixel capture cap.
	scr := xproto.Setup(c).DefaultScreen(c)
	w, h := int(scr.WidthInPixels), int(scr.HeightInPixels)
	return &x11Host{conn: c, root: scr.Root, w: w, h: h, scale: capScale(w, h)}, nil
}

// capScale picks a downscale factor so the long edge is <= 1280.
func capScale(w, h int) int {
	long := w
	if h > long {
		long = h
	}
	scale := 1
	for long/scale > 1280 {
		scale++
	}
	return scale
}

func (x *x11Host) Geometry() (int, int) { return x.w / x.scale, x.h / x.scale }

// ScreenSize is the size of the screen itself, of which Geometry's is a part.
func (x *x11Host) ScreenSize() (int, int) { return x.w, x.h }

// SetQuality adapts the JPEG encode quality to path conditions (the
// session layer drives it from the measured round trip).
func (x *x11Host) SetQuality(q int) {
	if q < 20 {
		q = 20
	}
	if q > 90 {
		q = 90
	}
	x.jpegQ.Store(int32(q))
}

// grab captures and downscales the screen to one RGBA image.
func (x *x11Host) grab() (*image.RGBA, error) {
	if x.closed.Load() {
		return nil, fmt.Errorf("X11 capture closed")
	}
	reply, err := xproto.GetImage(x.conn, xproto.ImageFormatZPixmap, xproto.Drawable(x.root),
		0, 0, uint16(x.w), uint16(x.h), 0xffffffff).Reply()
	if err != nil {
		return nil, err
	}
	// ZPixmap on a 24/32bpp TrueColor screen: BGRX byte order.
	src := reply.Data
	n := x.w * x.h
	if len(src) < n*4 {
		return nil, fmt.Errorf("short image: %d bytes for %dx%d", len(src), x.w, x.h)
	}
	img := image.NewRGBA(image.Rect(0, 0, x.w, x.h))
	j := 0
	for i := 0; i < n; i++ {
		img.Pix[j+0] = src[i*4+2] // R
		img.Pix[j+1] = src[i*4+1] // G
		img.Pix[j+2] = src[i*4+0] // B
		img.Pix[j+3] = 255
		j += 4
	}
	if x.scale > 1 {
		img = downscale(img, x.scale)
	}
	return img, nil
}

func (x *x11Host) Capture() ([]byte, bool, error) {
	img, err := x.grab()
	if err != nil {
		return nil, false, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: int(x.jpegQ.Load())}); err != nil {
		return nil, false, err
	}
	changed := !bytes.Equal(buf.Bytes(), x.last)
	x.last = buf.Bytes()
	x.lastRGBA = img
	return buf.Bytes(), changed, nil
}

// CaptureDelta sends only changed 64x64 tiles when a minority of the
// screen moved; past 60% changed tiles a full frame is cheaper.
func (x *x11Host) CaptureDelta() ([]byte, []session.Tile, error) {
	img, err := x.grab()
	if err != nil {
		return nil, nil, err
	}
	// A new canvas cannot be sent as deltas against the old dimensions.
	if x.lastRGBA != nil && x.lastRGBA.Bounds() != img.Bounds() {
		x.lastRGBA = nil
	}
	rects := session.DiffTiles(x.lastRGBA, img, 64)
	b := img.Bounds()
	total := ((b.Dx() + 63) / 64) * ((b.Dy() + 63) / 64)
	if x.lastRGBA != nil && len(rects) == 0 {
		return nil, nil, nil
	}
	if x.lastRGBA != nil && len(rects) <= total*3/5 {
		tiles, err := session.EncodeTiles(img, rects, int(x.jpegQ.Load()))
		if err != nil {
			return nil, nil, err
		}
		x.lastRGBA = img
		return nil, tiles, nil
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: int(x.jpegQ.Load())}); err != nil {
		return nil, nil, err
	}
	x.lastRGBA = img
	x.last = buf.Bytes()
	return buf.Bytes(), nil, nil
}

// downscale averages scale-by-scale blocks. Cheap and good enough at
// the factors used here.
func downscale(src *image.RGBA, factor int) *image.RGBA {
	w := src.Rect.Dx() / factor
	h := src.Rect.Dy() / factor
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x0 := 0; x0 < w; x0++ {
			var r, g, b, n int
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					i := src.PixOffset(src.Rect.Min.X+x0*factor+dx, src.Rect.Min.Y+y*factor+dy)
					r += int(src.Pix[i])
					g += int(src.Pix[i+1])
					b += int(src.Pix[i+2])
					n++
				}
			}
			o := out.PixOffset(x0, y)
			out.Pix[o] = uint8(r / n)
			out.Pix[o+1] = uint8(g / n)
			out.Pix[o+2] = uint8(b / n)
			out.Pix[o+3] = 255
		}
	}
	return out
}

// Inject applies an event of a viewer without a grant. Such viewers do not
// count notches: each of their wheel events is one, up or else down.
func (x *x11Host) Inject(ev session.InputEvent) error {
	if ev.Action == "scroll" {
		if ev.DX = 0; ev.DY >= 0 {
			ev.DY = 1
		} else {
			ev.DY = -1
		}
	}
	return x.InjectAuthorized(ev, nil)
}

// InjectAuthorized applies one viewer input event via XTEST. Coordinates
// arrive in scaled frame space; multiply back to screen space. A text ends
// when live, unless it is nil, says that the viewer may no longer type.
func (x *x11Host) InjectAuthorized(ev session.InputEvent, live func() bool) error {
	x.inputMu.Lock()
	defer x.inputMu.Unlock()
	x.live = live
	defer func() { x.live = nil }()
	if x.conn == nil || x.closed.Load() {
		return fmt.Errorf("injector not connected")
	}
	switch ev.Kind {
	case "pointer":
		switch ev.Action {
		case "move", "down", "up", "click":
			btn := buttonCode(ev.Button)
			if btn == 0 && ev.Action != "move" {
				return inputRefused("unknown button")
			}
			rootX, rootY, err := x.pointerTarget(ev)
			if err != nil {
				return err
			}
			xtest.FakeInput(x.conn, xproto.MotionNotify, 0, 0, x.root, rootX, rootY, 0)
			if ev.Action == "move" {
				return nil
			}
			if ev.Action == "down" || ev.Action == "click" {
				if err := x.press(btn); err != nil {
					return err
				}
			}
			if ev.Action == "up" || ev.Action == "click" {
				return x.lift(x.conn, btn)
			}
		case "scroll":
			for _, btn := range wheelTurns(ev) {
				if err := errors.Join(x.press(btn), x.lift(x.conn, btn)); err != nil {
					return err
				}
			}
		}
	case "key":
		switch {
		case ev.Key != "" && ev.Text != "":
			return inputRefused("a key event with both text and a key")
		case ev.Key != "":
			return x.namedKey(ev.Key, ev.Action)
		case ev.Text != "":
			return x.TypeText(ev.Text)
		}
	}
	x.conn.Sync()
	return nil
}

// pointerTarget maps an event's position in the picture its viewer sees to
// root coordinates.
func (x *x11Host) pointerTarget(ev session.InputEvent) (int16, int16, error) {
	if w, h := x.shownVideo(); w > 0 {
		return x11VideoTarget(ev, w, h, x.w, x.h)
	}
	scale, frameW, frameH := 1, 0, 0
	if x.w > 0 && x.scale > 0 {
		scale = x.scale
		frameW, frameH = x.Geometry()
	}
	return x11PointerTarget(ev, frameW, frameH, scale)
}

// buttonCode is the X button of that name, or 0. An older viewer that names
// none means the left one.
func buttonCode(name string) byte {
	switch name {
	case "", "left":
		return 1
	case "middle":
		return 2
	case "right":
		return 3
	}
	return 0
}

// maxWheelTurns bounds what one scroll event turns the wheel, each way. Two
// fingers over the whole picture are 12 notches.
const maxWheelTurns = 50

// wheelTurns is the buttons that turn the wheel for a scroll, one press for
// each notch: 4 is up, 5 down, 6 left and 7 right.
func wheelTurns(ev session.InputEvent) []byte {
	turn := func(by int, less, more byte) []byte {
		if by < 0 {
			more, by = less, -max(by, -maxWheelTurns)
		}
		return bytes.Repeat([]byte{more}, min(by, maxWheelTurns))
	}
	return append(turn(ev.DY, 4, 5), turn(ev.DX, 6, 7)...)
}

// press and lift work one button. It counts as held from before the press, so
// that it is let go also when the answer to the press is lost.
func (x *x11Host) press(btn byte) error {
	x.pressed[btn] = true
	return xtest.FakeInputChecked(x.conn, xproto.ButtonPress, btn, 0, x.root, 0, 0, 0).Check()
}

func (x *x11Host) lift(c *xgb.Conn, btn byte) error {
	err := xtest.FakeInputChecked(c, xproto.ButtonRelease, btn, 0, x.root, 0, 0, 0).Check()
	if err == nil {
		x.pressed[btn] = false
	}
	return err
}

// keyNamed is the X symbol of a key that viewers send by name.
func keyNamed(name string) (xproto.Keysym, bool) {
	switch name {
	case "enter":
		return 0xff0d, true
	case "backspace":
		return 0xff08, true
	}
	return 0, false
}

// namedKey presses a named key, releases it, or both.
func (x *x11Host) namedKey(name, action string) error {
	sym, known := keyNamed(name)
	if !known || action != "" && action != "down" && action != "up" {
		return inputRefused("unknown key or key action")
	}
	if action != "up" {
		code := keycodeFor(x.conn, sym)
		if code == 0 {
			return inputRefused("the keyboard has no such key")
		}
		if err := x.pressKey(name, code); err != nil || action == "down" {
			return err
		}
	}
	if _, held := x.keys[name]; !held {
		return inputRefused("release of a key that is not held")
	}
	return x.liftKey(x.conn, name)
}

func (x *x11Host) pressKey(name string, code byte) error {
	if x.keys == nil {
		x.keys = map[string]byte{}
	}
	x.keys[name] = code
	return xtest.FakeInputChecked(x.conn, xproto.KeyPress, code, 0, x.root, 0, 0, 0).Check()
}

func (x *x11Host) liftKey(c *xgb.Conn, name string) error {
	err := xtest.FakeInputChecked(c, xproto.KeyRelease, x.keys[name], 0, x.root, 0, 0, 0).Check()
	if err == nil {
		delete(x.keys, name)
	}
	return err
}

// ReleaseAll lets go of the buttons and keys this injector holds, where the
// mouse is.
func (x *x11Host) ReleaseAll() error {
	x.inputMu.Lock()
	defer x.inputMu.Unlock()
	if x.conn == nil || x.closed.Load() {
		return nil // Close has let go
	}
	return x.releaseLocked()
}

func (x *x11Host) releaseLocked() error {
	err := x.releaseOver(x.conn)
	if err == nil {
		return nil
	}
	// The server keeps what a lost connection pressed. Another can lift it.
	c, dialErr := xgb.NewConn()
	if dialErr != nil {
		return errors.Join(err, dialErr)
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		return err
	}
	return x.releaseOver(c)
}

func (x *x11Host) releaseOver(c *xgb.Conn) error {
	var failed error
	for btn, down := range x.pressed {
		if down {
			failed = errors.Join(failed, x.lift(c, byte(btn)))
		}
	}
	for name := range x.keys {
		failed = errors.Join(failed, x.liftKey(c, name))
	}
	return failed
}

// keycodeFor finds the keycode that produces a keysym in the current
// keyboard mapping.
func keycodeFor(c *xgb.Conn, sym xproto.Keysym) byte {
	setup := xproto.Setup(c)
	min, max := setup.MinKeycode, setup.MaxKeycode
	mapping, err := xproto.GetKeyboardMapping(c, min, byte(max-min+1)).Reply()
	if err != nil {
		return 0
	}
	per := int(mapping.KeysymsPerKeycode)
	for kc := int(min); kc <= int(max); kc++ {
		for i := 0; i < per; i++ {
			if mapping.Keysyms[(kc-int(min))*per+i] == sym {
				return byte(kc)
			}
		}
	}
	return 0
}

// Close rejects further input, releases what this injector left down, then
// closes its dedicated X connection. It is safe for repeated host Stop calls.
// A running platform action is serialized, not forcibly interrupted.
func (x *x11Host) Close() error {
	x.closing.Store(true)
	x.closeOnce.Do(func() {
		x.inputMu.Lock()
		defer x.inputMu.Unlock()
		x.closed.Store(true)
		if x.conn == nil {
			return
		}
		x.closeErr = x.releaseLocked()
		// Hand back the spare keycodes text typing bound, or every session
		// would cost this display some until none is left. Clients translate
		// a key event with the map they hold when they read it, so give text
		// typed just before this Close a moment to be read first.
		var wait time.Duration
		for _, key := range x.textKeys {
			if key.sym != 0 {
				wait = max(wait, remapSettle-time.Since(key.used))
			}
		}
		if wait > 0 {
			x.conn.Sync()
			time.Sleep(wait)
		}
		for i, key := range x.textKeys {
			if key.sym == 0 {
				continue // taken but never bound
			}
			if mapping, err := xproto.GetKeyboardMapping(x.conn, xproto.Keycode(key.code), 1).Reply(); err != nil {
				x.closeErr = errors.Join(x.closeErr, err)
			} else if err = xproto.ChangeKeyboardMappingChecked(x.conn, 1, xproto.Keycode(key.code), mapping.KeysymsPerKeycode, make([]xproto.Keysym, mapping.KeysymsPerKeycode)).Check(); err != nil {
				x.closeErr = errors.Join(x.closeErr, err)
			}
			x.textKeys[i].sym = 0
		}
		x.textKeys = nil
		x.conn.Sync()
		x.conn.Close()
	})
	return x.closeErr
}

// x11PointerTarget maps a frame-space pointer event to root coordinates. The
// viewer chooses the numbers, so they are bounded before the product is cut
// to the 16 bits X carries: a press outside the frame is refused rather than
// landing somewhere the viewer did not point, while a move or release is held
// at the frame edge so a held button is always released.
func x11PointerTarget(ev session.InputEvent, frameW, frameH, scale int) (int16, int16, error) {
	if scale < 1 {
		scale = 1
	}
	// Unknown or oversized geometry still cannot exceed what X can address.
	if addressable := math.MaxInt16/scale + 1; frameW < 1 || frameW > addressable {
		frameW = addressable
	}
	if addressable := math.MaxInt16/scale + 1; frameH < 1 || frameH > addressable {
		frameH = addressable
	}
	x, y, err := x11PointerInside(ev, frameW, frameH)
	if err != nil {
		return 0, 0, err
	}
	return int16(x * scale), int16(y * scale), nil
}

// x11PointerInside is the event's position inside a frame, by the rules above.
func x11PointerInside(ev session.InputEvent, frameW, frameH int) (int, int, error) {
	x, y := ev.X, ev.Y
	if x < 0 || y < 0 || x >= frameW || y >= frameH {
		if pointerPress(ev) {
			return 0, 0, inputRefused(fmt.Sprintf("pointer press outside the %dx%d frame", frameW, frameH))
		}
		x, y = min(max(x, 0), frameW-1), min(max(y, 0), frameH-1)
	}
	return x, y, nil
}

func pointerPress(ev session.InputEvent) bool {
	return ev.Kind == "pointer" && (ev.Action == "down" || ev.Action == "click")
}
