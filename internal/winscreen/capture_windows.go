//go:build windows

package winscreen

import (
	"bytes"
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"image/jpeg"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"fintex.au/mnet/internal/session"
	"golang.org/x/sys/windows"
)

// ErrSecureDesktop is returned when the desktop in front is not this
// session's own, which a program in the user's session can neither see nor
// control.
var ErrSecureDesktop = errors.New("winscreen: the secure desktop (a UAC prompt, the lock screen, a disconnected session or another user's console) is in front")

// ErrDPIUnaware is returned by NewCapturer and NewInjector in a process
// that is not DPI aware: on a scaled display GDI would capture only part of
// the screen while clicks spread over all of it. A manifest, or a window
// made before SetDPIAware, can leave a process so.
var ErrDPIUnaware = errors.New("winscreen: the process is not DPI aware; call SetDPIAware before making any window")

// ErrScreenChanged is returned by Capture once the primary monitor's size
// is no longer the one the capturer was made for: the session announced
// the old size, so it has to start again.
var ErrScreenChanged = errors.New("winscreen: the primary monitor changed size")

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procIsProcessDPIAware             = user32.NewProc("IsProcessDPIAware")
	procGetThreadDpiAwarenessContext  = user32.NewProc("GetThreadDpiAwarenessContext")
	procGetAwarenessFromDpiAwareness  = user32.NewProc("GetAwarenessFromDpiAwarenessContext")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	procGetIconInfo                   = user32.NewProc("GetIconInfo")
	procDrawIconEx                    = user32.NewProc("DrawIconEx")
	procOpenInputDesktop              = user32.NewProc("OpenInputDesktop")
	procCloseDesktop                  = user32.NewProc("CloseDesktop")
	procGetThreadDesktop              = user32.NewProc("GetThreadDesktop")
	procGetUserObjectInformationW     = user32.NewProc("GetUserObjectInformationW")
	procGetGuiResources               = user32.NewProc("GetGuiResources")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

const (
	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	smSwapButton      = 23

	srcCopy     = 0x00cc0020
	captureBlt  = 0x40000000
	biRGB       = 0
	dibRGB      = 0 // DIB_RGB_COLORS
	diNormal    = 0x0003
	cursorShows = 0x00000001 // CURSOR_SHOWING
	uoiName     = 2
	hgdiError   = ^uintptr(0)

	desktopReadObjects = 0x0001

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, (HANDLE)-4.
	dpiPerMonitorAwareV2 = ^uintptr(3)

	// DPI_AWARENESS values.
	dpiUnaware         = 0
	dpiAwareSystem     = 1
	dpiAwarePerMonitor = 2

	defaultQuality = 70
)

type bitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

// bitmapInfo is BITMAPINFO with room for the three masks a driver may
// write after the header.
type bitmapInfo struct {
	header bitmapInfoHeader
	colors [3]uint32
}

type cursorInfo struct {
	size   uint32
	flags  uint32
	cursor uintptr
	x, y   int32
}

type iconInfo struct {
	icon       int32
	xHot, yHot uint32
	mask       uintptr
	color      uintptr
}

var dpiOnce sync.Once

// SetDPIAware makes the process aware of each monitor's DPI, so that sizes
// and positions are physical pixels, the same for capture and input. It
// falls back to system DPI awareness before Windows 10 version 1703. A
// process whose manifest already set its awareness keeps it.
func SetDPIAware() {
	dpiOnce.Do(func() {
		if procSetProcessDpiAwarenessContext.Find() == nil {
			r, _, err := procSetProcessDpiAwarenessContext.Call(dpiPerMonitorAwareV2)
			if r != 0 || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				return // set now, or set already
			}
		}
		if procSetProcessDPIAware.Find() == nil {
			procSetProcessDPIAware.Call()
		}
	})
}

// dpiAwareness is this thread's DPI_AWARENESS, which Go's threads take
// from the process. The tests replace it.
var dpiAwareness = threadDPIAwareness

