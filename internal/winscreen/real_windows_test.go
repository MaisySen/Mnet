//go:build windows

package winscreen

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
	"golang.org/x/sys/windows"
)

// The TestRealDesktop tests take over the screen, the mouse and the keyboard
// of the computer they run on: they are for GitHub's disposable Windows
// runner. Each begins with needRealDesktop.

// What TestMain takes away, kept from before. Only needRealDesktop gives the
// capture and the PATH back, and only useRealInput gives SendInput back.
var (
	realSendInput = sendInput
	realBitBlt    = procBitBlt
	realPath      = os.Getenv("PATH")

	noBitBlt = gdi32.NewProc("BitBlt, which a test reached without needRealDesktop,")
)

// realDesktopWanted is the rule: all three variables, with exactly these
// values. runner is what tells GitHub's own machines from a self-hosted one,
// which may be somebody's computer.
func realDesktopWanted(asked, onGitHub, runner string) bool {
	return asked == "1" && onGitHub == "true" && runner == "github-hosted"
}

func needRealDesktop(t testing.TB) {
	t.Helper()
	if !realDesktopWanted(os.Getenv("MNET_REAL_DESKTOP"), os.Getenv("GITHUB_ACTIONS"), os.Getenv("RUNNER_ENVIRONMENT")) {
		t.Skip("uses the real screen, mouse and keyboard: runs only on GitHub's own runners (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted) with MNET_REAL_DESKTOP=1")
	}
	t.Setenv("PATH", realPath)
	procBitBlt = realBitBlt
	t.Cleanup(func() { procBitBlt = noBitBlt })
}

func TestRealDesktopIsOnlyForTheRunner(t *testing.T) {
	for _, c := range []struct {
		asked, onGitHub, runner string
		want                    bool
	}{
		{"1", "true", "github-hosted", true},
		{"", "", "", false}, {"1", "", "", false}, {"", "true", "github-hosted", false}, {"1", "", "github-hosted", false},
		{"0", "true", "github-hosted", false}, {"true", "true", "github-hosted", false}, {" 1", "true", "github-hosted", false},
		{"1", "false", "github-hosted", false}, {"1", "1", "github-hosted", false},
		{"1", "true", "", false}, {"1", "true", "self-hosted", false}, {"1", "true", "true", false}, {"1", "true", "GitHub-hosted", false},
	} {
		if got := realDesktopWanted(c.asked, c.onGitHub, c.runner); got != c.want {
			t.Errorf("MNET_REAL_DESKTOP=%q GITHUB_ACTIONS=%q RUNNER_ENVIRONMENT=%q: %v, want %v", c.asked, c.onGitHub, c.runner, got, c.want)
		}
	}
	// Without it nothing here reaches the screen. Nothing is tried: only that
	// the ways to it are gone.
	if procBitBlt.Find() == nil {
		t.Error("a test can copy the screen without needRealDesktop")
	}
	if path, err := exec.LookPath("ffmpeg"); err == nil {
		t.Errorf("a test can run %s without needRealDesktop", path)
	}
	// And every test that is for the desktop asks first.
	guarded := 0
	for _, name := range []string{"real_windows_test.go", "windows_test.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		guarded += checkGuards(t, file)
	}
	if guarded < 5 {
		t.Errorf("only %d tests found to check", guarded)
	}
}

// checkGuards reports the tests for the real desktop in a file that do not
// begin with needRealDesktop, and counts all of them.
func checkGuards(t *testing.T, file *ast.File) (guarded int) {
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || !strings.HasPrefix(strings.TrimPrefix(strings.TrimPrefix(f.Name.Name, "Test"), "Benchmark"), "RealDesktop") || f.Name.Name == t.Name() {
			continue
		}
		var name string
		if first, ok := f.Body.List[0].(*ast.ExprStmt); ok {
			if call, ok := first.X.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok {
					name = id.Name
				}
			}
		}
		if name != "needRealDesktop" {
			t.Errorf("%s does not begin with needRealDesktop", f.Name.Name)
		}
		guarded++
	}
	return guarded
}

// useRealInput lets the injector reach SendInput until the test ends.
func useRealInput(t *testing.T) {
	needRealDesktop(t)
	sendInput = realSendInput
	t.Cleanup(func() { sendInput = refuseInput })
}

// keepPicture leaves a picture for the workflow to upload, when it asks.
func keepPicture(t *testing.T, name string, jpg []byte) {
	t.Helper()
	dir := os.Getenv("MNET_REAL_DESKTOP_PICTURES")
	if dir == "" || len(jpg) == 0 {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Log("picture not kept:", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name+".jpg"), jpg, 0o600); err != nil {
		t.Log("picture not kept:", err)
		return
	}
	t.Logf("kept the picture %s.jpg", name)
}

func asJPEG(img image.Image) []byte {
	var b bytes.Buffer
	if jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}) != nil {
		return nil
	}
	return b.Bytes()
}

