package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/winscreen"
	"golang.org/x/sys/windows"
)

var (
	hostUser32   = windows.NewLazySystemDLL("user32.dll")
	hostKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	hostIphlpapi = windows.NewLazySystemDLL("iphlpapi.dll")

	procMessageBoxTimeoutW  = hostUser32.NewProc("MessageBoxTimeoutW")
	procEnumThreadWindows   = hostUser32.NewProc("EnumThreadWindows")
	procPostMessageW        = hostUser32.NewProc("PostMessageW")
	procRegisterClassExW    = hostUser32.NewProc("RegisterClassExW")
	procUnregisterClassW    = hostUser32.NewProc("UnregisterClassW")
	procCreateWindowExW     = hostUser32.NewProc("CreateWindowExW")
	procDestroyWindow       = hostUser32.NewProc("DestroyWindow")
	procDefWindowProcW      = hostUser32.NewProc("DefWindowProcW")
	procGetMessageW         = hostUser32.NewProc("GetMessageW")
	procDispatchMessageW    = hostUser32.NewProc("DispatchMessageW")
	procPostQuitMessage     = hostUser32.NewProc("PostQuitMessage")
	procGetLastInputInfo    = hostUser32.NewProc("GetLastInputInfo")
	procGetWindowLongW      = hostUser32.NewProc("GetWindowLongW")
	procSetWindowPos        = hostUser32.NewProc("SetWindowPos")
	procShowWindow          = hostUser32.NewProc("ShowWindow")
	procGetWindow           = hostUser32.NewProc("GetWindow")
	procFlashWindowEx       = hostUser32.NewProc("FlashWindowEx")
	procGetDlgItem          = hostUser32.NewProc("GetDlgItem")
	procGetWindowRect       = hostUser32.NewProc("GetWindowRect")
	procWindowFromPoint     = hostUser32.NewProc("WindowFromPoint")
	procGetAncestor         = hostUser32.NewProc("GetAncestor")
	procSetForegroundWindow = hostUser32.NewProc("SetForegroundWindow")
	procIsIconic            = hostUser32.NewProc("IsIconic")
	procIsWindowEnabled     = hostUser32.NewProc("IsWindowEnabled")
	procGetLastActivePopup  = hostUser32.NewProc("GetLastActivePopup")
	procGetTickCount        = hostKernel32.NewProc("GetTickCount")
	procGetModuleHandleW    = hostKernel32.NewProc("GetModuleHandleW")
	procGetExtendedTCPTable = hostIphlpapi.NewProc("GetExtendedTcpTable")
)

func runSessionHost(o hostOptions) error {
	// Before anything can make a window.
	winscreen.SetDPIAware()
	if err := procMessageBoxTimeoutW.Find(); err != nil {
		return errors.New("this Windows has no dialog that ends by itself, so nobody could be asked safely: not sharing")
	}
	verify := hostVerify(o, verifyDaemon, os.Stderr)
	if windows.GetCurrentProcessToken().IsElevated() {
		fmt.Fprintln(os.Stderr, "WARNING: this window runs as Administrator, so a viewer you give control can also use administrator windows. Run it from an ordinary window instead.")
	}
	h := newHost(newHostAPI(stateDir, dialDaemon(stateDir), verify), newHostOutput(os.Stdout, os.Stderr), messageBox)
	h.devices = windowsDevices
	h.screenChanged, h.secureDesktop = winscreen.ErrScreenChanged, winscreen.ErrSecureDesktop
	h.listenTrouble, h.addressNotReady = listenTrouble, addressNotReady
	// Closing the console window comes as SIGTERM, after which Windows gives
	// five seconds, also when it comes while a sign-out is being handled.
	ctx, stop, release := hostStop(signal.NotifyContext)
	defer release()
	defer stop()
	ended := make(chan struct{})
	defer close(ended)
	closeWindow, err := watchSessionEnd(stop, ended)
	if err != nil {
		return fmt.Errorf("cannot hear when you sign out, so held keys could stay down: not sharing: %w", err)
	}
	defer closeWindow()
	return h.run(ctx, os.Stdin)
}

