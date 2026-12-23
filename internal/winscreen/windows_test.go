//go:build windows

package winscreen

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"reflect"
	"testing"
	"unsafe"

	"fintex.au/mnet/internal/session"
	"golang.org/x/sys/windows"
)

// These tests run on a computer someone may be using. No test may move its
// pointer, type on it or take a picture of its screen, not even to throw it
// away: SendInput, the copy from the screen (BitBlt) and the PATH on which
// ffmpeg is found are swapped out for the whole test binary before any test
// runs, and what reaches the first two panics. A test that wants to see input
// installs its own recorder. The TestRealDesktop tests get the real ones back
// from needRealDesktop and useRealInput, on GitHub's runner alone.
func TestMain(m *testing.M) {
	sendInput = refuseInput
	procBitBlt = noBitBlt
	os.Setenv("PATH", "")
	os.Exit(m.Run())
}

func refuseInput([]input) (int, error) {
	panic("a test reached SendInput")
}

// The Windows ABI: INPUT is a DWORD and a union whose largest member is
// MOUSEINPUT, aligned for its ULONG_PTR.
func TestInputLayout(t *testing.T) {
	var in input
	var ki keybdInput
	var bi bitmapInfoHeader
	var ci cursorInfo
	var ii iconInfo
	ptr := unsafe.Sizeof(uintptr(0))
	want := map[string][2]uintptr{
		"INPUT":                  {unsafe.Sizeof(in), 28},
		"INPUT union":            {unsafe.Offsetof(in.mi), 4},
		"MOUSEINPUT":             {unsafe.Sizeof(in.mi), 24},
		"MOUSEINPUT dwExtraInfo": {unsafe.Offsetof(in.mi.extraInfo), 20},
		"KEYBDINPUT":             {unsafe.Sizeof(ki), 16},
		"KEYBDINPUT dwExtraInfo": {unsafe.Offsetof(ki.extraInfo), 12},
		"KEYBDINPUT dwFlags":     {unsafe.Offsetof(ki.flags), 4},
		"BITMAPINFOHEADER":       {unsafe.Sizeof(bi), 40},
		"CURSORINFO":             {unsafe.Sizeof(ci), 20},
		"CURSORINFO ptScreenPos": {unsafe.Offsetof(ci.x), 12},
		"ICONINFO":               {unsafe.Sizeof(ii), 20},
		"ICONINFO hbmMask":       {unsafe.Offsetof(ii.mask), 12},
	}
	if ptr == 8 {
		want["INPUT"] = [2]uintptr{unsafe.Sizeof(in), 40}
		want["INPUT union"] = [2]uintptr{unsafe.Offsetof(in.mi), 8}
		want["MOUSEINPUT"] = [2]uintptr{unsafe.Sizeof(in.mi), 32}
		want["MOUSEINPUT dwExtraInfo"] = [2]uintptr{unsafe.Offsetof(in.mi.extraInfo), 24}
		want["KEYBDINPUT"] = [2]uintptr{unsafe.Sizeof(ki), 24}
		want["KEYBDINPUT dwExtraInfo"] = [2]uintptr{unsafe.Offsetof(ki.extraInfo), 16}
		want["CURSORINFO"] = [2]uintptr{unsafe.Sizeof(ci), 24}
		want["CURSORINFO ptScreenPos"] = [2]uintptr{unsafe.Offsetof(ci.x), 16}
		want["ICONINFO"] = [2]uintptr{unsafe.Sizeof(ii), 32}
		want["ICONINFO hbmMask"] = [2]uintptr{unsafe.Offsetof(ii.mask), 16}
	}
	for name, v := range want {
		if v[0] != v[1] {
			t.Errorf("%s is %d, the Windows ABI has %d", name, v[0], v[1])
		}
	}
	if unsafe.Sizeof(ki) > unsafe.Sizeof(in.mi) {
		t.Error("KEYBDINPUT does not fit the INPUT union")
	}
}