// realCapturer is the capturer of a desktop that can be used, or the end of
// the test.
func realCapturer(t *testing.T) *Capturer {
	t.Helper()
	c, err := NewCapturer()
	if err != nil {
		t.Fatalf("this runner has no usable desktop: no capture: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	s, err := primaryScreen()
	if err != nil {
		t.Fatalf("this runner has no usable desktop: %v", err)
	}
	w, h := c.Geometry()
	t.Logf("monitor %dx%d in a desktop of %dx%d at (%d,%d), pictures %dx%d, buttons swapped: %v, DPI awareness %d",
		s.w, s.h, s.vw, s.vh, s.vx, s.vy, w, h, s.swap, dpiAwareness())
	return c
}

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procUnregisterClassW = user32.NewProc("UnregisterClassW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procClientToScreen   = user32.NewProc("ClientToScreen")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procFillRect         = user32.NewProc("FillRect")

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procPostThreadMessageW  = user32.NewProc("PostThreadMessageW")

	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmQuit        = 0x0012
	wmEraseBkgnd  = 0x0014
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmChar        = 0x0102
	wmSysKeyDown  = 0x0104 // a key with Alt, Alt itself, and F10
	wmSysKeyUp    = 0x0105
	wmSysChar     = 0x0106
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201 // then up and double, and the same for the others
	wmMButtonDbl  = 0x0209
	wmMouseWheel  = 0x020a
	wmMouseHWheel = 0x020e

	csDblClks      = 0x0008
	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080

	vkLButton = 0x01
	vkRButton = 0x02
	vkMButton = 0x04
	vkPacket  = 0xe7 // a character without a key

	windowW, windowH = 480, 360
)

type windowClass struct {
	size, style             uint32
	proc                    uintptr
	classExtra, windowExtra int32
	instance, icon, cursor  uintptr
	background, menu        uintptr
	className               *uint16
	iconSmall               uintptr
}

type windowMessage struct {
	window         uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type pixel struct{ x, y int32 }

// quarters are the window's colours: top left, top right, bottom left and
// bottom right. No two channels could change places unseen, and no two
// quarters.
var quarters = [4]color.RGBA{{220, 30, 30, 255}, {30, 180, 60, 255}, {40, 60, 210, 255}, {230, 200, 40, 255}}

// heard is one thing the window was told. n is a move's buttons, the
// modifiers down with a button (Shift 4, Ctrl 8), a wheel's delta, a virtual
// key or a UTF-16 unit; x and y are in the client area.
type heard struct {
	class, what string
	x, y, n     int
}

func (e heard) String() string {
	switch e.class {
	case "key", "char":
		return fmt.Sprintf("%s %#x", e.what, e.n)
	case "button":
		return fmt.Sprintf("%s (%d,%d) with %#x", e.what, e.x, e.y, e.n)
	}
	return fmt.Sprintf("%s (%d,%d) %d", e.what, e.x, e.y, e.n)
}

// keyMessage is a key as Windows tells of it: more than heard keeps.
type keyMessage struct {
	vk, scan int
	extended bool // not the number pad's
	up       bool
	repeated bool // a press of a key that was down already
	sys      bool // WM_SYSKEYDOWN or WM_SYSKEYUP
}

func (k keyMessage) String() string {
	s := fmt.Sprintf("%#x/%#x", k.vk, k.scan)
	for _, f := range []struct {
		is   bool
		name string
	}{{k.extended, " extended"}, {!k.up, " down"}, {k.up, " up"}, {k.repeated, " repeated"}, {k.sys, " (sys)"}} {
		if f.is {
			s += f.name
		}
	}
	return s
}

// keyLog is the keys one listener was told of since the last clear.
type keyLog struct {
	mu   sync.Mutex
	keys []keyMessage
}

func (l *keyLog) add(k keyMessage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keys = append(l.keys, k)
}

func (l *keyLog) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keys = nil
}

func (l *keyLog) all() []keyMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.keys)
}

// expect waits until exactly want was told, in that order, and returns it with
// sys as it came: Windows' rules for that are not the injector's business.
func (l *keyLog) expect(t *testing.T, what string, want ...keyMessage) []keyMessage {
	t.Helper()
	same := func(got, want keyMessage) bool {
		got.sys, want.sys = false, false
		return got == want
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !slices.EqualFunc(l.all(), want, same) {
			continue
		}
		time.Sleep(50 * time.Millisecond) // for what should not come
		if got := l.all(); slices.EqualFunc(got, want, same) {
			t.Logf("%s: %v", what, got)
			return got
		}
	}
	t.Fatalf("%s:\nexpected %v\nheard    %v\nin front is %s", what, want, l.all(), describe(windows.GetForegroundWindow()))
	return nil
}

// testWindow is a window on top of all others that shows quarters and keeps
// what it is told.
type testWindow struct {
	keys keyLog

	handle uintptr
	x, y   int // the client area's corner on the screen
	w, h   int

	mu     sync.Mutex
	events []heard
}

func (w *testWindow) hear(e heard) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, e)
}

// proc is the window procedure, on the window's own thread.
func (w *testWindow) proc(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	x, y := int(int16(lParam)), int(int16(lParam>>16))
	switch message {
	case wmKeyDown, wmKeyUp, wmSysKeyDown, wmSysKeyUp:
		up := message == wmKeyUp || message == wmSysKeyUp
		w.keys.add(keyMessage{
			vk: int(wParam), scan: int(lParam >> 16 & 0xff), extended: lParam&(1<<24) != 0,
			up: up, repeated: !up && lParam&(1<<30) != 0, sys: message >= wmSysKeyDown,
		})
	}
	switch {
	case message == wmSysKeyDown, message == wmSysKeyUp, message == wmSysChar:
		return 0 // Windows would look for a menu, and take the next keys for it
	case message == wmEraseBkgnd:
		w.paint(window, wParam)
		return 1
	case message == wmClose:
		procDestroyWindow.Call(window)
		return 0
	case message == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case message == wmMouseMove:
		w.hear(heard{"move", "move", x, y, int(wParam & 0x13)}) // left 1, right 2, middle 16
	case message >= wmLButtonDown && message <= wmMButtonDbl:
		n := int(message - wmLButtonDown)
		w.hear(heard{"button", [...]string{"left", "right", "middle"}[n/3] + [...]string{" down", " up", " double"}[n%3], x, y, int(wParam & 0x0c)})
	case message == wmMouseWheel, message == wmMouseHWheel:
		var corner pixel // these say where on the screen
		procClientToScreen.Call(window, uintptr(unsafe.Pointer(&corner)))
		what := "wheel"
		if message == wmMouseHWheel {
			what = "tilt"
		}
		w.hear(heard{"wheel", what, x - int(corner.x), y - int(corner.y), int(int16(wParam >> 16))})
		return 0
	case message == wmKeyDown:
		w.hear(heard{class: "key", what: "key down", n: int(wParam)})
	case message == wmKeyUp:
		w.hear(heard{class: "key", what: "key up", n: int(wParam)})
	case message == wmChar:
		w.hear(heard{class: "char", what: "char", n: int(wParam)})
	}
	r, _, _ := procDefWindowProcW.Call(window, uintptr(message), wParam, lParam)
	return r
}