// listenTrouble is host's: why listening fails for good.
func listenTrouble(err error) string {
	switch {
	case errors.Is(err, windows.WSAEADDRINUSE):
		return "something else on this computer already hosts sessions on its mesh address (another mnet session host, or mnetd with -session-host); stop it first"
	case errors.Is(err, windows.WSAEACCES):
		return fmt.Sprintf("Windows does not let this program listen on port %d of the mesh address: another program has taken it for itself alone, or it is in a range that Windows has reserved (netsh interface ipv4 show excludedportrange protocol=tcp lists those)", netmap.SessionPort)
	}
	return ""
}

// addressNotReady is host's.
func addressNotReady(err error) bool { return errors.Is(err, windows.WSAEADDRNOTAVAIL) }

// Without this the host would take a picture every second while video goes.
var _ deskhost.Looker = (*winscreen.Capturer)(nil)

func windowsDevices() (hostDevices, error) {
	capturer, err := winscreen.NewCapturer()
	if err != nil {
		return hostDevices{}, err
	}
	injector, err := winscreen.NewInjector(capturer.Geometry())
	if err != nil {
		capturer.Close()
		return hostDevices{}, err
	}
	w, h := capturer.Screen()
	return hostDevices{
		capturer: capturer, injector: injector, check: capturer.Check,
		video: func(ctx context.Context, prefer string) (*ffvideo.Source, string, error) {
			src, err := ffvideo.NewContext(ctx, ffvideo.Options{Prefer: prefer, Platform: "windows", ScreenW: w, ScreenH: h})
			if err != nil {
				return nil, "", err
			}
			return src, src.Encoder(), nil
		},
	}, nil
}

// verifyDaemon reports whether the mnetd service is at the other end of c.
// An ordinary user may ask both questions it takes.
func verifyDaemon(c net.Conn) error {
	service, err := servicePID(daemon.WindowsService)
	if err != nil {
		return fmt.Errorf("%w (%v)", errNoDaemonService, err)
	}
	rows, err := tcpTable()
	if err != nil {
		return fmt.Errorf("%w (%v)", errOtherDaemon, err)
	}
	client, server := connEnds(c)
	return checkDaemonConn(client, server, rows, service)
}

// servicePID is the process of a service that is running, never 0.
func servicePID(name string) (uint32, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(manager)
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	service, err := windows.OpenService(manager, name16, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(service)
	var st windows.SERVICE_STATUS_PROCESS
	var need uint32
	if err := windows.QueryServiceStatusEx(service, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &need); err != nil {
		return 0, err
	}
	if st.ProcessId == 0 || st.CurrentState == windows.SERVICE_STOPPED {
		return 0, errors.New("the service is stopped")
	}
	return st.ProcessId, nil
}

// tcpTable is the system's IPv4 TCP sockets with their processes.
func tcpTable() ([]tcpRow, error) {
	const (
		afInet       = 2
		ownerPIDAll  = 5  // TCP_TABLE_OWNER_PID_ALL
		rowSize      = 24 // MIB_TCPROW_OWNER_PID: six DWORDs
		stateListens = 2  // MIB_TCP_STATE_LISTEN
	)
	if err := procGetExtendedTCPTable.Find(); err != nil {
		return nil, err
	}
	buf := make([]byte, 64<<10)
	for range 5 {
		size := uint32(len(buf))
		r, _, _ := procGetExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, afInet, ownerPIDAll, 0)
		if syscall.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER {
			buf = make([]byte, int(size)+100*rowSize) // more may open meanwhile
			continue
		}
		if r != 0 {
			return nil, syscall.Errno(r)
		}
		n := int(binary.LittleEndian.Uint32(buf))
		if n > (len(buf)-4)/rowSize {
			return nil, errors.New("the TCP table is cut off")
		}
		rows := make([]tcpRow, 0, n)
		for i := range n {
			b := buf[4+i*rowSize:]
			// Addresses, and the low 16 bits of the ports, are in network
			// byte order.
			end := func(at int) addrPort {
				return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[at:at+4])), binary.BigEndian.Uint16(b[at+4:]))
			}
			rows = append(rows, tcpRow{
				listening: binary.LittleEndian.Uint32(b) == stateListens,
				local:     end(4), remote: end(12), pid: binary.LittleEndian.Uint32(b[20:]),
			})
		}
		return rows, nil
	}
	return nil, errors.New("the TCP table keeps growing")
}