// What the injector hands SendInput, read back the way Windows reads it.
func TestInjectorSendsInputStructs(t *testing.T) {
	var got []input
	sendInput = func(in []input) (int, error) {
		got = append(got, in...)
		return len(in), nil
	}
	defer func() { sendInput = refuseInput }()
	desk := screen{w: 2560, h: 1440, vx: -1920, vy: 0, vw: 4480, vh: 1440}
	currentScreen = func() (screen, error) { return desk, nil }
	defer func() { currentScreen = primaryScreen }()

	inj, err := NewInjector(1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	var _ session.Injector = inj
	for _, ev := range []session.InputEvent{
		{Kind: "pointer", Action: "down", Button: "left", X: 960, Y: 540},
		{Kind: "pointer", Action: "scroll", DY: 1},
		{Kind: "key", Text: "é\n"},
	} {
		if err := inj.Inject(ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 6 {
		t.Fatalf("%d entries sent, want 6", len(got))
	}
	down := got[0]
	if down.typ != inputMouse || down.mi.dx != normalize(1280, -1920, 4480) || down.mi.dy != normalize(720, 0, 1440) ||
		down.mi.flags != mouseMove|mouseAbsolute|mouseVirtualDesk|mouseLeftDown || down.mi.mouseData != 0 {
		t.Errorf("press %+v", down)
	}
	if wheel := got[1]; wheel.typ != inputMouse || wheel.mi.flags != mouseWheel || int32(wheel.mi.mouseData) != -120 || wheel.mi.dx != 0 {
		t.Errorf("wheel %+v", wheel)
	}
	keys := make([]keybdInput, 0, 4)
	for _, in := range got[2:6] {
		if in.typ != inputKeyboard {
			t.Fatalf("text entry of type %d", in.typ)
		}
		keys = append(keys, *(*keybdInput)(unsafe.Pointer(&in.mi)))
	}
	want := []keybdInput{
		{scan: 0xe9, flags: keyUnicode}, {scan: 0xe9, flags: keyUnicode | keyUp},
		{vk: vkReturn, scan: keys[2].scan}, {vk: vkReturn, scan: keys[2].scan, flags: keyUp},
	}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("keys %+v\nwant %+v", keys, want)
	}
	if keys[2].scan == 0 {
		t.Error("Enter went without its scan code")
	}

	// Close lets go of the button, then nothing more is sent.
	got = nil
	if err := inj.Close(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].typ != inputMouse || got[0].mi.flags != mouseLeftUp {
		t.Errorf("close sent %+v", got)
	}
	got = nil
	if err := inj.Inject(session.InputEvent{Kind: "pointer", Action: "move"}); err == nil || len(got) != 0 {
		t.Errorf("input after close: %v, %+v", err, got)
	}
	if _, err := NewInjector(0, 0); err == nil {
		t.Error("an injector for no picture")
	}
}

// Programs that read scan codes get those of a keyboard: the arrow's own, with
// the mark that tells it from the number pad's.
func TestNamedKeysHaveTheirScanCodes(t *testing.T) {
	var got []input
	sendInput = func(in []input) (int, error) {
		got = append(got, in...)
		return len(in), nil
	}
	defer func() { sendInput = refuseInput }()
	currentScreen = func() (screen, error) { return screen{w: 1920, h: 1080, vw: 1920, vh: 1080}, nil }
	defer func() { currentScreen = primaryScreen }()
	inj, err := NewInjector(1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]keybdInput{
		"left":        {vk: 0x25, scan: 0x4b, flags: keyExtended},
		"delete":      {vk: 0x2e, scan: 0x53, flags: keyExtended},
		"escape":      {vk: 0x1b, scan: 0x01},
		"f12":         {vk: 0x7b, scan: 0x58},
		"meta":        {vk: 0x5b, scan: 0x5b, flags: keyExtended},
		"printscreen": {vk: 0x2c, scan: 0x37, flags: keyExtended},
	} {
		got = nil
		if err := inj.Inject(session.InputEvent{Kind: "key", Key: name}); err != nil || len(got) != 2 {
			t.Errorf("%s: %v, %d entries", name, err, len(got))
			continue
		}
		if down := *(*keybdInput)(unsafe.Pointer(&got[0].mi)); got[0].typ != inputKeyboard || down != want {
			t.Errorf("%s pressed as %+v, want %+v", name, down, want)
		}
		want.flags |= keyUp
		if up := *(*keybdInput)(unsafe.Pointer(&got[1].mi)); up != want {
			t.Errorf("%s let go as %+v, want %+v", name, up, want)
		}
	}
	got = nil
	if err := inj.Inject(session.InputEvent{Kind: "key", Key: "tab", Mods: session.ModCtrl | session.ModAlt | session.ModShift}); err != nil || len(got) != 8 {
		t.Fatalf("%v, %d entries", err, len(got))
	}
	for i, scan := range []uint16{0x1d, 0x38, 0x2a, 0x0f} {
		if ki := (*keybdInput)(unsafe.Pointer(&got[i].mi)); ki.scan != scan || ki.flags != 0 {
			t.Errorf("entry %d is %+v, want scan code %#x", i, ki, scan)
		}
	}
}

// What Windows says of a sign: the key in the low byte, and in the high one
// whether it takes Shift (1), Ctrl (2) or Alt (4). AltGr is the last two.
func TestSignsFromWindows(t *testing.T) {
	real := vkKeyScan
	defer func() { vkKeyScan = real }()
	for _, k := range []struct {
		says  uint16
		vk    uint16
		shift bool
		ok    bool
	}{
		{0x00bf, 0xbf, false, true},
		{0x0137, '7', true, true}, // the slash of a German keyboard
		{0x06db, 0, false, false}, // its backslash: AltGr
		{0x02bf, 0, false, false},
		{0x08bf, 0, false, false}, // a shift of a Japanese keyboard
		{0xffff, 0, false, false},
	} {
		var asked uint16
		vkKeyScan = func(char uint16, layout uintptr) uint16 { asked = char; return k.says }
		vk, shift, err := layoutSign('/')
		if vk != k.vk || shift != k.shift || (err == nil) != k.ok || err != nil && !errors.Is(err, session.ErrInputRefused) || asked != '/' {
			t.Errorf("%#x: key %#x, Shift %v, %v; asked for %q", k.says, vk, shift, err, rune(asked))
		}
	}
	// Windows itself, which this only reads.
	vkKeyScan = real
	if keyboardLayout() == 0 {
		t.Error("no keyboard layout")
	}
	for sign := range usSigns {
		vk, _, err := layoutSign(sign)
		if err != nil && !errors.Is(err, session.ErrInputRefused) || err == nil && (vk == 0 || scanCode(vk, keyboardLayout()) == 0) {
			t.Errorf("%q: key %#x, %v", sign, vk, err)
		}
	}
}

// The injector asks Windows where a sign is, in the layout of the window that
// will hear it.
func TestInjectorPressesSigns(t *testing.T) {
	var got []input
	sendInput = func(in []input) (int, error) {
		got = append(got, in...)
		return len(in), nil
	}
	defer func() { sendInput = refuseInput }()
	scan, layout := vkKeyScan, keyboardLayout
	defer func() { vkKeyScan, keyboardLayout = scan, layout }()
	own := layout()
	keyboardLayout = func() uintptr { return own }
	vkKeyScan = func(char uint16, layout uintptr) uint16 {
		if char != '/' || layout != own {
			t.Errorf("asked for %q in %#x", rune(char), layout)
		}
		return 0x0137
	}
	inj, err := NewInjector(1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	if err := inj.Inject(session.InputEvent{Kind: "key", Key: "slash", Mods: session.ModCtrl}); err != nil {
		t.Fatal(err)
	}
	var vks []uint16
	for _, in := range got {
		vks = append(vks, (*keybdInput)(unsafe.Pointer(&in.mi)).vk)
	}
	if want := []uint16{0xa2, 0xa0, '7', '7', 0xa0, 0xa2}; !reflect.DeepEqual(vks, want) {
		t.Errorf("sent %#x, want %#x", vks, want)
	}
}

func TestRealDesktopCaptureProducesJPEG(t *testing.T) {
	needRealDesktop(t)
	c, err := NewCapturer()
	if err != nil {
		t.Fatalf("this runner has no usable desktop: no capture: %v", err)
	}
	defer c.Close()
	var _ session.Capturer = c
	var _ session.TuneableCapturer = c
	w, h := c.Geometry()
	if w < 2 || h < 2 || max(w, h) > maxLongSide || w%2 != 0 || h%2 != 0 {
		t.Fatalf("geometry %dx%d", w, h)
	}
	img, changed, err := c.Capture()
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("the first picture is not a change")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != w || cfg.Height != h {
		t.Errorf("picture %dx%d, geometry %dx%d", cfg.Width, cfg.Height, w, h)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != w {
		t.Errorf("decoded width %d", decoded.Bounds().Dx())
	}
	// Unchanged or not, a capture is always a picture.
	again, _, err := c.Capture()
	if err != nil || len(again) == 0 {
		t.Fatalf("second capture: %d bytes, %v", len(again), err)
	}
	// And not a black one: it shows a window.
	parkPointer(t, c)
	waitPattern(t, c, openWindow(t), "capture-jpeg")
	c.SetQuality(5)
	c.SetQuality(500)
	if q := c.quality.Load(); q != 90 {
		t.Errorf("quality %d after asking for 500", q)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	if _, _, err := c.Capture(); err == nil {
		t.Error("capture after close")
	}
}

// Every capture and every capturer gives back the GDI objects it made.
func TestRealDesktopCaptureLeavesNoGDIObjects(t *testing.T) {
	needRealDesktop(t)
	probe, err := NewCapturer()
	if err != nil {
		t.Fatalf("this runner has no usable desktop: no capture: %v", err)
	}
	probe.Close()
	before := gdiObjects()
	for range 5 {
		c, err := NewCapturer()
		if err != nil {
			t.Fatal(err)
		}
		// The count is live: an open capturer holds its DC and bitmap.
		if open := gdiObjects(); open < before+2 {
			t.Fatalf("GDI objects %d with a capturer open, %d before", open, before)
		}
		for range 10 {
			if _, _, err := c.Capture(); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
	}
	if after := gdiObjects(); after != before {
		t.Errorf("GDI objects went from %d to %d", before, after)
	}
}

// The pointer may be hidden while the tests run, so its drawing is tested
// with the stock arrow: GetIconInfo's bitmaps are deleted every time.
func TestDrawCursorLeavesNoGDIObjects(t *testing.T) {
	arrow, _, err := procLoadCursorW.Call(0, idcArrow)
	if arrow == 0 {
		t.Skipf("no arrow cursor: %v", err)
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		t.Skip("no memory DC")
	}
	defer procDeleteDC.Call(dc)
	bitmap, _, _ := procCreateCompatibleBitmap.Call(dc, 64, 64)
	if bitmap == 0 {
		t.Skip("no bitmap")
	}
	defer procDeleteObject.Call(bitmap)
	old, _, _ := procSelectObject.Call(dc, bitmap)
	defer procSelectObject.Call(dc, old)
	before := gdiObjects()
	for range 50 {
		if !drawCursor(dc, arrow, 10, 10) {
			t.Fatal("DrawIconEx failed")
		}
	}
	if after := gdiObjects(); after != before {
		t.Errorf("GDI objects went from %d to %d drawing the pointer", before, after)
	}
}

func TestBoxScaleAverages(t *testing.T) {
	// Four BGRA pixels in a 2x2 block become one RGBA pixel, their mean.
	src := []byte{
		0, 0, 200, 0, 0, 0, 100, 0,
		40, 0, 0, 0, 0, 80, 0, 0,
	}
	dst := make([]byte, 4)
	scaleBGRA(dst, 1, 1, src, 2, 2)
	if want := []byte{75, 20, 10, 255}; !bytes.Equal(dst, want) {
		t.Errorf("got %v, want %v", dst, want)
	}
	// The same size is a straight swizzle.
	dst = make([]byte, 16)
	scaleBGRA(dst, 2, 2, src, 2, 2)
	if want := []byte{200, 0, 0, 255, 100, 0, 0, 255, 0, 0, 40, 255, 0, 80, 0, 255}; !bytes.Equal(dst, want) {
		t.Errorf("got %v, want %v", dst, want)
	}
}

// Monitors above 1920 pixels are scaled at ratios that are not whole
// numbers. A flat colour stays flat, and a left half and a right half
// stay on their sides of the picture's middle.
func TestBoxScaleMonitorSizes(t *testing.T) {
	for _, m := range [][2]int{{2560, 1440}, {3440, 1440}, {1365, 767}, {3840, 2160}, {2736, 1824}, {1080, 2400}} {
		sw, sh := m[0], m[1]
		dw, dh := frameSize(sw, sh)
		src := make([]byte, sw*sh*4)
		for i := 0; i < len(src); i += 4 {
			src[i], src[i+1], src[i+2] = 30, 20, 10 // B, G, R
		}
		dst := make([]byte, dw*dh*4)
		scaleBGRA(dst, dw, dh, src, sw, sh)
		for i := 0; i < len(dst); i += 4 {
			if dst[i] != 10 || dst[i+1] != 20 || dst[i+2] != 30 || dst[i+3] != 255 {
				t.Fatalf("%dx%d to %dx%d: flat colour became %v at pixel %d", sw, sh, dw, dh, dst[i:i+4], i/4)
			}
		}
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				o := (y*sw + x) * 4
				if x < sw/2 {
					src[o], src[o+1], src[o+2] = 0, 0, 255 // red
				} else {
					src[o], src[o+1], src[o+2] = 255, 0, 0 // blue
				}
			}
		}
		scaleBGRA(dst, dw, dh, src, sw, sh)
		for y := 0; y < dh; y++ {
			for x := 0; x < dw; x++ {
				o := (y*dw + x) * 4
				r, b := dst[o], dst[o+2]
				switch {
				case x < dw/2-1 && (r != 255 || b != 0):
					t.Fatalf("%dx%d to %dx%d: (%d,%d) left of the middle is r%d b%d", sw, sh, dw, dh, x, y, r, b)
				case x > dw/2 && (r != 0 || b != 255):
					t.Fatalf("%dx%d to %dx%d: (%d,%d) right of the middle is r%d b%d", sw, sh, dw, dh, x, y, r, b)
				}
			}
		}
	}
}

// What the tests on a real desktop find their window with.
func TestFindPattern(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := range 480 {
		for x := range 640 {
			c := color.RGBA{uint8(x), uint8(y), 90, 255}
			if x >= 101 && x < 301 && y >= 77 && y < 217 {
				c = quarters[(x-101)/100+(y-77)/70*2]
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: defaultQuality}); err != nil {
		t.Fatal(err)
	}
	soft, err := jpeg.Decode(&b)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		img  image.Image
	}{{"sharp", img}, {"JPEG", soft}} {
		if x, y, n := findPattern(c.img, 30); n < 1000 || math.Abs(x-201) > 1.5 || math.Abs(y-147) > 1.5 {
			t.Errorf("%s: the colours meet at (%.1f,%.1f), %d points, want (201,147)", c.name, x, y, n)
		}
	}
	if _, _, n := findPattern(img.SubImage(image.Rect(0, 0, 200, 480)), 30); n != 0 {
		t.Errorf("found at %d points of a picture that shows half of it", n)
	}
}

// Awareness is set once per process; asking again, or after a manifest
// set it, is not an error. After it this process is per-monitor aware.
func TestSetDPIAwareTwice(t *testing.T) {
	SetDPIAware()
	SetDPIAware()
	if a := dpiAwareness(); a != dpiAwarePerMonitor {
		t.Errorf("DPI awareness %d after SetDPIAware, want per monitor (%d)", a, dpiAwarePerMonitor)
	}
	if err := checkDPIAware(); err != nil {
		t.Error(err)
	}
}

// A process left unaware of DPI (by a manifest, or by a window made before
// SetDPIAware) would capture part of a scaled screen and spread clicks over
// all of it. Both constructors refuse it.
func TestDPIUnawareRefused(t *testing.T) {
	dpiAwareness = func() int { return dpiUnaware }
	defer func() { dpiAwareness = threadDPIAwareness }()
	if _, err := NewInjector(1920, 1080); !errors.Is(err, ErrDPIUnaware) {
		t.Errorf("injector in an unaware process: %v", err)
	}
	if c, err := NewCapturer(); !errors.Is(err, ErrDPIUnaware) {
		if c != nil {
			c.Close()
		}
		t.Errorf("capturer in an unaware process: %v", err)
	}
	// System awareness, the fallback before Windows 10 version 1703, is
	// physical pixels on the primary monitor and is accepted.
	dpiAwareness = func() int { return dpiAwareSystem }
	if err := checkDPIAware(); err != nil {
		t.Errorf("system aware: %v", err)
	}
}

var procLoadCursorW = user32.NewProc("LoadCursorW")

const idcArrow = 32512 // IDC_ARROW

func gdiObjects() uint32 {
	r, _, _ := procGetGuiResources.Call(uintptr(windows.CurrentProcess()), 0)
	return uint32(r)
}

func BenchmarkRealDesktopCapture(b *testing.B) {
	needRealDesktop(b)
	c, err := NewCapturer()
	if err != nil {
		b.Fatalf("this runner has no usable desktop: no capture: %v", err)
	}
	defer c.Close()
	s, _ := primaryScreen()
	w, h := c.Geometry()
	b.Logf("monitor %dx%d in %dx%d at (%d,%d), pictures %dx%d", s.w, s.h, s.vw, s.vh, s.vx, s.vy, w, h)
	for b.Loop() {
		if _, _, err := c.Capture(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCheckNoticesAnotherSize(t *testing.T) {
	real := currentScreen
	defer func() { currentScreen = real }()
	c := &Capturer{screenW: 2560, screenH: 1440, frameW: 1920, frameH: 1080}
	if w, h := c.Screen(); w != 2560 || h != 1440 {
		t.Fatalf("screen %dx%d", w, h)
	}
	now, fail := screen{w: 2560, h: 1440}, error(nil)
	currentScreen = func() (screen, error) { return now, fail }
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	now.h = 1600
	if err := c.Check(); !errors.Is(err, ErrScreenChanged) {
		t.Fatalf("another size gives %v", err)
	}
	fail = errors.New("no monitor")
	if err := c.Check(); err != nil {
		t.Fatalf("an unknown size gives %v", err)
	}
}

// Look says what Capture would, and takes no picture: BitBlt panics here.
func TestLookNeedsNoPicture(t *testing.T) {
	real, front := currentScreen, true
	defer func() { currentScreen, inFront = real, OnInputDesktop }()
	now := screen{w: 1920, h: 1080}
	currentScreen = func() (screen, error) { return now, nil }
	inFront = func() bool { return front }
	c := &Capturer{screenW: 1920, screenH: 1080, frameW: 1920, frameH: 1080}
	if err := c.Look(); err != nil {
		t.Fatal(err)
	}
	front = false
	if err := c.Look(); !errors.Is(err, ErrSecureDesktop) {
		t.Fatalf("behind the secure desktop: %v", err)
	}
	front, now.w = true, 1280
	if err := c.Look(); !errors.Is(err, ErrScreenChanged) {
		t.Fatalf("another size gives %v", err)
	}
}