func (w *testWindow) paint(window, dc uintptr) {
	var r windows.Rect
	procGetClientRect.Call(window, uintptr(unsafe.Pointer(&r)))
	mx, my := r.Right/2, r.Bottom/2
	for i, q := range [4]windows.Rect{{Right: mx, Bottom: my}, {Left: mx, Right: r.Right, Bottom: my}, {Top: my, Right: mx, Bottom: r.Bottom}, {Left: mx, Top: my, Right: r.Right, Bottom: r.Bottom}} {
		c := quarters[i]
		brush, _, _ := procCreateSolidBrush.Call(uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&q)), brush)
		procDeleteObject.Call(brush)
	}
}

// openWindow makes the window on a thread of its own and takes it away when
// the test ends.
func openWindow(t *testing.T) *testWindow {
	t.Helper()
	sw, sh := metric(smCXScreen), metric(smCYScreen)
	if sw < windowW+40 || sh < windowH+40 {
		t.Fatalf("this runner has no usable desktop: a monitor of %dx%d has no room for a window of %dx%d", sw, sh, windowW, windowH)
	}
	w := &testWindow{}
	made, gone := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(gone)
		// A window belongs to the thread that made it, which ends with it.
		runtime.LockOSThread()
		name := windows.StringToUTF16Ptr(fmt.Sprintf("MnetRealDesktopTest%d", windows.GetCurrentThreadId()))
		instance, _, _ := procGetModuleHandleW.Call(0)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		class := windowClass{style: csDblClks, proc: windows.NewCallback(w.proc), instance: instance, cursor: arrow, className: name}
		class.size = uint32(unsafe.Sizeof(class))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); r == 0 {
			made <- fmt.Errorf("RegisterClassEx: %w", err)
			return
		}
		defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(name)), instance)
		window, _, err := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
			wsPopup|wsVisible, uintptr((sw-windowW)/2), uintptr((sh-windowH)/3), windowW, windowH, 0, 0, instance, 0)
		if window == 0 {
			made <- fmt.Errorf("CreateWindowEx: %w", err)
			return
		}
		w.handle = window
		made <- nil
		var m windowMessage
		for {
			// 0 is WM_QUIT and -1 a failure.
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	if err := <-made; err != nil {
		t.Fatalf("this runner has no usable desktop: no window: %v", err)
	}
	t.Cleanup(func() {
		procPostMessageW.Call(w.handle, wmClose, 0, 0)
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			t.Error("the test's window does not close")
		}
	})
	// Where it really is, not where it was asked to be.
	var r windows.Rect
	var corner pixel
	procGetClientRect.Call(w.handle, uintptr(unsafe.Pointer(&r)))
	procClientToScreen.Call(w.handle, uintptr(unsafe.Pointer(&corner)))
	w.x, w.y, w.w, w.h = int(corner.x), int(corner.y), int(r.Right), int(r.Bottom)
	t.Logf("the test's window: client area %dx%d at (%d,%d) of the screen", w.w, w.h, w.x, w.y)
	if w.w != windowW || w.h != windowH {
		t.Fatalf("asked for a client area of %dx%d", windowW, windowH)
	}
	return w
}

// describe names a window for a message about a test that went wrong.
func describe(window windows.HWND) string {
	if window == 0 {
		return "no window"
	}
	var class [64]uint16
	_, _ = windows.GetClassName(window, &class[0], int32(len(class)))
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(window, &pid)
	var r windows.Rect
	procGetWindowRect.Call(uintptr(window), uintptr(unsafe.Pointer(&r)))
	return fmt.Sprintf("window %#x of class %q, process %d (this one is %d), at %+v", window, windows.UTF16ToString(class[:]), pid, os.Getpid(), r)
}

func cursorPos() pixel {
	var p pixel
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

// closeTo reports whether a pixel is a quarter's colour, give or take off in
// each channel.
func closeTo(c color.Color, want color.RGBA, off int) bool {
	r, g, b, _ := c.RGBA()
	for _, d := range [3]int{int(r>>8) - int(want.R), int(g>>8) - int(want.G), int(b>>8) - int(want.B)} {
		if d < -off || d > off {
			return false
		}
	}
	return true
}

// findPattern looks through a whole picture for the point where the quarters
// meet: the middle of the points that have each colour reach pixels away on
// its own side. n is how many there are, (2*reach)^2 for a sharp picture.
func findPattern(img image.Image, off int) (x, y float64, n int) {
	const reach = 20
	b := img.Bounds()
	var sx, sy int
	for py := b.Min.Y + reach; py < b.Max.Y-reach; py++ {
		for px := b.Min.X + reach; px < b.Max.X-reach; px++ {
			if closeTo(img.At(px-reach, py-reach), quarters[0], off) && closeTo(img.At(px+reach, py-reach), quarters[1], off) &&
				closeTo(img.At(px-reach, py+reach), quarters[2], off) && closeTo(img.At(px+reach, py+reach), quarters[3], off) {
				sx, sy, n = sx+px, sy+py, n+1
			}
		}
	}
	if n == 0 {
		return 0, 0, 0
	}
	return float64(sx) / float64(n), float64(sy) / float64(n), n
}

// checkPattern reports what is wrong with the window's place and colours in a
// picture of the monitor, "" for nothing, and logs what it saw.
func checkPattern(t *testing.T, img image.Image, w *testWindow, off int) string {
	t.Helper()
	b := img.Bounds()
	scaleX, scaleY := float64(b.Dx())/float64(metric(smCXScreen)), float64(b.Dy())/float64(metric(smCYScreen))
	wantX, wantY := float64(w.x+w.w/2)*scaleX, float64(w.y+w.h/2)*scaleY
	x, y, n := findPattern(img, off)
	if n == 0 {
		return fmt.Sprintf("the four colours meet nowhere in the %dx%d picture, expected at (%.1f,%.1f), where the pixel is %v", b.Dx(), b.Dy(), wantX, wantY, img.At(int(wantX), int(wantY)))
	}
	t.Logf("the four colours meet at (%.1f,%.1f) of the %dx%d picture, expected (%.1f,%.1f)", x, y, b.Dx(), b.Dy(), wantX, wantY)
	if math.Abs(x-wantX) > 1.5 || math.Abs(y-wantY) > 1.5 {
		return "the window is at the wrong pixels"
	}
	// The outer corners too, so that the size is right and not only the middle.
	// Compression bleeds what is around the window into its edge, so more is
	// let through there.
	const inset = 10
	for i, want := range quarters {
		cx, cy := w.x+inset, w.y+inset
		if i%2 == 1 {
			cx = w.x + w.w - 1 - inset
		}
		if i/2 == 1 {
			cy = w.y + w.h - 1 - inset
		}
		px, py := int(float64(cx)*scaleX), int(float64(cy)*scaleY)
		got := img.At(px, py)
		r, g, bl, _ := got.RGBA()
		t.Logf("corner %d at (%d,%d): expected %d,%d,%d, seen %d,%d,%d", i, px, py, want.R, want.G, want.B, r>>8, g>>8, bl>>8)
		if !closeTo(got, want, off+20) {
			return fmt.Sprintf("the window's corner %d has the wrong colour", i)
		}
	}
	return ""
}

// waitPattern takes pictures until one shows the window, for the desktop
// needs a moment to draw it.
func waitPattern(t *testing.T, c *Capturer, w *testWindow, name string) {
	t.Helper()
	var last []byte
	var why string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		jpg, _, err := c.Capture()
		if err != nil {
			t.Fatalf("capture: %v", err)
		}
		img, err := jpeg.Decode(bytes.NewReader(jpg))
		if err != nil {
			t.Fatalf("the picture is no JPEG: %v", err)
		}
		last = jpg
		if why = checkPattern(t, img, w, 30); why == "" {
			keepPicture(t, name, jpg)
			return
		}
	}
	keepPicture(t, name, last)
	t.Fatalf("%s; in front is %s", why, describe(windows.GetForegroundWindow()))
}