const (
	mbOKCancel      = 0x00000001
	mbIconQuestion  = 0x00000020
	mbDefaultCancel = 0x00000100 // MB_DEFBUTTON2
	mbSetForeground = 0x00010000
	mbTopmost       = 0x00040000

	idCancel  = 2
	wmCommand = 0x0111
	// dialogClass is the window class of every message box.
	dialogClass = "#32770"

	// giveBackWait bounds how long a program that hangs could hold up an
	// answer, should Windows ever wait for one to take the keyboard.
	giveBackWait = 500 * time.Millisecond
)

// messageBox asks a question on top of everything else, with an OK and a
// Cancel button. It is the command's questionBox. OK has no letter that
// presses it, as Yes has.
//
// The question can be read while its dialog is visible and this session's own
// desktop is in front. That, and when the keyboard or the mouse was last used,
// is looked at every 50 ms. The question stays above ordinary windows from its
// first moment (newBoxOwner). Should one cover it all the same, it goes above that
// again if Windows lets it. Another window that stays on top may cover it. While
// either lasts the taskbar button flashes, and then it has to be read anew.
//
// When it is over, the window that the person worked in has the keyboard again,
// unless they have gone to another one.
func messageBox(ctx context.Context, title, text string, at *workplace) (code int, read, covered bool) {
	title16, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0, false, false
	}
	text16, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0, false, false
	}
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil {
		return 0, false, false
	}
	// The end of ctx closes the dialog. Its own time, a second longer, is for
	// when that does not work.
	left := uint32(max(time.Until(deadline), 0).Milliseconds() + 1000)
	thread, answer, over := make(chan uint32, 1), make(chan int, 1), make(chan struct{})
	var worked atomic.Uintptr // the window the person works in
	worked.Store(uintptr(workedInAtFirst(windows.HWND(at.window), windows.GetForegroundWindow(), ofThread(at.box), staysOnTop)))
	go func() {
		// Never unlocked: the thread, and what is left in its message
		// queue, ends with the dialog.
		runtime.LockOSThread()
		thread <- windows.GetCurrentThreadId()
		owner, err := newBoxOwner(title16)
		if err != nil {
			// Elsewhere: a console in which text is being selected holds it up.
			go log.Printf("mnet: the question may open behind other windows: no window to keep it on top: %v", err)
		} else {
			const withoutTheKeyboard = 8 // SW_SHOWNA
			procShowWindow.Call(owner, withoutTheKeyboard)
		}
		r, _, _ := procMessageBoxTimeoutW.Call(owner, uintptr(unsafe.Pointer(text16)), uintptr(unsafe.Pointer(title16)),
			mbOKCancel|mbIconQuestion|mbDefaultCancel|mbSetForeground|mbTopmost, 0, uintptr(left))
		answer <- int(int32(r))
		// Before the owner goes, or Windows gives the keyboard to a window of
		// its own choice.
		giveBack(windows.HWND(worked.Load()))
		if owner != 0 {
			procDestroyWindow.Call(owner)
		}
		close(over)
	}()
	id := <-thread
	ours := func(window windows.HWND) bool { return ofThread(id)(window) || ofThread(at.box)(window) }
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var r reading
	behind := 0 // looks in a row
	for {
		select {
		case code := <-answer:
			// Not looked at again: the answer is itself the last input. A
			// viewer who is let in should find the keyboard in its place.
			waitAtMost(over, giveBackWait)
			at.window, at.box = worked.Load(), id
			return code, r.done, r.covered
		case <-tick.C:
		}
		if ctx.Err() == nil {
			worked.Store(uintptr(workedIn(windows.HWND(worked.Load()), windows.GetForegroundWindow(), ours, staysOnTop)))
			shows, covered := keepOnTop(id)
			if behind++; !covered {
				behind = 0
			}
			if behind == 4 {
				flash(id)
			}
			r.look(shows, covered, winscreen.OnInputDesktop(), sinceInput(), time.Now())
			continue
		}
		// Again until it is gone: the dialog may not have been made yet.
		cancelDialog(id)
	}
}