func threadDPIAwareness() int {
	if procGetThreadDpiAwarenessContext.Find() == nil && procGetAwarenessFromDpiAwareness.Find() == nil {
		ctx, _, _ := procGetThreadDpiAwarenessContext.Call()
		a, _, _ := procGetAwarenessFromDpiAwareness.Call(ctx)
		return int(int32(a)) // DPI_AWARENESS_INVALID is -1
	}
	// Before Windows 10 version 1607.
	if procIsProcessDPIAware.Find() == nil {
		if r, _, _ := procIsProcessDPIAware.Call(); r != 0 {
			return dpiAwareSystem
		}
	}
	return dpiUnaware
}

// checkDPIAware makes the process DPI aware if nothing has decided yet,
// and fails if it is not: physical pixels are needed for capture and input
// to agree. System awareness, all there is before Windows 10 version 1703,
// is accepted.
func checkDPIAware() error {
	SetDPIAware()
	if dpiAwareness() < dpiAwareSystem {
		return ErrDPIUnaware
	}
	return nil
}

func metric(index uintptr) int {
	r, _, _ := procGetSystemMetrics.Call(index)
	return int(int32(r))
}

// primaryScreen is the primary monitor and the virtual desktop now.
func primaryScreen() (screen, error) {
	if err := procGetSystemMetrics.Find(); err != nil {
		return screen{}, err
	}
	s := screen{
		w: metric(smCXScreen), h: metric(smCYScreen),
		vx: metric(smXVirtualScreen), vy: metric(smYVirtualScreen),
		vw: metric(smCXVirtualScreen), vh: metric(smCYVirtualScreen),
		swap: metric(smSwapButton) != 0,
	}
	return s, s.check()
}

// onInputDesktop reports whether the desktop taking input is this
// process's own. A program in the user's session cannot open the secure
// desktop at all.
func onInputDesktop() bool {
	if procOpenInputDesktop.Find() != nil || procGetThreadDesktop.Find() != nil || procGetUserObjectInformationW.Find() != nil {
		return false
	}
	in, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if in == 0 {
		return false
	}
	defer procCloseDesktop.Call(in)
	// Not to be closed: the thread's desktop belongs to the thread.
	own, _, _ := procGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	if own == 0 {
		return false
	}
	a, b := objectName(in), objectName(own)
	return a != "" && a == b
}

// OnInputDesktop reports whether this session's own desktop is in front, so
// that a window on it can be seen: not the secure desktop, for which Capture
// returns ErrSecureDesktop.
func OnInputDesktop() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return onInputDesktop()
}