// parkPointer puts the pointer, which pictures show, away from the window.
func parkPointer(t *testing.T, c *Capturer) {
	t.Helper()
	useRealInput(t)
	inj, err := NewInjector(c.Geometry())
	if err != nil {
		t.Fatal(err)
	}
	defer inj.Close()
	if err := inj.Inject(session.InputEvent{Kind: "pointer", Action: "move"}); err != nil {
		t.Fatalf("the pointer cannot be moved: %v", err)
	}
}

func TestRealDesktopCaptureShowsAWindowAtItsPixels(t *testing.T) {
	needRealDesktop(t)
	c := realCapturer(t)
	parkPointer(t, c)
	waitPattern(t, c, openWindow(t), "capture-gdi")
}

// decodeUnits is the last picture that ffmpeg makes of H.264 units.
func decodeUnits(t *testing.T, units []byte, w, h int) (image.Image, error) {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "h264", "-i", "-", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "rgba", "-")
	cmd.Stdin = bytes.NewReader(units)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	size := w * h * 4
	if out.Len() == 0 || out.Len()%size != 0 {
		return nil, fmt.Errorf("ffmpeg made %d bytes, no whole pictures of %dx%d: %s", out.Len(), w, h, strings.TrimSpace(errOut.String()))
	}
	t.Logf("ffmpeg decoded %d pictures of %dx%d from %d bytes", out.Len()/size, w, h, len(units))
	return &image.RGBA{Pix: out.Bytes()[out.Len()-size:], Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
}

func TestRealDesktopVideoBeginsWithAKeyThatShowsTheScreen(t *testing.T) {
	needRealDesktop(t)
	if path, err := exec.LookPath("ffmpeg"); err != nil {
		t.Fatalf("this runner has no ffmpeg, which the workflow installs: %v", err)
	} else {
		t.Log("ffmpeg is", path)
	}
	c := realCapturer(t)
	parkPointer(t, c)
	win := openWindow(t)
	waitPattern(t, c, win, "video-gdi-before")

	sw, sh := c.Screen()
	from := time.Now()
	src, err := ffvideo.NewContext(context.Background(), ffvideo.Options{Platform: "windows", ScreenW: sw, ScreenH: sh})
	if err != nil {
		t.Fatalf("no encoder opened: %v", err)
	}
	t.Logf("encoder %s, chosen in %v", src.Encoder(), time.Since(from))
	from = time.Now()
	w, h, err := src.StartVideo("h264", 4_000_000)
	if err != nil {
		t.Fatalf("video did not start: %v", err)
	}
	defer src.StopVideo()
	t.Logf("capture %s with encoder %s: %dx%d from a screen of %dx%d, first unit after %v", src.Capture(), src.Encoder(), w, h, sw, sh, time.Since(from))
	if pw, ph := c.Geometry(); w != pw || h != ph {
		t.Errorf("the video is %dx%d and the pictures %dx%d: one injector cannot serve both", w, h, pw, ph)
	}

	var units, first []byte
	n := 0
	for deadline := time.Now().Add(10 * time.Second); n < 10 && time.Now().Before(deadline); {
		u, err := src.NextVideo(500 * time.Millisecond)
		if err != nil {
			t.Fatalf("the video ended after %d units: %v", n, err)
		}
		if len(u.Data) == 0 {
			continue
		}
		if n == 0 {
			t.Logf("the first unit: %d bytes, key %v", len(u.Data), u.Key)
			if !u.Key {
				t.Error("the first unit is no key")
			}
			first = bytes.Clone(u.Data)
		}
		units = append(units, u.Data...)
		n++
	}
	if n < 10 {
		t.Errorf("only %d units in 10 s", n)
	}
	if n == 0 {
		return
	}
	img, err := decodeUnits(t, first, w, h)
	if err != nil {
		t.Fatalf("the first unit alone does not decode: %v", err)
	}
	keepPicture(t, "video-first-unit", asJPEG(img))
	if why := checkPattern(t, img, win, 45); why != "" {
		t.Errorf("the first unit: %s", why)
	}
	// Later pictures as well, which say more should the first be wrong.
	if img, err = decodeUnits(t, units, w, h); err != nil {
		t.Fatalf("the first %d units do not decode: %v", n, err)
	}
	keepPicture(t, "video-later-unit", asJPEG(img))
	if why := checkPattern(t, img, win, 45); why != "" {
		t.Errorf("unit %d: %s", n, why)
	}
}

// hand drives the injector over the window.
type hand struct {
	t    *testing.T
	inj  *Injector
	win  *testWindow
	w, h int // the picture
	off  int // how far a place may be off, for a picture smaller than the screen
	mark int // the events heard before the step under way
}