func waitAtMost(done <-chan struct{}, most time.Duration) {
	limit := time.NewTimer(most)
	defer limit.Stop()
	select {
	case <-done:
	case <-limit.C:
	}
}

// ofThread reports whether a window belongs to a thread.
func ofThread(id uint32) func(windows.HWND) bool {
	return func(window windows.HWND) bool {
		of, _ := windows.GetWindowThreadProcessId(window, nil)
		return of == id
	}
}

// workedIn is the window that the person works in, which was was, now that
// front is in front. What stays on top does not count: the taskbar and the list
// of Alt+Tab are the way to the question.
func workedIn(was, front windows.HWND, ours, onTop func(windows.HWND) bool) windows.HWND {
	if front == 0 || ours(front) || onTop(front) {
		return was
	}
	return front
}

// workedInAtFirst is that as a box opens. last is from the question's box before
// it, 0 for none: then whatever is in front is where the person works.
func workedInAtFirst(last, front windows.HWND, ours, onTop func(windows.HWND) bool) windows.HWND {
	if last == 0 && !ours(front) {
		return front
	}
	return workedIn(last, front, ours, onTop)
}

// goesBackTo is the window that gets the keyboard when a question is over, 0 for
// none: worked, but only from the question's own windows. In any other the
// person is by choice.
func goesBackTo(front, worked windows.HWND, ours func(windows.HWND) bool) windows.HWND {
	if front == 0 || !ours(front) || ours(worked) {
		return 0
	}
	return worked
}

// takesKeyboard is the window to give the keyboard to for one that the person
// worked in, 0 for none: that one, or the dialog that it has opened since and
// that keeps it from being used.
func takesKeyboard(window windows.HWND, shows, enabled func(windows.HWND) bool, popup func(windows.HWND) windows.HWND) windows.HWND {
	if !shows(window) {
		return 0
	}
	if enabled(window) {
		return window
	}
	if dialog := popup(window); dialog != 0 && shows(dialog) && enabled(dialog) {
		return dialog
	}
	return 0
}

// showsToThePerson reports whether a window can be seen but for what lies over
// it.
func showsToThePerson(window windows.HWND) bool {
	iconic, _, _ := procIsIconic.Call(uintptr(window))
	return windows.IsWindowVisible(window) && iconic == 0 && !cloaked(window)
}

// cloaked reports whether Windows hides a window that counts as visible: the
// closed Start menu, a suspended app, or one on another virtual desktop, to
// which the keyboard would take the person.
func cloaked(window windows.HWND) bool {
	var why uint32
	err := windows.DwmGetWindowAttribute(window, windows.DWMWA_CLOAKED, unsafe.Pointer(&why), uint32(unsafe.Sizeof(why)))
	return err == nil && why != 0
}

func isEnabled(window windows.HWND) bool {
	r, _, _ := procIsWindowEnabled.Call(uintptr(window))
	return r != 0
}

// lastPopup is the window itself when it has none.
func lastPopup(window windows.HWND) windows.HWND {
	r, _, _ := procGetLastActivePopup.Call(uintptr(window))
	return windows.HWND(r)
}

// giveBack does that, on the question's thread. This program may, as the one in
// front. Should Windows refuse all the same, it chooses a window itself.
func giveBack(worked windows.HWND) {
	to := goesBackTo(windows.GetForegroundWindow(), worked, ofThread(windows.GetCurrentThreadId()))
	if to == 0 {
		return
	}
	if to = takesKeyboard(to, showsToThePerson, isEnabled, lastPopup); to != 0 {
		procSetForegroundWindow.Call(uintptr(to))
	}
}

// lastInputInfo is LASTINPUTINFO.
type lastInputInfo struct{ size, tick uint32 }

// sinceInput is how long ago anything was typed, clicked or moved in this
// session. It is 0, which counts as input just now, when Windows does not say.
func sinceInput() time.Duration {
	info := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0
	}
	tick, _, _ := procGetTickCount.Call()
	return sinceTick(uint32(tick), info.tick)
}

// sinceTick is the time from last to tick, in milliseconds that start again
// at 0 after 49 days. An input can be stamped a little ahead of tick.
func sinceTick(tick, last uint32) time.Duration {
	return time.Duration(max(int32(tick-last), 0)) * time.Millisecond
}