func objectName(h uintptr) string {
	var buf [256]uint16
	var need uint32
	r, _, _ := procGetUserObjectInformationW.Call(h, uoiName, uintptr(unsafe.Pointer(&buf[0])), unsafe.Sizeof(buf), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// Capturer takes JPEG pictures of the primary monitor with GDI, the mouse
// pointer drawn in, scaled so the long side is at most 1920 pixels with
// both sides even: the size ffmpeg's video would be. It is the picture
// fallback when there is no video.
type Capturer struct {
	quality atomic.Int32

	mu               sync.Mutex
	screenW, screenH int // the primary monitor it was made for
	frameW, frameH   int
	dc, bitmap       uintptr // a memory DC and a bitmap of the monitor's size, not selected in between captures
	bgra             []byte  // the monitor, top-down BGRA
	frame            *image.RGBA
	seed             maphash.Seed
	hash             uint64
	last             []byte // the last JPEG
	closed           bool
}

var _ interface {
	session.Capturer
	session.TuneableCapturer
} = (*Capturer)(nil)

// NewCapturer makes a capturer for the primary monitor and takes one
// picture, so that a process with no desktop to see fails here. It makes
// the process DPI aware, and returns ErrDPIUnaware if it cannot be.
func NewCapturer() (*Capturer, error) {
	if err := checkDPIAware(); err != nil {
		return nil, err
	}
	s, err := primaryScreen()
	if err != nil {
		return nil, err
	}
	fw, fh := frameSize(s.w, s.h)
	if fw == 0 {
		return nil, fmt.Errorf("winscreen: primary monitor %dx%d", s.w, s.h)
	}
	c := &Capturer{
		screenW: s.w, screenH: s.h, frameW: fw, frameH: fh,
		bgra:  make([]byte, s.w*s.h*4),
		frame: image.NewRGBA(image.Rect(0, 0, fw, fh)),
		seed:  maphash.MakeSeed(),
	}
	c.quality.Store(defaultQuality)
	c.mu.Lock()
	err = c.grabLocked()
	c.mu.Unlock()
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Geometry is the size of the pictures, which stays the same for the
// capturer's life.
func (c *Capturer) Geometry() (int, int) { return c.frameW, c.frameH }

// Screen is the size in pixels of the primary monitor that the capturer was
// made for, which its pictures may be smaller than.
func (c *Capturer) Screen() (int, int) { return c.screenW, c.screenH }

// Check returns ErrScreenChanged once the primary monitor's size is no longer
// that, without taking a picture. A size that cannot be read is no change.
func (c *Capturer) Check() error {
	s, err := currentScreen()
	if err != nil || s.w == c.screenW && s.h == c.screenH {
		return nil
	}
	return fmt.Errorf("%w: %dx%d, was %dx%d", ErrScreenChanged, s.w, s.h, c.screenW, c.screenH)
}

// Look returns what Capture would fail with now, without taking a picture:
// ErrSecureDesktop, or what Check returns.
func (c *Capturer) Look() error {
	if !inFront() {
		return ErrSecureDesktop
	}
	return c.Check()
}

// inFront is OnInputDesktop, replaced in tests.
var inFront = OnInputDesktop

// SetQuality sets the JPEG quality, held to 20 to 90.
func (c *Capturer) SetQuality(q int) {
	c.quality.Store(int32(min(max(q, 20), 90)))
}

// Capture takes a picture. changed is false when the pixels are the ones
// sent last; the picture returned is then the last one. It returns
// ErrSecureDesktop while the secure desktop is in front, and
// ErrScreenChanged once the monitor's size has changed.
func (c *Capturer) Capture() ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.grabLocked(); err != nil {
		return nil, false, err
	}
	scaleBGRA(c.frame.Pix, c.frameW, c.frameH, c.bgra, c.screenW, c.screenH)
	sum := maphash.Bytes(c.seed, c.frame.Pix)
	if c.last != nil && sum == c.hash {
		return c.last, false, nil
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, c.frame, &jpeg.Options{Quality: int(c.quality.Load())}); err != nil {
		return nil, false, err
	}
	c.hash, c.last = sum, buf.Bytes()
	return c.last, true, nil
}

// Close gives back the GDI objects. Capture fails after it; a second
// Close does nothing.
func (c *Capturer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.bitmap != 0 {
		procDeleteObject.Call(c.bitmap)
		c.bitmap = 0
	}
	if c.dc != 0 {
		procDeleteDC.Call(c.dc)
		c.dc = 0
	}
	c.last = nil
	return nil
}

// grabLocked copies the monitor and pointer into c.bgra.
func (c *Capturer) grabLocked() error {
	if c.closed {
		return errors.New("winscreen: capturer closed")
	}
	// The screen DC is given back on the thread that took it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !onInputDesktop() {
		return ErrSecureDesktop
	}
	s, err := primaryScreen()
	if err != nil {
		return err
	}
	if s.w != c.screenW || s.h != c.screenH {
		return fmt.Errorf("%w: %dx%d, was %dx%d", ErrScreenChanged, s.w, s.h, c.screenW, c.screenH)
	}
	screenDC, _, err := procGetDC.Call(0)
	if screenDC == 0 {
		return fmt.Errorf("winscreen: GetDC: %w", err)
	}
	defer procReleaseDC.Call(0, screenDC)
	if c.dc == 0 {
		if c.dc, _, err = procCreateCompatibleDC.Call(screenDC); c.dc == 0 {
			return fmt.Errorf("winscreen: CreateCompatibleDC: %w", err)
		}
	}
	if c.bitmap == 0 {
		if c.bitmap, _, err = procCreateCompatibleBitmap.Call(screenDC, uintptr(c.screenW), uintptr(c.screenH)); c.bitmap == 0 {
			return fmt.Errorf("winscreen: CreateCompatibleBitmap: %w", err)
		}
	}
	old, _, err := procSelectObject.Call(c.dc, c.bitmap)
	if old == 0 || old == hgdiError {
		return fmt.Errorf("winscreen: SelectObject: %w", err)
	}
	ok, _, bltErr := procBitBlt.Call(c.dc, 0, 0, uintptr(c.screenW), uintptr(c.screenH), screenDC, 0, 0, srcCopy|captureBlt)
	if ok != 0 {
		drawPointer(c.dc)
	}
	// GetDIBits needs the bitmap out of every DC.
	procSelectObject.Call(c.dc, old)
	if ok == 0 {
		if !onInputDesktop() {
			return ErrSecureDesktop
		}
		return fmt.Errorf("winscreen: BitBlt: %w", bltErr)
	}
	bi := bitmapInfo{header: bitmapInfoHeader{
		size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(c.screenW), height: -int32(c.screenH), // top-down
		planes: 1, bitCount: 32, compression: biRGB,
	}}
	lines, _, err := procGetDIBits.Call(c.dc, c.bitmap, 0, uintptr(c.screenH), uintptr(unsafe.Pointer(&c.bgra[0])), uintptr(unsafe.Pointer(&bi)), dibRGB)
	if int(int32(lines)) != c.screenH {
		return fmt.Errorf("winscreen: GetDIBits copied %d of %d lines: %w", int32(lines), c.screenH, err)
	}
	return nil
}

// drawPointer draws the mouse pointer where it is. The primary monitor's
// top-left corner is the desktop's (0, 0), so a pointer on another monitor
// falls outside the bitmap. Not drawing it is not an error.
func drawPointer(dc uintptr) {
	ci := cursorInfo{size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.flags&cursorShows == 0 || ci.cursor == 0 {
		return
	}
	drawCursor(dc, ci.cursor, ci.x, ci.y)
}

// drawCursor draws cursor with its hot spot at (x, y).
func drawCursor(dc, cursor uintptr, x, y int32) bool {
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
		// GetIconInfo makes two bitmaps for its caller to delete.
		x -= int32(ii.xHot)
		y -= int32(ii.yHot)
		if ii.mask != 0 {
			procDeleteObject.Call(ii.mask)
		}
		if ii.color != 0 {
			procDeleteObject.Call(ii.color)
		}
	}
	r, _, _ := procDrawIconEx.Call(dc, uintptr(x), uintptr(y), cursor, 0, 0, 0, 0, diNormal)
	return r != 0
}

// scaleBGRA writes the dw by dh RGBA picture of the sw by sh BGRA image
// src into dst: each picture pixel is the mean of the source pixels it
// covers, so text stays readable. The alpha is opaque.
func scaleBGRA(dst []byte, dw, dh int, src []byte, sw, sh int) {
	if dw == sw && dh == sh {
		for i := 0; i+3 < len(dst) && i+3 < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
		}
		return
	}
	span := func(i, d, s int) (int, int) {
		a, b := i*s/d, (i+1)*s/d
		return a, max(b, a+1)
	}
	cols := make([][2]int, dw)
	for x := range cols {
		cols[x][0], cols[x][1] = span(x, dw, sw)
	}
	for y := 0; y < dh; y++ {
		y0, y1 := span(y, dh, sh)
		o := y * dw * 4
		for x := 0; x < dw; x++ {
			x0, x1 := cols[x][0], cols[x][1]
			var r, g, b uint32
			for sy := y0; sy < y1; sy++ {
				row := src[(sy*sw+x0)*4 : (sy*sw+x1)*4]
				for i := 0; i < len(row); i += 4 {
					b += uint32(row[i])
					g += uint32(row[i+1])
					r += uint32(row[i+2])
				}
			}
			n := uint32((y1 - y0) * (x1 - x0))
			dst[o], dst[o+1], dst[o+2], dst[o+3] = byte(r/n), byte(g/n), byte(b/n), 255
			o += 4
		}
	}
}