// at is the picture's pixel for one of the client area.
func (h *hand) at(x, y int) (int, int) {
	return (h.win.x + x) * h.w / metric(smCXScreen), (h.win.y + y) * h.h / metric(smCYScreen)
}

func (h *hand) pointer(action, button string, x, y int) session.InputEvent {
	fx, fy := h.at(x, y)
	return session.InputEvent{Kind: "pointer", Action: action, Button: button, X: fx, Y: fy}
}

// begin starts a step: expect looks at what was heard since.
func (h *hand) begin() {
	h.win.mu.Lock()
	defer h.win.mu.Unlock()
	h.mark = len(h.win.events)
}

func (h *hand) inject(evs ...session.InputEvent) {
	h.t.Helper()
	for _, ev := range evs {
		if err := h.inj.Inject(ev); err != nil {
			h.t.Fatalf("inject %+v: %v", ev, err)
		}
	}
}

func (h *hand) heard() []heard {
	h.win.mu.Lock()
	defer h.win.mu.Unlock()
	return append([]heard(nil), h.win.events[h.mark:]...)
}

// expect waits until the window has heard want, and nothing else of the
// classes in it. Of moves only the last counts: Windows leaves out others.
func (h *hand) expect(what string, want ...heard) {
	h.t.Helper()
	classes := map[string]bool{}
	for _, e := range want {
		classes[e.class] = true
	}
	near := func(a, b int) bool { return a-b <= h.off && b-a <= h.off }
	matches := func() bool {
		var got []heard
		for _, e := range h.heard() {
			if classes[e.class] {
				if last := len(got) - 1; e.class == "move" && last >= 0 && got[last].class == "move" {
					got[last] = e
					continue
				}
				got = append(got, e)
			}
		}
		if len(got) != len(want) {
			return false
		}
		for i, e := range got {
			if e.what != want[i].what || e.n != want[i].n || !near(e.x, want[i].x) || !near(e.y, want[i].y) {
				return false
			}
		}
		return true
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !matches() {
			continue
		}
		time.Sleep(100 * time.Millisecond) // for what should not come
		if matches() {
			h.t.Logf("%s: heard %v", what, want)
			return
		}
	}
	h.t.Fatalf("%s:\nexpected %v\nheard    %v\nthe pointer is at %+v and the window at (%d,%d); in front is %s",
		what, want, h.heard(), cursorPos(), h.win.x, h.win.y, describe(windows.GetForegroundWindow()))
}

// keysDown are the virtual keys that are down now, the mouse's buttons
// included.
func keysDown() []int {
	var down []int
	for vk := 1; vk < 255; vk++ {
		if r, _, _ := procGetAsyncKeyState.Call(uintptr(vk)); r&0x8000 != 0 {
			down = append(down, vk)
		}
	}
	return down
}

// waitKeys waits until exactly the keys want are down.
func waitKeys(t *testing.T, what string, want ...int) {
	t.Helper()
	var down []int
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if down = keysDown(); fmt.Sprint(down) == fmt.Sprint(want) {
			t.Logf("%s: virtual keys down %#x", what, down)
			return
		}
	}
	t.Errorf("%s: virtual keys down %#x, expected %#x", what, down, want)
}