// cancelDialog presses Cancel in the message box that a thread shows.
func cancelDialog(thread uint32) {
	for _, window := range threadDialogs(thread) {
		procPostMessageW.Call(uintptr(window), wmCommand, idCancel, 0)
	}
}

// newBoxOwner makes the window that a message box belongs to, of no size and not
// shown yet. A window that belongs to one that stays on top does so
// itself, from the start. MB_TOPMOST alone comes a moment after the box shows, and
// is asked of SetWindowPos, which wants the right to take the foreground: a person
// who clicks in another program just then has it, and this program has not. Once
// shown, the owner is also what gives the box a button in the taskbar.
func newBoxOwner(title *uint16) (uintptr, error) {
	const (
		topmost = 0x8        // WS_EX_TOPMOST
		popup   = 0x80000000 // WS_POPUP
	)
	owner, _, err := procCreateWindowExW.Call(topmost, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Static"))), uintptr(unsafe.Pointer(title)), popup, 0, 0, 0, 0, 0, 0, 0, 0)
	if owner == 0 {
		return 0, err
	}
	return owner, nil
}

// keepOnTop reports whether a thread's message box is visible, and whether
// another window covers it. The box goes above an ordinary one again, unless
// Windows refuses. The keyboard stays where it is.
func keepOnTop(thread uint32) (shows, covered bool) {
	for _, window := range threadDialogs(thread) {
		visible, over, ordinary := lookAtBox(func() bool { return windows.IsWindowVisible(window) }, func() (bool, bool) { return coverOf(window) })
		if !visible {
			continue
		}
		shows, covered = true, covered || over
		if ordinary || !staysOnTop(window) {
			_ = raise(window) // the next look tells
		}
	}
	return shows, covered
}

// lookAtBox asks what covers a box that is visible before and after. One that
// an OK closes in between has what was behind it in its place, which covered
// nothing.
func lookAtBox(visible func() bool, cover func() (covered, ordinary bool)) (shows, covered, ordinary bool) {
	if !visible() {
		return false, false, false
	}
	covered, ordinary = cover()
	if !visible() {
		return false, false, false
	}
	return true, covered, ordinary
}

// coverOf reports whether a click on a message box's middle or OK button does
// not reach it, and whether an ordinary window is why. One that stays on top may
// lie there: it can be a menu the person has open, and two such windows would
// take turns.
func coverOf(window windows.HWND) (covered, ordinary bool) {
	ok, _, _ := procGetDlgItem.Call(uintptr(window), boxOK)
	for _, part := range []windows.HWND{window, windows.HWND(ok)} {
		if part == 0 {
			continue
		}
		if over := windowOver(part); over != window {
			covered = true
			ordinary = ordinary || over != 0 && !staysOnTop(over)
		}
	}
	return covered, ordinary
}

// flashInfo is FLASHWINFO.
type flashInfo struct {
	size           uint32
	window         uintptr
	flags          uint32
	count, timeout uint32
}

// flash flashes the taskbar button of a thread's message box a few times.
func flash(thread uint32) {
	const (
		ofOwner = 4 // GW_OWNER
		tray    = 2 // FLASHW_TRAY
	)
	for _, window := range threadDialogs(thread) {
		button, _, _ := procGetWindow.Call(uintptr(window), ofOwner)
		if button == 0 {
			button = uintptr(window)
		}
		info := flashInfo{window: button, flags: tray, count: 5}
		info.size = uint32(unsafe.Sizeof(info))
		procFlashWindowEx.Call(uintptr(unsafe.Pointer(&info)))
	}
}

func staysOnTop(window windows.HWND) bool {
	const (
		exStyle = -20 // GWL_EXSTYLE
		topmost = 0x8 // WS_EX_TOPMOST
	)
	at := exStyle
	style, _, _ := procGetWindowLongW.Call(uintptr(window), uintptr(at))
	return style&topmost != 0
}

// raise puts a window above all that do not stay on top, without giving it the
// keyboard, and without waiting for the thread that it belongs to. Windows may
// refuse, also without an error, while another program is in front.
func raise(window windows.HWND) error {
	const (
		onTop = ^uintptr(0) // HWND_TOPMOST
		// SWP_NOSIZE, SWP_NOMOVE, SWP_NOACTIVATE and SWP_ASYNCWINDOWPOS
		flags = 0x0001 | 0x0002 | 0x0010 | 0x4000
	)
	if r, _, err := procSetWindowPos.Call(uintptr(window), onTop, 0, 0, 0, 0, flags); r == 0 {
		return err
	}
	return nil
}

func rectOf(window windows.HWND) (r windows.Rect) {
	procGetWindowRect.Call(uintptr(window), uintptr(unsafe.Pointer(&r)))
	return r
}

// windowOver is the top-level window that a click on the middle of a window or
// button reaches, 0 for none.
func windowOver(window windows.HWND) windows.HWND {
	const root = 2 // GA_ROOT
	r := rectOf(window)
	if r == (windows.Rect{}) {
		return 0
	}
	x, y := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
	// A POINT by value: two arguments, or both halves in one of 64 bits.
	point := []uintptr{uintptr(uint32(x)), uintptr(uint32(y))}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		point = []uintptr{uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)}
	}
	at, _, _ := procWindowFromPoint.Call(point...)
	top, _, _ := procGetAncestor.Call(at, root)
	return windows.HWND(top)
}