func TestRealDesktopInputReachesAWindow(t *testing.T) {
	needRealDesktop(t)
	useRealInput(t)
	c := realCapturer(t)
	if down := keysDown(); len(down) != 0 {
		t.Fatalf("virtual keys %#x are down before the test", down)
	}
	win := openWindow(t)
	inj, err := NewInjector(c.Geometry())
	if err != nil {
		t.Fatal(err)
	}
	defer inj.Close()
	h := &hand{t: t, inj: inj, win: win}
	h.w, h.h = c.Geometry()
	sw, sh := c.Screen()
	if h.w != sw || h.h != sh {
		h.off = sw/h.w + 2
	}
	t.Logf("a place may be off by %d pixels", h.off)
	button := func(what string, x, y int) heard { return heard{"button", what, x, y, 0} }

	// The whole monitor can be reached, to its last pixel.
	for _, p := range [][2]int{{h.w - 1, h.h - 1}, {0, 0}, {h.w / 2, h.h / 2}} {
		h.inject(session.InputEvent{Kind: "pointer", Action: "move", X: p[0], Y: p[1]})
		at := cursorPos()
		t.Logf("a move to (%d,%d) of the picture put the pointer at (%d,%d)", p[0], p[1], at.x, at.y)
		if dx, dy := int(at.x)-p[0]*sw/h.w, int(at.y)-p[1]*sh/h.h; dx < -h.off || dx > h.off || dy < -h.off || dy > h.off {
			t.Errorf("the pointer is off by (%d,%d)", dx, dy)
		}
	}

	for _, p := range [][2]int{{0, 0}, {windowW - 1, windowH - 1}, {37, 211}} {
		h.begin()
		h.inject(h.pointer("move", "", p[0], p[1]))
		if h.off == 0 || p[0] == 37 { // the outermost pixel may be missed in a smaller picture
			h.expect("move", heard{"move", "move", p[0], p[1], 0})
		}
	}

	// The first press also brings the window to the front, for the keyboard.
	physical := map[string]int{"left": vkLButton, "right": vkRButton, "middle": vkMButton}
	if metric(smSwapButton) != 0 {
		physical["left"], physical["right"] = vkRButton, vkLButton
	}
	for i, name := range []string{"left", "right", "middle"} {
		x, y := 60+90*i, 50+40*i
		h.begin()
		h.inject(h.pointer("down", name, x, y))
		h.expect(name+" press", button(name+" down", x, y))
		waitKeys(t, name+" pressed", physical[name])
		h.begin()
		h.inject(h.pointer("up", name, x+7, y+5))
		h.expect(name+" release", button(name+" up", x+7, y+5))
		waitKeys(t, name+" released")
	}
	for deadline := time.Now().Add(2 * time.Second); windows.GetForegroundWindow() != windows.HWND(win.handle); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("a click did not bring the window to the front: %s is", describe(windows.GetForegroundWindow()))
		}
	}

	h.inject(h.pointer("move", "", 200, 150))
	for _, s := range []struct {
		name string
		ev   session.InputEvent
		what string
		n    int
	}{
		{"wheel up a notch", session.InputEvent{DY: -1}, "wheel", 120},
		{"wheel down two notches", session.InputEvent{DY: 2}, "wheel", -240},
		{"wheel down a quarter of a notch", session.InputEvent{DY: 30, Fine: true}, "wheel", -30},
		{"wheel to the right", session.InputEvent{DX: 1}, "tilt", 120},
	} {
		s.ev.Kind, s.ev.Action = "pointer", "scroll"
		h.begin()
		h.inject(s.ev)
		h.expect(s.name, heard{"wheel", s.what, 200, 150, s.n})
	}

	h.begin()
	h.inject(h.pointer("down", "left", 100, 200))
	h.expect("drag: press", button("left down", 100, 200))
	h.begin()
	h.inject(h.pointer("move", "left", 140, 220), h.pointer("move", "left", 250, 260))
	h.expect("drag: moves with the button down", heard{"move", "move", 250, 260, 1})
	h.begin()
	h.inject(h.pointer("up", "left", 300, 280))
	h.expect("drag: release", button("left up", 300, 280))

	// An accent, a CJK character, and an emoji of two UTF-16 units.
	const text = "a\u00e9\u6f22\U0001f600"
	var chars []heard
	for _, u := range utf16.Encode([]rune(text)) {
		chars = append(chars, heard{class: "char", what: "char", n: int(u)})
	}
	h.begin()
	h.inject(session.InputEvent{Kind: "key", Text: text})
	h.expect("text", chars...)
	for _, k := range []struct {
		name string
		vk   int
	}{{"enter", vkReturn}, {"backspace", vkBack}} {
		h.begin()
		h.inject(session.InputEvent{Kind: "key", Key: k.name})
		// Both make the character of the same number.
		h.expect(k.name, heard{class: "key", what: "key down", n: k.vk}, heard{class: "char", what: "char", n: k.vk}, heard{class: "key", what: "key up", n: k.vk})
	}
	waitKeys(t, "after typing")

	t.Run("a phone's fingers", func(t *testing.T) {
		h.t = t
		h.fingers()
	})
	h.t = t

	h.begin()
	h.inject(h.pointer("down", "left", 330, 90), session.InputEvent{Kind: "key", Action: "down", Key: "enter"}, session.InputEvent{Kind: "key", Action: "down", Text: "x"})
	h.expect("held", button("left down", 330, 90),
		heard{class: "key", what: "key down", n: vkReturn}, heard{class: "key", what: "key down", n: vkPacket})
	if down := keysDown(); !slices.Contains(down, physical["left"]) || !slices.Contains(down, vkReturn) {
		t.Errorf("virtual keys down %#x while the button and Enter are held", down)
	}
	h.begin()
	if err := inj.ReleaseAll(); err != nil {
		t.Fatalf("ReleaseAll: %v", err)
	}
	h.expect("let go of everything", heard{class: "key", what: "key up", n: vkReturn}, heard{class: "key", what: "key up", n: vkPacket}, button("left up", 330, 90))
	waitKeys(t, "after ReleaseAll")
	if err := inj.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	waitKeys(t, "at the end")
}

// fingers does what the host does with a phone's touches, and looks at what
// the window makes of them.
func (h *hand) fingers() {
	r := fingers.New(h.w, h.h, h.inj.ScrollsFine())
	now := time.Duration(0)
	wheel := 0 // what the injector is asked to turn, in Windows' direction
	touch := func(id int, action string, x, y int) {
		h.t.Helper()
		ev := h.pointer(action, "left", x, y)
		ev.ID, ev.FW, ev.FH = id, h.w, h.h
		out, letGo := r.Take(ev, now)
		if letGo {
			h.t.Fatalf("finger %d %s at (%d,%d) lets go of everything", id, action, x, y)
		}
		for _, ev := range out {
			wheel -= ev.DY
		}
		h.inject(out...)
	}
	button := func(what string, x, y int) heard { return heard{"button", what, x, y, 0} }

	// The second tap is close to the first and not on it: on a desktop that
	// is a double click all the same.
	h.begin()
	touch(1, "down", 60, 300)
	now += 60 * time.Millisecond
	touch(1, "up", 61, 300)
	now += 120 * time.Millisecond
	touch(2, "down", 64, 303)
	now += 60 * time.Millisecond
	touch(2, "up", 64, 303)
	h.expect("two taps", button("left down", 60, 300), button("left up", 60, 300), button("left double", 60, 300), button("left up", 60, 300))

	now += 5 * time.Second
	h.begin()
	touch(3, "down", 400, 300)
	now += fingers.Hold + 100*time.Millisecond
	touch(3, "up", 400, 300)
	h.expect("a long press", button("right down", 400, 300), button("right up", 400, 300))

	// Two fingers down the window: the content follows, so the wheel turns up.
	now += 5 * time.Second
	h.begin()
	touch(4, "down", 200, 100)
	touch(5, "down", 280, 100)
	for i := 1; i <= 5; i++ {
		now += 20 * time.Millisecond
		touch(4, "move", 200, 100+20*i)
		touch(5, "move", 280, 100+20*i)
	}
	touch(4, "up", 200, 200)
	touch(5, "up", 280, 200)
	turned := 0
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && turned != wheel; time.Sleep(20 * time.Millisecond) {
		turned = 0
		for _, e := range h.heard() {
			if e.what == "wheel" {
				turned += e.n
			}
		}
	}
	h.t.Logf("two fingers 100 pixels down: the wheel turned %d of %d", turned, wheel)
	if wheel <= 0 || turned != wheel {
		h.t.Errorf("two fingers: expected the wheel to turn %d, more than 0, heard %v", wheel, h.heard())
	}
}

// keyboardWatch hears every key that enters Windows, before any window or the
// desktop itself does, and keeps some from going further.
type keyboardWatch struct {
	keys keyLog
}