// dialogs is what collectDialog found, under its lock.
var dialogs struct {
	sync.Mutex
	found []windows.HWND
}

// threadDialogs are a thread's windows of the message box's class.
func threadDialogs(thread uint32) []windows.HWND {
	dialogs.Lock()
	defer dialogs.Unlock()
	dialogs.found = nil
	procEnumThreadWindows.Call(uintptr(thread), collectDialog(), 0)
	return dialogs.found
}

// collectDialog is made once: Go never frees a callback.
var collectDialog = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
		var class [32]uint16
		if n, err := windows.GetClassName(window, &class[0], int32(len(class))); err == nil && windows.UTF16ToString(class[:n]) == dialogClass {
			dialogs.found = append(dialogs.found, window)
		}
		return 1 // go on
	})
})

const (
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016

	// sessionEndWait is how long signing out is held up. Windows ends a
	// program that takes five seconds.
	sessionEndWait = 4 * time.Second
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

// watchSessionEnd calls stop when the person signs out or the computer shuts
// down, and holds that up until ended closes. Windows tells a console program
// that uses user32, as this one does, through a window only: one is made here
// that is never shown. closeWindow takes it away.
func watchSessionEnd(stop func(), ended <-chan struct{}) (closeWindow func(), err error) {
	window, err := newSessionEndWindow(func() {
		stop()
		select {
		case <-ended:
		case <-time.After(sessionEndWait):
		}
	})
	if err != nil {
		return nil, err
	}
	return func() { procPostMessageW.Call(window, wmClose, 0, 0) }, nil
}

func newSessionEndWindow(ending func()) (uintptr, error) {
	type made struct {
		window uintptr
		err    error
	}
	result := make(chan made, 1)
	go func() {
		// A window belongs to the thread that made it, which ends with it.
		runtime.LockOSThread()
		name := windows.StringToUTF16Ptr(fmt.Sprintf("MnetSessionHost%d", windows.GetCurrentThreadId()))
		instance, _, _ := procGetModuleHandleW.Call(0)
		proc := windows.NewCallback(func(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
			switch message {
			case wmQueryEndSession:
				return 1
			case wmEndSession:
				if wParam != 0 {
					ending()
				}
				return 0
			case wmClose:
				procDestroyWindow.Call(window)
				return 0
			case wmDestroy:
				procPostQuitMessage.Call(0)
				return 0
			}
			r, _, _ := procDefWindowProcW.Call(window, uintptr(message), wParam, lParam)
			return r
		})
		class := windowClass{proc: proc, instance: instance, className: name}
		class.size = uint32(unsafe.Sizeof(class))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); r == 0 {
			result <- made{err: err}
			return
		}
		defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(name)), instance)
		window, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, instance, 0)
		if window == 0 {
			result <- made{err: err}
			return
		}
		result <- made{window: window}
		var m windowMessage
		for {
			// 0 is WM_QUIT and -1 a failure.
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	m := <-result
	return m.window, m.err
}