// watchKeyboard listens until the test ends. The virtual keys of kept go no
// further than here.
func watchKeyboard(t *testing.T, kept ...int) *keyboardWatch {
	t.Helper()
	needRealDesktop(t)
	// KBDLLHOOKSTRUCT
	type lowKey struct {
		vk, scan, flags, time uint32
		extra                 uintptr
	}
	const (
		keyboardLL = 13 // WH_KEYBOARD_LL
		extended   = 0x01
		up         = 0x80
	)
	w := &keyboardWatch{}
	hooked, gone := make(chan error, 1), make(chan struct{})
	var thread uint32
	go func() {
		defer close(gone)
		// Windows calls the hook on the thread that set it, while that waits
		// for messages.
		runtime.LockOSThread()
		thread = windows.GetCurrentThreadId()
		instance, _, _ := procGetModuleHandleW.Call(0)
		hook, _, err := procSetWindowsHookExW.Call(keyboardLL, windows.NewCallback(func(code, message uintptr, k *lowKey) uintptr {
			if int32(code) >= 0 {
				w.keys.add(keyMessage{vk: int(k.vk), scan: int(k.scan), extended: k.flags&extended != 0, up: k.flags&up != 0})
				if slices.Contains(kept, int(k.vk)) {
					return 1
				}
			}
			r, _, _ := procCallNextHookEx.Call(0, code, message, uintptr(unsafe.Pointer(k)))
			return r
		}), instance, 0)
		if hook == 0 {
			hooked <- err
			return
		}
		defer procUnhookWindowsHookEx.Call(hook)
		hooked <- nil
		var m windowMessage
		for {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
		}
	}()
	if err := <-hooked; err != nil {
		t.Fatalf("this runner does not let a test listen to its keyboard: %v", err)
	}
	t.Cleanup(func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			procPostThreadMessageW.Call(uintptr(thread), wmQuit, 0, 0)
			select {
			case <-gone:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		t.Error("the keyboard is still listened to")
	})
	return w
}

// Every key by its name, and shortcuts, as a program sees them. The scan codes
// and the extended mark are those of a PC keyboard with the US layout, which
// the runner has: without the mark an arrow is the number pad's.
func TestRealDesktopKeysAndShortcutsReachAWindow(t *testing.T) {
	needRealDesktop(t)
	useRealInput(t)
	c := realCapturer(t)
	if down := keysDown(); len(down) != 0 {
		t.Fatalf("virtual keys %#x are down before the test", down)
	}
	win := openWindow(t)
	inj, err := NewInjector(c.Geometry())
	if err != nil {
		t.Fatal(err)
	}
	defer inj.Close()
	h := &hand{t: t, inj: inj, win: win}
	h.w, h.h = c.Geometry()
	if sw, sh := c.Screen(); h.w != sw || h.h != sh {
		h.off = sw/h.w + 2
	}
	h.inject(h.pointer("click", "left", 60, 50))
	for deadline := time.Now().Add(2 * time.Second); windows.GetForegroundWindow() != windows.HWND(win.handle); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("a click did not bring the window to the front: %s is", describe(windows.GetForegroundWindow()))
		}
	}
	waitKeys(t, "after the click")

	// The desktop answers these two with the Start menu and, on some versions,
	// with the snipping tool. Both cover the screen, open when they are ready
	// and cannot be closed for certain, so the later tests would run into them.
	// The two are therefore seen as they enter Windows, and stopped there: that
	// the Start menu opens is not tested. The window hears nothing of them.
	stopped := map[string]bool{"meta": true, "printscreen": true}
	system := watchKeyboard(t, vkLWin, vkSnapshot)

	press := func(vk, scan int, extended bool) keyMessage {
		return keyMessage{vk: vk, scan: scan, extended: extended}
	}
	lift := func(k keyMessage) keyMessage { k.up, k.repeated = true, false; return k }
	begin := func() { win.keys.clear(); system.keys.clear() }

	named := map[string]keyMessage{
		"enter": press(0x0d, 0x1c, false), "backspace": press(0x08, 0x0e, false),
		"tab": press(0x09, 0x0f, false), "escape": press(0x1b, 0x01, false),
		"insert": press(0x2d, 0x52, true), "delete": press(0x2e, 0x53, true),
		"home": press(0x24, 0x47, true), "end": press(0x23, 0x4f, true),
		"pageup": press(0x21, 0x49, true), "pagedown": press(0x22, 0x51, true),
		"up": press(0x26, 0x48, true), "down": press(0x28, 0x50, true),
		"left": press(0x25, 0x4b, true), "right": press(0x27, 0x4d, true),
		"f1": press(0x70, 0x3b, false), "f2": press(0x71, 0x3c, false), "f3": press(0x72, 0x3d, false),
		"f4": press(0x73, 0x3e, false), "f5": press(0x74, 0x3f, false), "f6": press(0x75, 0x40, false),
		"f7": press(0x76, 0x41, false), "f8": press(0x77, 0x42, false), "f9": press(0x78, 0x43, false),
		"f10": press(0x79, 0x44, false), "f11": press(0x7a, 0x57, false), "f12": press(0x7b, 0x58, false),
		"printscreen": press(0x2c, 0x37, true), "meta": press(0x5b, 0x5b, true),
	}
	for _, name := range session.NamedKeys() {
		want, ok := named[name]
		if !ok {
			t.Errorf("this test does not know the key %s", name)
			continue
		}
		begin()
		h.inject(session.InputEvent{Kind: "key", Key: name})
		system.keys.expect(t, name+" enters Windows", want, lift(want))
		if stopped[name] {
			win.keys.expect(t, name+" stopped before the window")
		} else {
			win.keys.expect(t, name+" in the window", want, lift(want))
		}
		waitKeys(t, "after "+name)
	}

	// Held, and repeated by the viewer: a program can tell that from two
	// presses. Each step is waited for, since Windows may join repeats that
	// nobody has read yet.
	left := named["left"]
	again := left
	again.repeated = true
	begin()
	h.inject(session.InputEvent{Kind: "key", Action: "down", Key: "left"})
	win.keys.expect(t, "left held", left)
	waitKeys(t, "left held", left.vk)
	h.inject(session.InputEvent{Kind: "key", Action: "down", Key: "left"})
	win.keys.expect(t, "left repeated", left, again)
	waitKeys(t, "left repeated", left.vk)
	h.inject(session.InputEvent{Kind: "key", Action: "up", Key: "left"})
	win.keys.expect(t, "left let go", left, again, lift(left))
	waitKeys(t, "after a held key")

	// A window is told of a modifier without its side. Nothing here is a
	// shortcut of the desktop's own, such as Alt+Tab, Alt+F4 or Ctrl+Esc.
	ctrl, shift, alt := press(0x11, 0x1d, false), press(0x10, 0x2a, false), press(0x12, 0x38, false)
	s, f := press('S', 0x1f, false), press('F', 0x21, false)
	for _, k := range []struct {
		name string
		ev   session.InputEvent
		want []keyMessage
		sys  bool // the key comes as one with Alt, which opens menus
	}{
		{"Ctrl+S", session.InputEvent{Key: "s", Mods: session.ModCtrl}, []keyMessage{ctrl, s, lift(s), lift(ctrl)}, false},
		{"Ctrl+Shift+S", session.InputEvent{Key: "s", Mods: session.ModCtrl | session.ModShift},
			[]keyMessage{ctrl, shift, s, lift(s), lift(shift), lift(ctrl)}, false},
		{"Ctrl+Shift+Left", session.InputEvent{Key: "left", Mods: session.ModCtrl | session.ModShift},
			[]keyMessage{ctrl, shift, left, lift(left), lift(shift), lift(ctrl)}, false},
		{"Alt+F", session.InputEvent{Key: "f", Mods: session.ModAlt}, []keyMessage{alt, f, lift(f), lift(alt)}, true},
	} {
		k.ev.Kind = "key"
		begin()
		h.inject(k.ev)
		got := win.keys.expect(t, k.name, k.want...)
		if key := got[len(got)/2-1]; key.sys != k.sys {
			t.Errorf("%s: %v came as a key with Alt: %v, want %v", k.name, key, key.sys, k.sys)
		}
		waitKeys(t, "after "+k.name)
	}

	// A sign is the key that has it in this window's layout, which is the US one
	// on the runner. The plus needs Shift there.
	slash, plus := press(0xbf, 0x35, false), press(0xbb, 0x0d, false)
	if r, _, _ := procVkKeyScanExW.Call('+', keyboardLayout()); uint16(r) != 0x01bb {
		t.Logf("this layout is not the US one, so no signs: the plus is %#x", uint16(r))
	} else {
		for _, k := range []struct {
			name, key string
			want      []keyMessage
		}{
			{"Ctrl+/", "slash", []keyMessage{ctrl, slash, lift(slash), lift(ctrl)}},
			{"Ctrl and plus", "plus", []keyMessage{ctrl, shift, plus, lift(plus), lift(shift), lift(ctrl)}},
		} {
			begin()
			h.inject(session.InputEvent{Kind: "key", Key: k.key, Mods: session.ModCtrl})
			win.keys.expect(t, k.name, k.want...)
			waitKeys(t, "after "+k.name)
		}
	}

	// Ctrl+click, and Shift with a drag: the window hears the keys around the
	// button, and the button with them.
	const withShift, withCtrl = 0x04, 0x08
	primary := vkLButton
	if metric(smSwapButton) != 0 {
		primary = vkRButton
	}
	begin()
	h.begin()
	click := h.pointer("click", "left", 150, 120)
	click.Mods = session.ModCtrl
	h.inject(click)
	h.expect("Ctrl+click", heard{"button", "left down", 150, 120, withCtrl}, heard{"button", "left up", 150, 120, withCtrl})
	win.keys.expect(t, "Ctrl+click", ctrl, lift(ctrl))
	waitKeys(t, "after Ctrl+click")
	begin()
	h.begin()
	drag := h.pointer("down", "left", 300, 200)
	drag.Mods = session.ModShift
	h.inject(drag)
	win.keys.expect(t, "Shift+drag begins", shift)
	waitKeys(t, "Shift+drag", primary, 0x10, 0xa0) // Shift, and the left Shift
	h.inject(h.pointer("up", "left", 320, 210))
	h.expect("Shift+drag", heard{"button", "left down", 300, 200, withShift}, heard{"button", "left up", 320, 210, withShift})
	win.keys.expect(t, "Shift+drag ends", shift, lift(shift))
	waitKeys(t, "after Shift+drag")

	for _, k := range []struct {
		name string
		ev   session.InputEvent
	}{
		{"Ctrl+Alt+Delete", session.InputEvent{Key: "delete", Mods: session.ModCtrl | session.ModAlt}},
		{"Win+L", session.InputEvent{Key: "l", Mods: session.ModMeta}},
	} {
		k.ev.Kind = "key"
		begin()
		if err := inj.Inject(k.ev); !errors.Is(err, session.ErrInputRefused) {
			t.Errorf("%s: %v, want it refused", k.name, err)
		}
		time.Sleep(200 * time.Millisecond)
		system.keys.expect(t, k.name+" enters Windows with nothing")
		waitKeys(t, "after "+k.name)
	}

	// No event holds a modifier. One stays down when Windows takes only the
	// beginning of a shortcut and then refuses to let go of it, as with the
	// secure desktop in front: here Ctrl alone is let through.
	begin()
	calls := 0
	sendInput = func(in []input) (int, error) {
		if calls++; calls == 1 {
			return realSendInput(in[:1])
		}
		return 0, ErrSecureDesktop
	}
	err = inj.Inject(session.InputEvent{Kind: "key", Key: "s", Mods: session.ModCtrl})
	sendInput = realSendInput
	if err == nil {
		t.Error("a shortcut taken in part is no error")
	}
	h.inject(session.InputEvent{Kind: "key", Action: "down", Key: "left"})
	win.keys.expect(t, "Ctrl and left held", ctrl, left)
	waitKeys(t, "Ctrl and left held", 0x11, left.vk, 0xa2) // Ctrl, and the left Ctrl
	begin()
	if err := inj.ReleaseAll(); err != nil {
		t.Fatalf("ReleaseAll: %v", err)
	}
	win.keys.expect(t, "let go of both", lift(left), lift(ctrl))
	waitKeys(t, "after ReleaseAll")
	if now := windows.GetForegroundWindow(); now != windows.HWND(win.handle) {
		t.Errorf("the keys put another window in front: %s", describe(now))
	}
}
